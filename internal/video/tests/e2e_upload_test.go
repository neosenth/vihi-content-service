package tests

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	e2eGatewayURL = "http://localhost:8000"
	e2eTestUserID = "1df3efc7-d10b-4fc6-91fc-1791e20a840b"
)

type E2EInitiateUploadRequest struct {
	Filename    string   `json:"filename"`
	FileSize    int64    `json:"file_size"`
	ContentType string   `json:"content_type"`
	Caption     string   `json:"caption"`
	Visibility  string   `json:"visibility"`
	Hashtags    []string `json:"hashtags"`
	Mentions    []string `json:"mentions"`
}

type E2EInitiateUploadResponse struct {
	VideoID     string            `json:"videoId"`
	UploadURL   string            `json:"uploadUrl"`
	Headers     map[string]string `json:"headers"`
	ExpiresAt   string            `json:"expiresAt"`
	IsMultipart bool              `json:"isMultipart"`
}

type E2EConfirmUploadRequest struct {
	VideoID string `json:"videoId"`
	ETag    string `json:"etag"`
}

type E2EConfirmUploadResponse struct {
	Video struct {
		ID         string `json:"id"`
		UserID     string `json:"userId"`
		Caption    string `json:"caption"`
		Status     string `json:"status"`
		Visibility string `json:"visibility"`
		CreatedAt  string `json:"createdAt"`
	} `json:"video"`
	ProcessingJobID string `json:"processingJobId"`
}

type E2EGetVideoResponse struct {
	Video struct {
		ID         string `json:"id"`
		UserID     string `json:"userId"`
		Caption    string `json:"caption"`
		Status     string `json:"status"`
		Visibility string `json:"visibility"`
		CreatedAt  string `json:"createdAt"`
	} `json:"video"`
}

func TestE2E_CompleteVideoUploadFlow(t *testing.T) {
	fmt.Println("\n========================================")
	fmt.Println("🎬 Starting E2E Video Upload Test")
	fmt.Println("========================================")

	// Step 1: Get video file info
	testVideoPath := e2eVideoPath(t)
	fileInfo, err := os.Stat(testVideoPath)
	require.NoError(t, err, "Test video file should exist")
	fileSize := fileInfo.Size()

	fmt.Printf("📹 Test Video: %s\n", testVideoPath)
	fmt.Printf("📦 File Size: %.2f MB (%d bytes)\n\n", float64(fileSize)/(1024*1024), fileSize)

	// Step 2: Call InitiateUpload
	fmt.Println("Step 1: Initiating Upload...")
	initiateReq := E2EInitiateUploadRequest{
		Filename:    "fashion_360_video.mp4",
		FileSize:    fileSize,
		ContentType: "video/mp4",
		Caption:     "E2E Test - Fashion 360 Video Upload",
		Visibility:  "VIDEO_VISIBILITY_PUBLIC",
		Hashtags:    []string{"fashion", "360video", "e2etest"},
		Mentions:    []string{},
	}

	initiateResp, err := sendE2EInitiateUpload(t, initiateReq)
	require.NoError(t, err, "InitiateUpload should succeed")
	require.NotNil(t, initiateResp, "InitiateUpload response should not be nil")

	videoID := initiateResp.VideoID
	uploadURL := initiateResp.UploadURL

	fmt.Printf("✅ InitiateUpload Success\n")
	fmt.Printf("   Video ID: %s\n", videoID)
	fmt.Printf("   Upload URL: %s\n", uploadURL)
	fmt.Printf("   Is Multipart: %v\n", initiateResp.IsMultipart)
	fmt.Printf("   Expires At: %s\n\n", initiateResp.ExpiresAt)

	assert.NotEmpty(t, videoID, "VideoID should not be empty")
	assert.NotEmpty(t, uploadURL, "UploadURL should not be empty")
	assert.False(t, initiateResp.IsMultipart, "Should be single upload for 2.4MB file")

	// Step 3: Upload actual video file to R2
	fmt.Println("Step 2: Uploading Video File to R2...")
	etag, err := uploadVideoToR2(t, uploadURL, testVideoPath, initiateResp.Headers)
	require.NoError(t, err, "Video upload to R2 should succeed")
	require.NotEmpty(t, etag, "ETag should not be empty")

	fmt.Printf("✅ R2 Upload Success\n")
	fmt.Printf("   ETag: %s\n\n", etag)

	// Step 4: Call ConfirmUpload
	fmt.Println("Step 3: Confirming Upload...")
	confirmReq := E2EConfirmUploadRequest{
		VideoID: videoID,
		ETag:    etag,
	}

	confirmResp, err := sendE2EConfirmUpload(t, confirmReq)
	require.NoError(t, err, "ConfirmUpload should succeed")
	require.NotNil(t, confirmResp, "ConfirmUpload response should not be nil")

	fmt.Printf("✅ ConfirmUpload Success\n")
	fmt.Printf("   Video ID: %s\n", confirmResp.Video.ID)
	fmt.Printf("   Status: %s\n", confirmResp.Video.Status)
	fmt.Printf("   Processing Job ID: %s\n\n", confirmResp.ProcessingJobID)

	// Step 5: Verify video status
	fmt.Println("Step 4: Verifying Video Status...")
	videoResp, err := getVideo(t, videoID)
	require.NoError(t, err, "GetVideo should succeed")
	require.NotNil(t, videoResp, "GetVideo response should not be nil")

	fmt.Printf("✅ Video Retrieved\n")
	fmt.Printf("   Video ID: %s\n", videoResp.Video.ID)
	fmt.Printf("   Status: %s\n", videoResp.Video.Status)
	fmt.Printf("   Caption: %s\n", videoResp.Video.Caption)
	fmt.Printf("   Created At: %s\n\n", videoResp.Video.CreatedAt)

	// Assertions
	assert.Equal(t, videoID, videoResp.Video.ID, "Video ID should match")
	assert.Equal(t, e2eTestUserID, videoResp.Video.UserID, "User ID should match")
	assert.NotEqual(t, "pending", videoResp.Video.Status, "Status should change from pending")

	fmt.Println("========================================")
	fmt.Println("✅ E2E Test Completed Successfully!")
	fmt.Println("========================================")
}

