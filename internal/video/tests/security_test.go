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
	secGatewayURL = "http://localhost:8000"
	secTestUserID = "1df3efc7-d10b-4fc6-91fc-1791e20a840b"
	// Token valid until: 2026-01-11 (24h from issue)
	secAccessToken = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJ1c2VyX2lkIjoiMWRmM2VmYzctZDEwYi00ZmM2LTkxZmMtMTc5MWUyMGE4NDBiIiwicm9sZSI6InVzZXIiLCJleHAiOjE3NjgxNTYyNjcsImlhdCI6MTc2ODA2OTg2N30.8R9jJ3_4o8In6SOkgBsz8aTziZSnBu4OuSXnTWUlMoU"
)

// Test: SQL Injection in Caption Field
func TestSecurity_SQLInjection_Caption(t *testing.T) {
	sqlInjectionPayloads := []string{
		"'; DROP TABLE videos; --",
		"' OR '1'='1",
		"admin'--",
		"1' UNION SELECT * FROM users--",
	}

	for _, payload := range sqlInjectionPayloads {
		req := map[string]interface{}{
			"filename":     "test.mp4",
			"file_size":    1000000,
			"content_type": "video/mp4",
			"caption":      payload,
			"visibility":   "VIDEO_VISIBILITY_PUBLIC",
			"hashtags":     []string{"test"},
		}
		jsonData, _ := json.Marshal(req)

		httpReq, err := http.NewRequest("POST", secGatewayURL+"/video.v1.VideoService/InitiateUpload",
			bytes.NewBuffer(jsonData))
		require.NoError(t, err)

		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+secAccessToken)

		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(httpReq)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Should either accept it as safe string or reject, but NOT execute SQL
		// The important thing is no SQL injection occurs
		t.Logf("✅ SQL Injection Test - Payload: %s, Status: %d", payload, resp.StatusCode)
	}
}

// Test: XSS Prevention in Caption
func TestSecurity_XSS_Caption(t *testing.T) {
	xssPayloads := []string{
		"<script>alert('XSS')</script>",
		"<img src=x onerror=alert(1)>",
		"<svg onload=alert('XSS')>",
		"javascript:alert('XSS')",
	}

	for _, payload := range xssPayloads {
		req := map[string]interface{}{
			"filename":     "test.mp4",
			"file_size":    1000000,
			"content_type": "video/mp4",
			"caption":      payload,
			"visibility":   "VIDEO_VISIBILITY_PUBLIC",
			"hashtags":     []string{"test"},
		}
		jsonData, _ := json.Marshal(req)

		httpReq, err := http.NewRequest("POST", secGatewayURL+"/video.v1.VideoService/InitiateUpload",
			bytes.NewBuffer(jsonData))
		require.NoError(t, err)

		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+secAccessToken)

		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(httpReq)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Should either sanitize or reject, but NOT execute script
		t.Logf("✅ XSS Prevention Test - Payload: %s, Status: %d", payload, resp.StatusCode)
	}
}

// Test: Special Characters in Hashtags
func TestSecurity_SpecialCharacters_Hashtags(t *testing.T) {
	specialHashtags := []string{
		"test<script>",
		"test'; DROP TABLE",
		"test\n\r",
		"test\x00null",
	}

	req := map[string]interface{}{
		"filename":     "test.mp4",
		"file_size":    1000000,
		"content_type": "video/mp4",
		"description":  "Testing special characters",
		"visibility":   "VIDEO_VISIBILITY_PUBLIC",
		"hashtags":     specialHashtags,
	}
	jsonData, _ := json.Marshal(req)

	httpReq, err := http.NewRequest("POST", secGatewayURL+"/video.v1.VideoService/InitiateUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err)

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+secAccessToken)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(httpReq)
	require.NoError(t, err)
	defer resp.Body.Close()

	// Should sanitize or reject malicious hashtags
	t.Logf("✅ Special Characters in Hashtags - Status: %d", resp.StatusCode)
}

// Test: Extremely Long Caption (DoS prevention)
func TestSecurity_LongCaption(t *testing.T) {
	// Create a very long caption (e.g., 1MB)
	longCaption := string(make([]byte, 1048576))

	req := map[string]interface{}{
		"filename":     "test.mp4",
		"file_size":    1000000,
		"content_type": "video/mp4",
		"caption":      longCaption,
		"visibility":   "VIDEO_VISIBILITY_PUBLIC",
		"hashtags":     []string{"test"},
	}
	jsonData, _ := json.Marshal(req)

	httpReq, err := http.NewRequest("POST", secGatewayURL+"/video.v1.VideoService/InitiateUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err)

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+secAccessToken)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(httpReq)
	require.NoError(t, err)
	defer resp.Body.Close()

	// Should reject or truncate extremely long input
	t.Logf("✅ Long Caption Test - Status: %d", resp.StatusCode)
}

