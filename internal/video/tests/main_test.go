package tests

import (
	"fmt"
	"os"
	"testing"
)

// These tests are end-to-end/integration tests that require a running gateway and real dependencies.
// To run them, set VIHI_E2E_RUN=1 and provide required env vars (see e2e_env_test.go).
func TestMain(m *testing.M) {
	if os.Getenv("VIHI_E2E_RUN") != "1" {
		fmt.Println("Skipping vihi-video-service integration tests (set VIHI_E2E_RUN=1 to enable).")
		os.Exit(0)
	}
	os.Exit(m.Run())
}