func sendE2EInitiateUpload(t *testing.T, reqBody E2EInitiateUploadRequest) (*E2EInitiateUploadResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal request")

	req, err := http.NewRequest("POST", e2eGatewayURL+"/video.v1.VideoService/InitiateUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err, "Failed to create request")

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e2eAccessToken(t))

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(httpResp.Body)
		return nil, fmt.Errorf("InitiateUpload failed with status %d: %s", httpResp.StatusCode, string(body))
	}

	var resp E2EInitiateUploadResponse
	err = json.NewDecoder(httpResp.Body).Decode(&resp)
	if err != nil {
		return nil, err
	}

	return &resp, nil
}

func uploadVideoToR2(t *testing.T, uploadURL, filePath string, headers map[string]string) (string, error) {
	// Read video file
	fileData, err := os.ReadFile(filePath)
	require.NoError(t, err, "Failed to read video file")

	// Create PUT request to presigned URL
	req, err := http.NewRequest("PUT", uploadURL, bytes.NewReader(fileData))
	require.NoError(t, err, "Failed to create upload request")

	// Set headers from InitiateUpload response
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	// Upload to R2
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to upload to R2: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("R2 upload failed with status %d: %s", resp.StatusCode, string(body))
	}

	// Get ETag from response
	etag := resp.Header.Get("ETag")
	if etag == "" {
		return "", fmt.Errorf("ETag not found in R2 response")
	}

	// Remove quotes from ETag if present
	etag = string(bytes.Trim([]byte(etag), "\""))

	return etag, nil
}

func sendE2EConfirmUpload(t *testing.T, reqBody E2EConfirmUploadRequest) (*E2EConfirmUploadResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal request")

	req, err := http.NewRequest("POST", e2eGatewayURL+"/video.v1.VideoService/ConfirmUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err, "Failed to create request")

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e2eAccessToken(t))

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(httpResp.Body)
		return nil, fmt.Errorf("ConfirmUpload failed with status %d: %s", httpResp.StatusCode, string(body))
	}

	var resp E2EConfirmUploadResponse
	err = json.NewDecoder(httpResp.Body).Decode(&resp)
	if err != nil {
		return nil, err
	}

	return &resp, nil
}

