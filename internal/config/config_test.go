package config

import "testing"

func TestLoadReviewerOTPConfigPrefersAppReviewerEnv(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-jwt-secret-32-chars-long-value!!")
	t.Setenv("APP_REVIEWER_TEST_PHONE", "+15550001111")
	t.Setenv("APP_REVIEWER_TEST_OTP", "111111")
	t.Setenv("PLAY_REVIEWER_TEST_PHONE", "+15550002222")
	t.Setenv("PLAY_REVIEWER_TEST_OTP", "222222")

	cfg := Load()

	if cfg.OTP.TestReviewerPhone != "+15550001111" {
		t.Fatalf("expected APP reviewer phone, got %q", cfg.OTP.TestReviewerPhone)
	}
	if cfg.OTP.TestReviewerOTP != "111111" {
		t.Fatalf("expected APP reviewer OTP, got %q", cfg.OTP.TestReviewerOTP)
	}
}

func TestLoadReviewerOTPConfigFallsBackToPlayEnv(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-jwt-secret-32-chars-long-value!!")
	t.Setenv("APP_REVIEWER_TEST_PHONE", "")
	t.Setenv("APP_REVIEWER_TEST_OTP", "")
	t.Setenv("PLAY_REVIEWER_TEST_PHONE", "+15550002222")
	t.Setenv("PLAY_REVIEWER_TEST_OTP", "222222")

	cfg := Load()

	if cfg.OTP.TestReviewerPhone != "+15550002222" {
		t.Fatalf("expected PLAY fallback reviewer phone, got %q", cfg.OTP.TestReviewerPhone)
	}
	if cfg.OTP.TestReviewerOTP != "222222" {
		t.Fatalf("expected PLAY fallback reviewer OTP, got %q", cfg.OTP.TestReviewerOTP)
	}
}
