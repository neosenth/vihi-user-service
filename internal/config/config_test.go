package config

import (
	"testing"
	"time"
)

func TestValidateRequiresExplicitGigServiceInCluster(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("GIG_SERVICE_URL", "")

	cfg := &Config{
		Gig: GigServiceConfig{
			BaseURL: "http://localhost:8011",
			Timeout: 5 * time.Second,
		},
	}

	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error when GIG_SERVICE_URL is not explicitly set in Kubernetes")
	}
}

func TestValidateAllowsClusterGigServiceURL(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("GIG_SERVICE_URL", "http://gig-service:8011")

	cfg := &Config{
		Gig: GigServiceConfig{
			BaseURL: "http://gig-service:8011",
			Timeout: 5 * time.Second,
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected cluster gig service URL to validate, got %v", err)
	}
}