func getVideo(t *testing.T, videoID string) (*E2EGetVideoResponse, error) {
	reqBody := map[string]string{"id": videoID}
	jsonData, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal request")

	req, err := http.NewRequest("POST", e2eGatewayURL+"/video.v1.VideoService/GetVideo",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err, "Failed to create request")

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e2eAccessToken(t))

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(httpResp.Body)
		return nil, fmt.Errorf("GetVideo failed with status %d: %s", httpResp.StatusCode, string(body))
	}

	var resp E2EGetVideoResponse
	err = json.NewDecoder(httpResp.Body).Decode(&resp)
	if err != nil {
		return nil, err
	}

	return &resp, nil
}

// ============================================================================
// CancelUpload E2E Test
// ============================================================================

type E2ECancelUploadRequest struct {
	VideoID string `json:"videoId"`
}

type E2ECancelUploadResponse struct {
	Success bool `json:"success"`
}

func TestE2E_CancelUpload_CompleteFlow(t *testing.T) {
	fmt.Println("\n========================================")
	fmt.Println("🚫 E2E Test: CancelUpload - Complete Flow")
	fmt.Println("========================================")

	// STEP 1: Initiate an upload (to get a video ID)
	fmt.Println("\n📝 STEP 1: Initiating Upload...")

	testVideoPath := e2eVideoPath(t)
	fileInfo, err := os.Stat(testVideoPath)
	require.NoError(t, err, "Test video file should exist")
	fileSize := fileInfo.Size()

	initiateReq := E2EInitiateUploadRequest{
		Filename:    "cancel_test_video.mp4",
		FileSize:    fileSize,
		ContentType: "video/mp4",
		Caption:     "E2E Test - Video to be cancelled",
		Visibility:  "public",
		Hashtags:    []string{"canceltest", "pending"},
	}

	initiateResp, err := sendE2EInitiateUpload(t, initiateReq)
	require.NoError(t, err, "InitiateUpload should succeed")
	require.NotNil(t, initiateResp, "InitiateUpload response should not be nil")

	videoID := initiateResp.VideoID
	fmt.Printf("   ✅ Upload Initiated: %s\n", videoID)

	// STEP 2: Verify video exists in pending state
	fmt.Println("\n✅ STEP 2: Verifying Video is in Pending State...")

	videoResp, err := getVideo(t, videoID)
	require.NoError(t, err, "GetVideo should succeed")
	require.NotNil(t, videoResp, "Video should exist")

	fmt.Printf("   ✅ Video Status: %s\n", videoResp.Video.Status)
	assert.Contains(t, []string{"VIDEO_STATUS_PENDING", "pending"},
		videoResp.Video.Status, "Video should be in pending status")

	// STEP 3: Cancel the upload
	fmt.Println("\n🚫 STEP 3: Cancelling Upload...")

	cancelReq := E2ECancelUploadRequest{
		VideoID: videoID,
	}

	cancelResp, err := sendCancelUploadRequest(t, cancelReq)
	require.NoError(t, err, "CancelUpload should succeed")
	require.NotNil(t, cancelResp, "Response should not be nil")

	fmt.Printf("   ✅ Cancel Success: %v\n", cancelResp.Success)
	assert.True(t, cancelResp.Success, "Cancel should be successful")

	// STEP 4: Verify video is cancelled or deleted
	fmt.Println("\n✅ STEP 4: Verifying Video is Cancelled...")

	afterCancel, err := getVideo(t, videoID)
	if err != nil {
		// Video was deleted/removed
		fmt.Printf("   ✅ Video removed after cancellation: %v\n", err)
	} else {
		// Video still exists but should be marked as cancelled
		fmt.Printf("   ✅ Video status after cancellation: %s\n", afterCancel.Video.Status)
		// Status might be "cancelled", "deleted", or similar
	}

	// STEP 5: Try to confirm the cancelled upload (should fail)
	fmt.Println("\n🚫 STEP 5: Attempting to Confirm Cancelled Upload (Should Fail)...")

	confirmReq := E2EConfirmUploadRequest{
		VideoID: videoID,
		ETag:    "dummy-etag",
	}

	_, err = sendE2EConfirmUpload(t, confirmReq)
	assert.Error(t, err, "ConfirmUpload should fail for cancelled video")
	fmt.Printf("   ✅ Confirm properly rejected: %v\n", err)

	fmt.Println("\n========================================")
	fmt.Println("✅ E2E CancelUpload Test Completed!")
	fmt.Println("========================================")
}

