package auth

import (
	"encoding/base32"
	"testing"
	"time"
)

// RFC 6238 Appendix B, SHA-1 secret "12345678901234567890" (6-digit tail of
// the published 8-digit codes).
func TestTOTPCodeRFC6238Vectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	cases := map[int64]string{
		59:          "287082",
		1111111109:  "081804",
		1111111111:  "050471",
		1234567890:  "005924",
		2000000000:  "279037",
		20000000000: "353130",
	}
	for unix, want := range cases {
		got, err := TOTPCode(secret, unix/30)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("t=%d: got %s want %s", unix, got, want)
		}
	}
}

func TestVerifyTOTPWindowAndReplay(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	step := now.Unix() / 30
	code, _ := TOTPCode(secret, step)

	got, ok := VerifyTOTP(secret, code, 0, now)
	if !ok || got != step {
		t.Fatalf("current code rejected")
	}
	if _, ok := VerifyTOTP(secret, code, step, now); ok {
		t.Fatalf("replayed code accepted")
	}
	prev, _ := TOTPCode(secret, step-1)
	if _, ok := VerifyTOTP(secret, prev, 0, now); !ok {
		t.Fatalf("previous-step code (clock drift) rejected")
	}
	old, _ := TOTPCode(secret, step-3)
	if _, ok := VerifyTOTP(secret, old, 0, now); ok {
		t.Fatalf("90s-old code accepted")
	}
	if _, ok := VerifyTOTP(secret, "12345", 0, now); ok {
		t.Fatalf("short code accepted")
	}
}
