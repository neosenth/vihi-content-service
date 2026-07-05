package tests

import (
	"os"
	"testing"
)

func e2eEnv(t *testing.T, key string) string {
	t.Helper()
	v := os.Getenv(key)
	if v == "" {
		t.Skipf("Skipping E2E test: env %s is not set", key)
	}
	return v
}

func e2eExistingFilePath(t *testing.T, key string) string {
	t.Helper()
	path := e2eEnv(t, key)
	if _, err := os.Stat(path); err != nil {
		t.Skipf("Skipping E2E test: %s points to missing file (%s): %v", key, path, err)
	}
	return path
}

func e2eAccessToken(t *testing.T) string {
	t.Helper()
	return e2eEnv(t, "VIHI_E2E_ACCESS_TOKEN")
}

func e2eVideoPath(t *testing.T) string {
	t.Helper()
	return e2eExistingFilePath(t, "VIHI_E2E_VIDEO_PATH")
}

func e2eThumbnailPath(t *testing.T) string {
	t.Helper()
	return e2eExistingFilePath(t, "VIHI_E2E_THUMBNAIL_PATH")
}