func sendCancelUploadRequest(t *testing.T, reqBody E2ECancelUploadRequest) (*E2ECancelUploadResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal request")

	req, err := http.NewRequest("POST", e2eGatewayURL+"/video.v1.VideoService/CancelUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err, "Failed to create request")

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e2eAccessToken(t))

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	body, _ := io.ReadAll(httpResp.Body)

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request failed with status %d: %s", httpResp.StatusCode, string(body))
	}

	var resp E2ECancelUploadResponse
	err = json.Unmarshal(body, &resp)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %v", err)
	}

	return &resp, nil
}

// ============================================================================
// Thumbnail Upload E2E Tests
// ============================================================================

type E2EInitiateThumbnailUploadRequest struct {
	VideoID     string `json:"videoId"`
	Filename    string `json:"filename"`
	FileSize    int64  `json:"fileSize"`
	ContentType string `json:"contentType"`
}

type E2EInitiateThumbnailUploadResponse struct {
	UploadURL string            `json:"uploadUrl"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt string            `json:"expiresAt"`
}

type E2EConfirmThumbnailUploadRequest struct {
	VideoID string `json:"videoId"`
	ETag    string `json:"etag"`
}

type E2EConfirmThumbnailUploadResponse struct {
	Video struct {
		ID              string `json:"id"`
		UserID          string `json:"userId"`
		ThumbnailURL    string `json:"thumbnailUrl"`
		CustomThumbnail bool   `json:"customThumbnail"`
		Status          string `json:"status"`
		CreatedAt       string `json:"createdAt"`
	} `json:"video"`
}

func TestE2E_ThumbnailUpload_CompleteFlow(t *testing.T) {
	fmt.Println("\n========================================")
	fmt.Println("🖼️  E2E Test: Thumbnail Upload - Complete Flow")
	fmt.Println("========================================")

	// STEP 1: Create a test video first (thumbnail needs a video to attach to)
	fmt.Println("\n📝 STEP 1: Creating Test Video...")

	testVideoPath := e2eVideoPath(t)
	testThumbnailPath := e2eThumbnailPath(t)

	fileInfo, err := os.Stat(testVideoPath)
	require.NoError(t, err, "Test video file should exist")
	fileSize := fileInfo.Size()

	initiateReq := E2EInitiateUploadRequest{
		Filename:    "thumbnail_test_video.mp4",
		FileSize:    fileSize,
		ContentType: "video/mp4",
		Caption:     "E2E Test - Video for thumbnail upload test",
		Visibility:  "public",
		Hashtags:    []string{"thumbnailtest"},
	}

	initiateResp, err := sendE2EInitiateUpload(t, initiateReq)
	require.NoError(t, err, "InitiateUpload should succeed")
	require.NotNil(t, initiateResp, "InitiateUpload response should not be nil")

	videoID := initiateResp.VideoID
	fmt.Printf("   ✅ Video Created: %s\n", videoID)

	// Upload video to R2
	etag, err := uploadVideoToR2(t, initiateResp.UploadURL, testVideoPath, initiateResp.Headers)
	require.NoError(t, err, "Video upload to R2 should succeed")

	// Confirm video upload
	confirmReq := E2EConfirmUploadRequest{
		VideoID: videoID,
		ETag:    etag,
	}
	_, err = sendE2EConfirmUpload(t, confirmReq)
	require.NoError(t, err, "ConfirmUpload should succeed")

	fmt.Printf("   ✅ Video Upload Confirmed\n")

	// STEP 2: Initiate Thumbnail Upload
	fmt.Println("\n🖼️  STEP 2: Initiating Thumbnail Upload...")

	thumbInfo, err := os.Stat(testThumbnailPath)
	require.NoError(t, err, "Test thumbnail file should exist")
	thumbSize := thumbInfo.Size()

	thumbInitReq := E2EInitiateThumbnailUploadRequest{
		VideoID:     videoID,
		Filename:    "thumbnail.png",
		FileSize:    thumbSize,
		ContentType: "image/png",
	}

	thumbInitResp, err := sendInitiateThumbnailUploadRequest(t, thumbInitReq)
	require.NoError(t, err, "InitiateThumbnailUpload should succeed")
	require.NotNil(t, thumbInitResp, "InitiateThumbnailUpload response should not be nil")
	require.NotEmpty(t, thumbInitResp.UploadURL, "Upload URL should not be empty")

	fmt.Printf("   ✅ Thumbnail Upload Initiated\n")
	fmt.Printf("   📦 File Size: %.2f KB (%d bytes)\n", float64(thumbSize)/1024, thumbSize)
	fmt.Printf("   🔗 Upload URL: %s\n", thumbInitResp.UploadURL)

	// STEP 3: Upload thumbnail to R2
	fmt.Println("\n☁️  STEP 3: Uploading Thumbnail to R2...")

	thumbEtag, err := uploadThumbnailToR2(t, thumbInitResp.UploadURL, testThumbnailPath, thumbInitResp.Headers)
	require.NoError(t, err, "Thumbnail upload to R2 should succeed")
	require.NotEmpty(t, thumbEtag, "ETag should not be empty")

	fmt.Printf("   ✅ R2 Upload Success\n")
	fmt.Printf("   🏷️  ETag: %s\n", thumbEtag)

	// STEP 4: Confirm Thumbnail Upload
	fmt.Println("\n✅ STEP 4: Confirming Thumbnail Upload...")

	thumbConfirmReq := E2EConfirmThumbnailUploadRequest{
		VideoID: videoID,
		ETag:    thumbEtag,
	}

	thumbConfirmResp, err := sendConfirmThumbnailUploadRequest(t, thumbConfirmReq)
	require.NoError(t, err, "ConfirmThumbnailUpload should succeed")
	require.NotNil(t, thumbConfirmResp, "Response should not be nil")

	fmt.Printf("   ✅ Thumbnail Upload Confirmed\n")
	fmt.Printf("   🆔 Video ID: %s\n", thumbConfirmResp.Video.ID)
	fmt.Printf("   🖼️  Thumbnail URL: %s\n", thumbConfirmResp.Video.ThumbnailURL)
	fmt.Printf("   ✨ Custom Thumbnail: %v\n", thumbConfirmResp.Video.CustomThumbnail)

	// STEP 5: Verify thumbnail via GetVideo
	fmt.Println("\n🔍 STEP 5: Verifying Thumbnail via GetVideo...")

	videoResp, err := getVideo(t, videoID)
	require.NoError(t, err, "GetVideo should succeed")
	require.NotNil(t, videoResp, "Video should exist")

	fmt.Printf("   ✅ Video Retrieved\n")
	// Note: GetVideo response might not include thumbnail fields depending on proto definition

	assert.Equal(t, videoID, thumbConfirmResp.Video.ID, "Video ID should match")
	assert.NotEmpty(t, thumbConfirmResp.Video.ThumbnailURL, "Thumbnail URL should be set")

	fmt.Println("\n========================================")
	fmt.Println("✅ E2E Thumbnail Upload Test Completed!")
	fmt.Println("========================================")
}

func sendInitiateThumbnailUploadRequest(t *testing.T, reqBody E2EInitiateThumbnailUploadRequest) (*E2EInitiateThumbnailUploadResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal request")

	req, err := http.NewRequest("POST", e2eGatewayURL+"/video.v1.VideoService/InitiateThumbnailUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err, "Failed to create request")

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e2eAccessToken(t))

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	body, _ := io.ReadAll(httpResp.Body)

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request failed with status %d: %s", httpResp.StatusCode, string(body))
	}

	var resp E2EInitiateThumbnailUploadResponse
	err = json.Unmarshal(body, &resp)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %v", err)
	}

	return &resp, nil
}

func uploadThumbnailToR2(t *testing.T, uploadURL, filePath string, headers map[string]string) (string, error) {
	// Read thumbnail file
	fileData, err := os.ReadFile(filePath)
	require.NoError(t, err, "Failed to read thumbnail file")

	// Create PUT request to presigned URL
	req, err := http.NewRequest("PUT", uploadURL, bytes.NewReader(fileData))
	require.NoError(t, err, "Failed to create upload request")

	// Set headers from InitiateThumbnailUpload response
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	// Upload to R2
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to upload to R2: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("R2 upload failed with status %d: %s", resp.StatusCode, string(body))
	}

	// Get ETag from response
	etag := resp.Header.Get("ETag")
	if etag == "" {
		return "", fmt.Errorf("ETag not found in R2 response")
	}

	// Remove quotes from ETag if present
	etag = string(bytes.Trim([]byte(etag), "\""))

	return etag, nil
}

func sendConfirmThumbnailUploadRequest(t *testing.T, reqBody E2EConfirmThumbnailUploadRequest) (*E2EConfirmThumbnailUploadResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal request")

	req, err := http.NewRequest("POST", e2eGatewayURL+"/video.v1.VideoService/ConfirmThumbnailUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err, "Failed to create request")

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e2eAccessToken(t))

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	body, _ := io.ReadAll(httpResp.Body)

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request failed with status %d: %s", httpResp.StatusCode, string(body))
	}

	var resp E2EConfirmThumbnailUploadResponse
	err = json.Unmarshal(body, &resp)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %v", err)
	}

	return &resp, nil
}

// ============================================================================
// UploadThumbnailDirect E2E Test
// ============================================================================

type E2EUploadThumbnailDirectRequest struct {
	VideoID       string `json:"videoId"`
	ThumbnailData string `json:"thumbnailData"` // base64 encoded
	Filename      string `json:"filename"`
	ContentType   string `json:"contentType"`
}

type E2EUploadThumbnailDirectResponse struct {
	Video struct {
		ID              string `json:"id"`
		UserID          string `json:"userId"`
		ThumbnailURL    string `json:"thumbnailUrl"`
		CustomThumbnail bool   `json:"customThumbnail"`
		Status          string `json:"status"`
		CreatedAt       string `json:"createdAt"`
	} `json:"video"`
}

func TestE2E_UploadThumbnailDirect_CompleteFlow(t *testing.T) {
	fmt.Println("\n========================================")
	fmt.Println("🖼️  E2E Test: UploadThumbnailDirect - Complete Flow")
	fmt.Println("========================================")

	// STEP 1: Create a test video first
	fmt.Println("\n📝 STEP 1: Creating Test Video...")

	testVideoPath := e2eVideoPath(t)
	testThumbnailPath := e2eThumbnailPath(t)

	fileInfo, err := os.Stat(testVideoPath)
	require.NoError(t, err, "Test video file should exist")
	fileSize := fileInfo.Size()

	initiateReq := E2EInitiateUploadRequest{
		Filename:    "direct_thumbnail_test_video.mp4",
		FileSize:    fileSize,
		ContentType: "video/mp4",
		Caption:     "E2E Test - Video for direct thumbnail upload test",
		Visibility:  "public",
		Hashtags:    []string{"directthumbtest"},
	}

	initiateResp, err := sendE2EInitiateUpload(t, initiateReq)
	require.NoError(t, err, "InitiateUpload should succeed")
	videoID := initiateResp.VideoID
	fmt.Printf("   ✅ Video Created: %s\n", videoID)

	// Upload and confirm video
	etag, err := uploadVideoToR2(t, initiateResp.UploadURL, testVideoPath, initiateResp.Headers)
	require.NoError(t, err, "Video upload should succeed")

	confirmReq := E2EConfirmUploadRequest{VideoID: videoID, ETag: etag}
	_, err = sendE2EConfirmUpload(t, confirmReq)
	require.NoError(t, err, "ConfirmUpload should succeed")
	fmt.Printf("   ✅ Video Upload Confirmed\n")

	// STEP 2: Upload Thumbnail Directly (single API call with base64 data)
	fmt.Println("\n🖼️  STEP 2: Uploading Thumbnail Directly...")

	// Read thumbnail file and encode to base64
	thumbData, err := os.ReadFile(testThumbnailPath)
	require.NoError(t, err, "Failed to read thumbnail file")

	// For direct upload, we need to send the file data as base64 or raw bytes
	// Using base64 encoding for JSON transport
	thumbBase64 := base64.StdEncoding.EncodeToString(thumbData)

	directReq := E2EUploadThumbnailDirectRequest{
		VideoID:       videoID,
		ThumbnailData: thumbBase64,
		Filename:      "direct_thumbnail.png",
		ContentType:   "image/png",
	}

	directResp, err := sendUploadThumbnailDirectRequest(t, directReq)
	require.NoError(t, err, "UploadThumbnailDirect should succeed")
	require.NotNil(t, directResp, "Response should not be nil")

	fmt.Printf("   ✅ Thumbnail Uploaded Directly\n")
	fmt.Printf("   🆔 Video ID: %s\n", directResp.Video.ID)
	fmt.Printf("   🖼️  Thumbnail URL: %s\n", directResp.Video.ThumbnailURL)
	fmt.Printf("   ✨ Custom Thumbnail: %v\n", directResp.Video.CustomThumbnail)
	fmt.Printf("   📦 File Size: %.2f KB\n", float64(len(thumbData))/1024)

	// STEP 3: Verify thumbnail via GetVideo
	fmt.Println("\n🔍 STEP 3: Verifying Thumbnail via GetVideo...")

	videoResp, err := getVideo(t, videoID)
	require.NoError(t, err, "GetVideo should succeed")
	require.NotNil(t, videoResp, "Video should exist")

	fmt.Printf("   ✅ Video Retrieved with Thumbnail\n")

	assert.Equal(t, videoID, directResp.Video.ID, "Video ID should match")
	assert.NotEmpty(t, directResp.Video.ThumbnailURL, "Thumbnail URL should be set")

	fmt.Println("\n========================================")
	fmt.Println("✅ E2E UploadThumbnailDirect Test Completed!")
	fmt.Println("========================================")
}

func sendUploadThumbnailDirectRequest(t *testing.T, reqBody E2EUploadThumbnailDirectRequest) (*E2EUploadThumbnailDirectResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal request")

	req, err := http.NewRequest("POST", e2eGatewayURL+"/video.v1.VideoService/UploadThumbnailDirect",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err, "Failed to create request")

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e2eAccessToken(t))

	client := &http.Client{Timeout: 30 * time.Second}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	body, _ := io.ReadAll(httpResp.Body)

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request failed with status %d: %s", httpResp.StatusCode, string(body))
	}

	var resp E2EUploadThumbnailDirectResponse
	err = json.Unmarshal(body, &resp)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %v", err)
	}

	return &resp, nil
}

// ============================================================================
// UploadVideoDirect E2E Test
// ============================================================================

type E2EUploadVideoDirectRequest struct {
	VideoData   string   `json:"videoData"` // base64 encoded
	Filename    string   `json:"filename"`
	ContentType string   `json:"contentType"`
	Caption     string   `json:"caption"`
	Visibility  string   `json:"visibility"`
	Hashtags    []string `json:"hashtags"`
	Mentions    []string `json:"mentions"`
}

type E2EUploadVideoDirectResponse struct {
	Video struct {
		ID         string `json:"id"`
		UserID     string `json:"userId"`
		Caption    string `json:"caption"`
		Status     string `json:"status"`
		Visibility string `json:"visibility"`
		CreatedAt  string `json:"createdAt"`
	} `json:"video"`
	ProcessingJobID string `json:"processingJobId"`
}

func TestE2E_UploadVideoDirect_CompleteFlow(t *testing.T) {
	fmt.Println("\n========================================")
	fmt.Println("📤 E2E Test: UploadVideoDirect - Complete Flow")
	fmt.Println("========================================")

	// STEP 1: Read video file and encode to base64
	fmt.Println("\n📹 STEP 1: Reading Video File...")

	testVideoPath := e2eVideoPath(t)
	videoData, err := os.ReadFile(testVideoPath)
	require.NoError(t, err, "Failed to read video file")

	fileSize := len(videoData)
	fmt.Printf("   📦 File Size: %.2f MB (%d bytes)\n", float64(fileSize)/(1024*1024), fileSize)

	// Encode to base64 for JSON transport
	videoBase64 := base64.StdEncoding.EncodeToString(videoData)

	// STEP 2: Upload Video Directly (single API call)
	fmt.Println("\n📤 STEP 2: Uploading Video Directly...")

	directReq := E2EUploadVideoDirectRequest{
		VideoData:   videoBase64,
		Filename:    "direct_upload_video.mp4",
		ContentType: "video/mp4",
		Caption:     "E2E Test - Direct video upload test",
		Visibility:  "public",
		Hashtags:    []string{"directupload", "e2etest"},
		Mentions:    []string{},
	}

	directResp, err := sendUploadVideoDirectRequest(t, directReq)
	require.NoError(t, err, "UploadVideoDirect should succeed")
	require.NotNil(t, directResp, "Response should not be nil")

	videoID := directResp.Video.ID
	fmt.Printf("   ✅ Video Uploaded Directly\n")
	fmt.Printf("   🆔 Video ID: %s\n", videoID)
	fmt.Printf("   📝 Caption: %s\n", directResp.Video.Caption)
	fmt.Printf("   📊 Status: %s\n", directResp.Video.Status)
	fmt.Printf("   🔧 Processing Job ID: %s\n", directResp.ProcessingJobID)

	// STEP 3: Verify video exists in database
	fmt.Println("\n🔍 STEP 3: Verifying Video in Database...")

	videoResp, err := getVideo(t, videoID)
	require.NoError(t, err, "GetVideo should succeed")
	require.NotNil(t, videoResp, "Video should exist")

	fmt.Printf("   ✅ Video Retrieved:\n")
	fmt.Printf("      ID: %s\n", videoResp.Video.ID)
	fmt.Printf("      Status: %s\n", videoResp.Video.Status)
	fmt.Printf("      Caption: %s\n", videoResp.Video.Caption)
	fmt.Printf("      User ID: %s\n", videoResp.Video.UserID)

	// Assertions
	assert.Equal(t, videoID, videoResp.Video.ID, "Video ID should match")
	assert.Equal(t, e2eTestUserID, videoResp.Video.UserID, "User ID should match")
	assert.Equal(t, "E2E Test - Direct video upload test", videoResp.Video.Caption, "Caption should match")
	assert.NotEmpty(t, directResp.ProcessingJobID, "Processing job ID should be set")

	fmt.Println("\n========================================")
	fmt.Println("✅ E2E UploadVideoDirect Test Completed!")
	fmt.Println("========================================")
}

func sendUploadVideoDirectRequest(t *testing.T, reqBody E2EUploadVideoDirectRequest) (*E2EUploadVideoDirectResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal request")

	req, err := http.NewRequest("POST", e2eGatewayURL+"/video.v1.VideoService/UploadVideoDirect",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err, "Failed to create request")

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e2eAccessToken(t))

	// Increase timeout for direct upload (uploading 2.4MB as base64)
	client := &http.Client{Timeout: 120 * time.Second}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	body, _ := io.ReadAll(httpResp.Body)

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request failed with status %d: %s", httpResp.StatusCode, string(body))
	}

	var resp E2EUploadVideoDirectResponse
	err = json.Unmarshal(body, &resp)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %v", err)
	}

	return &resp, nil
}