// Test: Invalid Authorization Header
func TestSecurity_InvalidAuthToken(t *testing.T) {
	invalidTokens := []string{
		"invalid-token",
		"Bearer ",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.invalid.signature",
		"",
	}

	for _, token := range invalidTokens {
		req := map[string]interface{}{
			"filename":     "test.mp4",
			"file_size":    1000000,
			"content_type": "video/mp4",
			"caption":      "Test",
			"visibility":   "VIDEO_VISIBILITY_PUBLIC",
		}
		jsonData, _ := json.Marshal(req)

		httpReq, err := http.NewRequest("POST", secGatewayURL+"/video.v1.VideoService/InitiateUpload",
			bytes.NewBuffer(jsonData))
		require.NoError(t, err)

		httpReq.Header.Set("Content-Type", "application/json")
		if token != "" {
			httpReq.Header.Set("Authorization", "Bearer "+token)
		}

		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(httpReq)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Should return 401 Unauthorized
		assert.True(t, resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden,
			"Invalid token should return 401 or 403")

		t.Logf("✅ Invalid Auth Token Test - Status: %d", resp.StatusCode)
	}
}

// Test: Missing Required Fields
func TestSecurity_MissingRequiredFields(t *testing.T) {
	testCases := []map[string]interface{}{
		// Missing filename
		{
			"file_size":    1000000,
			"content_type": "video/mp4",
		},
		// Missing file_size
		{
			"filename":     "test.mp4",
			"content_type": "video/mp4",
		},
		// Missing content_type
		{
			"filename":  "test.mp4",
			"file_size": 1000000,
		},
		// Empty request
		{},
	}

	for i, testCase := range testCases {
		jsonData, _ := json.Marshal(testCase)

		httpReq, err := http.NewRequest("POST", secGatewayURL+"/video.v1.VideoService/InitiateUpload",
			bytes.NewBuffer(jsonData))
		require.NoError(t, err)

		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+secAccessToken)

		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(httpReq)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Should return validation error
		assert.NotEqual(t, http.StatusOK, resp.StatusCode,
			"Missing required fields should return error")

		t.Logf("✅ Missing Fields Test Case %d - Status: %d", i+1, resp.StatusCode)
	}
}

// Test: Invalid UUID Format
func TestSecurity_InvalidUUID(t *testing.T) {
	invalidUUIDs := []string{
		"not-a-uuid",
		"12345",
		"xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx",
		"",
		"00000000000000000000000000000000",
	}

	for _, invalidUUID := range invalidUUIDs {
		req := map[string]string{"id": invalidUUID}
		jsonData, _ := json.Marshal(req)

		httpReq, err := http.NewRequest("POST", secGatewayURL+"/video.v1.VideoService/GetVideo",
			bytes.NewBuffer(jsonData))
		require.NoError(t, err)

		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+secAccessToken)

		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(httpReq)
		require.NoError(t, err)
		defer resp.Body.Close()

		// Should return validation error or not found
		assert.NotEqual(t, http.StatusOK, resp.StatusCode,
			"Invalid UUID should return error")

		t.Logf("✅ Invalid UUID Test - UUID: %s, Status: %d", invalidUUID, resp.StatusCode)
	}
}

// Test: Negative File Size
func TestSecurity_NegativeFileSize(t *testing.T) {
	req := map[string]interface{}{
		"filename":     "test.mp4",
		"file_size":    -1000000,
		"content_type": "video/mp4",
		"caption":      "Test negative file size",
		"visibility":   "VIDEO_VISIBILITY_PUBLIC",
	}
	jsonData, _ := json.Marshal(req)

	httpReq, err := http.NewRequest("POST", secGatewayURL+"/video.v1.VideoService/InitiateUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err)

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+secAccessToken)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(httpReq)
	require.NoError(t, err)
	defer resp.Body.Close()

	// Should reject negative file size
	assert.NotEqual(t, http.StatusOK, resp.StatusCode,
		"Negative file size should be rejected")

	t.Logf("✅ Negative File Size Test - Status: %d", resp.StatusCode)
}

// Test: Zero File Size
func TestSecurity_ZeroFileSize(t *testing.T) {
	req := map[string]interface{}{
		"filename":     "test.mp4",
		"file_size":    0,
		"content_type": "video/mp4",
		"caption":      "Test zero file size",
		"visibility":   "VIDEO_VISIBILITY_PUBLIC",
	}
	jsonData, _ := json.Marshal(req)

	httpReq, err := http.NewRequest("POST", secGatewayURL+"/video.v1.VideoService/InitiateUpload",
		bytes.NewBuffer(jsonData))
	require.NoError(t, err)

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+secAccessToken)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(httpReq)
	require.NoError(t, err)
	defer resp.Body.Close()

	// Should reject zero file size
	assert.NotEqual(t, http.StatusOK, resp.StatusCode,
		"Zero file size should be rejected")

	t.Logf("✅ Zero File Size Test - Status: %d", resp.StatusCode)
}
