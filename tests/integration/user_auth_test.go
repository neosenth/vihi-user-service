package integration

import (
	"testing"
)

// TestPlaceholder runs when VIHI_E2E_RUN=1. Add real integration tests here that use
// a test database and Redis (e.g. testcontainers or CI env) to test Register -> VerifyRegisterOTP -> Authenticate -> GetMe.
func TestPlaceholder(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	// Placeholder: replace with real flow when DB/Redis are available in CI
	t.Log("Integration test placeholder; add Register/Verify/Auth flow when env is configured")
}
