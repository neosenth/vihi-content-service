package tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	gatewayURL = "http://localhost:8000"
	testUserID = "1df3efc7-d10b-4fc6-91fc-1791e20a840b"
	// Access token from authentication (expires: 1768156267 - 24h validity)
	// Token valid until: 2026-01-11 (24h from issue)
	accessToken = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJ1c2VyX2lkIjoiMWRmM2VmYzctZDEwYi00ZmM2LTkxZmMtMTc5MWUyMGE4NDBiIiwicm9sZSI6InVzZXIiLCJleHAiOjE3NjgxNTYyNjcsImlhdCI6MTc2ODA2OTg2N30.8R9jJ3_4o8In6SOkgBsz8aTziZSnBu4OuSXnTWUlMoU"
)

type InitiateUploadRequest struct {
	Filename    string   `json:"filename"`
	FileSize    int64    `json:"file_size"`
	ContentType string   `json:"content_type"`
	Caption     string   `json:"caption"`
	Visibility  string   `json:"visibility"`
	Hashtags    []string `json:"hashtags"`
	Mentions    []string `json:"mentions"`
}

type InitiateUploadResponse struct {
	VideoID     string            `json:"videoId"`
	UploadURL   string            `json:"uploadUrl"`
	Headers     map[string]string `json:"headers"`
	ExpiresAt   string            `json:"expiresAt"`
	IsMultipart bool              `json:"isMultipart"`
}

func TestInitiateUpload_SmallVideo(t *testing.T) {
	// Arrange
	reqBody := InitiateUploadRequest{
		Filename:    "test-video.mp4",
		FileSize:    5242880, // 5MB
		ContentType: "video/mp4",
		Caption:     "Test video upload - Automated test",
		Visibility:  "VIDEO_VISIBILITY_PUBLIC",
		Hashtags:    []string{"test", "qa", "automated"},
		Mentions:    []string{},
	}

	// Act
	resp, err := sendInitiateUploadRequest(t, reqBody)

	// Assert
	require.NoError(t, err, "Request should not fail")
	require.NotNil(t, resp, "Response should not be nil")

	// Validate videoId (UUID format)
	assert.NotEmpty(t, resp.VideoID, "VideoID should not be empty")
	assert.Len(t, resp.VideoID, 36, "VideoID should be 36 chars (UUID format)")

	// Validate uploadUrl
	assert.NotEmpty(t, resp.UploadURL, "UploadURL should not be empty")
	assert.Contains(t, resp.UploadURL, "132e8c99c8b82c75e31ee2c50721887e.r2.cloudflarestorage.com",
		"UploadURL should contain R2 domain")
	assert.Contains(t, resp.UploadURL, "certainity", "UploadURL should contain bucket name")

	// Validate headers
	assert.NotNil(t, resp.Headers, "Headers should not be nil")
	assert.Equal(t, "video/mp4", resp.Headers["Content-Type"],
		"Headers should contain correct Content-Type")

	// Validate expiresAt (should be ~15 mins in future)
	assert.NotEmpty(t, resp.ExpiresAt, "ExpiresAt should not be empty")

	// Validate isMultipart (should be false for < 100MB)
	assert.False(t, resp.IsMultipart, "IsMultipart should be false for files < 100MB")

	t.Logf("✅ Test Passed - VideoID: %s", resp.VideoID)
}

func TestInitiateUpload_LargeVideo_Multipart(t *testing.T) {
	// Arrange
	reqBody := InitiateUploadRequest{
		Filename:    "large-video.mp4",
		FileSize:    209715200, // 200MB (> 100MB threshold)
		ContentType: "video/mp4",
		Caption:     "Large video - triggers multipart",
		Visibility:  "VIDEO_VISIBILITY_PUBLIC",
		Hashtags:    []string{"test", "large"},
		Mentions:    []string{},
	}

	// Act
	resp, err := sendInitiateUploadRequest(t, reqBody)

	// Assert
	require.NoError(t, err, "Request should not fail")
	require.NotNil(t, resp, "Response should not be nil")

	// For large files, isMultipart should be true
	assert.True(t, resp.IsMultipart, "IsMultipart should be true for files > 100MB")

	t.Logf("✅ Test Passed - Multipart Upload - VideoID: %s", resp.VideoID)
}

