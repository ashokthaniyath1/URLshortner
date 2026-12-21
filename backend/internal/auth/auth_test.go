package auth

import (
	"strings"
	"testing"
	"time"
)

func TestPasswordHashingAndValidation(t *testing.T) {
	if err := ValidatePassword("short"); err == nil {
		t.Fatal("expected weak password error")
	}
	if err := ValidatePassword("StrongPass!2026"); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}

	hash, err := HashPassword("StrongPass!2026")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Fatalf("unexpected PHC format: %q", hash)
	}
	ok, err := VerifyPassword("StrongPass!2026", hash)
	if err != nil || !ok {
		t.Fatalf("expected password verification success, ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword("WrongPass!2026", hash)
	if err != nil || ok {
		t.Fatalf("expected wrong password rejection, ok=%v err=%v", ok, err)
	}
}

func TestJWTManagerSignAndVerify(t *testing.T) {
	mgr := NewJWTManager("super-secret-signing-key-32-bytes-min!", 15*time.Minute)
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	tok, err := mgr.Sign("usr_123", "alice@example.com", "user", now)
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}

	claims, err := mgr.Verify(tok, now.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if claims.Subject != "usr_123" || claims.Email != "alice@example.com" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	// Expired token must be rejected
	if _, err := mgr.Verify(tok, now.Add(16*time.Minute)); err == nil {
		t.Fatal("expected error for expired JWT")
	}

	// Tampered token must be rejected
	if _, err := mgr.Verify(tok+"tamper", now.Add(time.Minute)); err == nil {
		t.Fatal("expected error for tampered JWT")
	}
}

func TestTokenAndAPIKeyGeneration(t *testing.T) {
	rawRef, hashRef, err := GenerateRefreshToken()
	if err != nil || len(rawRef) < 32 || len(hashRef) != 64 {
		t.Fatalf("unexpected refresh token: rawLen=%d hashLen=%d err=%v", len(rawRef), len(hashRef), err)
	}
	if HashToken(rawRef) != hashRef {
		t.Fatal("refresh token hash mismatch")
	}

	rawKey, prefix, hashKey, err := GenerateAPIKey()
	if err != nil {
		t.Fatalf("GenerateAPIKey failed: %v", err)
	}
	if !strings.HasPrefix(rawKey, APIKeyPrefix) || len(prefix) != 13 || len(hashKey) != 64 {
		t.Fatalf("unexpected api key: prefix=%q hashLen=%d", prefix, len(hashKey))
	}
}
