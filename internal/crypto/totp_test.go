package crypto

import (
	"testing"
	"time"
)

func TestTOTPGenerateAndVerify(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret error: %v", err)
	}
	if len(secret) < 20 {
		t.Fatalf("unexpected secret length: %d", len(secret))
	}

	now := time.Unix(1766000000, 0).UTC()
	code, err := GenerateCurrentTOTP(secret, now)
	if err != nil {
		t.Fatalf("GenerateCurrentTOTP error: %v", err)
	}
	if len(code) != 6 {
		t.Fatalf("expected 6-digit code, got %q", code)
	}

	if !VerifyTOTP(secret, code, now) {
		t.Fatal("expected valid TOTP at current step")
	}
	// +/- 30s tolerance should pass
	if !VerifyTOTP(secret, code, now.Add(29*time.Second)) {
		t.Fatal("expected valid TOTP within +30s tolerance")
	}
	if !VerifyTOTP(secret, code, now.Add(-29*time.Second)) {
		t.Fatal("expected valid TOTP within -30s tolerance")
	}
	// +90s should fail
	if VerifyTOTP(secret, code, now.Add(90*time.Second)) {
		t.Fatal("expected TOTP to expire after +90s")
	}
	if VerifyTOTP(secret, "000000", now) && code != "000000" {
		t.Fatal("expected wrong TOTP code to fail")
	}
}
