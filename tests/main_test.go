package tests

import (
	"fmt"
	"os"
	"testing"
)

// Integration tests require a running Postgres, Redis, and optional Kafka.
// To run them, set VIHI_E2E_RUN=1 and provide required env vars (e.g. DATABASE_URL, REDIS_ADDR).
func TestMain(m *testing.M) {
	if os.Getenv("VIHI_E2E_RUN") != "1" {
		fmt.Println("Skipping vihi-user-service integration tests (set VIHI_E2E_RUN=1 to enable).")
		os.Exit(0)
	}
	os.Exit(m.Run())
}