func TestInitiateUpload_InvalidContentType(t *testing.T) {
	// Arrange
	reqBody := InitiateUploadRequest{
		Filename:    "document.pdf",
		FileSize:    1048576,
		ContentType: "application/pdf", // Invalid - not a video type
		Caption:     "Invalid content type test",
		Visibility:  "VIDEO_VISIBILITY_PUBLIC",
		Hashtags:    []string{"test"},
		Mentions:    []string{},
	}

	// Act
	jsonData, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("POST", gatewayURL+"/video.v1.VideoService/InitiateUpload",
		bytes.NewBuffer(jsonData))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)

	// Assert
	require.NoError(t, err, "HTTP request should not fail")
	defer httpResp.Body.Close()

	// Should return error status (400 or similar)
	assert.NotEqual(t, http.StatusOK, httpResp.StatusCode,
		"Should return error for invalid content type")

	t.Logf("✅ Test Passed - Invalid content type rejected with status: %d", httpResp.StatusCode)
}

func TestInitiateUpload_FileTooLarge(t *testing.T) {
	// Arrange
	reqBody := InitiateUploadRequest{
		Filename:    "huge-video.mp4",
		FileSize:    524288001, // 500MB + 1 byte (exceeds MAX_VIDEO_SIZE)
		ContentType: "video/mp4",
		Caption:     "File too large test",
		Visibility:  "VIDEO_VISIBILITY_PUBLIC",
		Hashtags:    []string{"test"},
		Mentions:    []string{},
	}

	// Act
	jsonData, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("POST", gatewayURL+"/video.v1.VideoService/InitiateUpload",
		bytes.NewBuffer(jsonData))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)

	// Assert
	require.NoError(t, err, "HTTP request should not fail")
	defer httpResp.Body.Close()

	// Should return error status
	assert.NotEqual(t, http.StatusOK, httpResp.StatusCode,
		"Should return error for file exceeding max size")

	t.Logf("✅ Test Passed - File size limit enforced with status: %d", httpResp.StatusCode)
}

func TestInitiateUpload_MissingAuthentication(t *testing.T) {
	// Arrange
	reqBody := InitiateUploadRequest{
		Filename:    "test-video.mp4",
		FileSize:    5242880,
		ContentType: "video/mp4",
		Caption:     "Missing auth test",
		Visibility:  "VIDEO_VISIBILITY_PUBLIC",
		Hashtags:    []string{"test"},
		Mentions:    []string{},
	}

	// Act - NO X-User-ID header
	jsonData, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("POST", gatewayURL+"/video.v1.VideoService/InitiateUpload",
		bytes.NewBuffer(jsonData))
	req.Header.Set("Content-Type", "application/json")
	// Intentionally not setting X-User-ID

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)

	// Assert
	require.NoError(t, err, "HTTP request should not fail")
	defer httpResp.Body.Close()

	// Should return 401 Unauthorized or 403 Forbidden
	assert.True(t, httpResp.StatusCode == http.StatusUnauthorized ||
		httpResp.StatusCode == http.StatusForbidden,
		"Should return authentication error")

	t.Logf("✅ Test Passed - Authentication required, returned status: %d", httpResp.StatusCode)
}

// Helper function to send InitiateUpload request
func sendInitiateUploadRequest(t *testing.T, reqBody InitiateUploadRequest) (*InitiateUploadResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal request")

	req, err := http.NewRequest("POST", gatewayURL+"/video.v1.VideoService/InitiateUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err, "Failed to create request")

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	assert.Equal(t, http.StatusOK, httpResp.StatusCode, "Expected HTTP 200 OK")

	var resp InitiateUploadResponse
	err = json.NewDecoder(httpResp.Body).Decode(&resp)
	if err != nil {
		return nil, err
	}

	return &resp, nil
}
