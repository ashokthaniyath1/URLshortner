package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/ashok/make-the-link-little/backend/internal/shortcode"
)

const (
	APIKeyPrefix = "ltl_live_"
	apiKeyRandN  = 32
)

// GenerateRefreshToken produces a 256-bit random opaque refresh token and its SHA-256 hex digest.
func GenerateRefreshToken() (raw string, hash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("generate refresh token: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(buf)
	return raw, HashToken(raw), nil
}

// GenerateAPIKey produces a scoped API key (ltl_live_<32 Base62 chars>), its display prefix, and SHA-256 digest.
func GenerateAPIKey() (raw string, prefix string, hash string, err error) {
	randPart, err := shortcode.Generate(apiKeyRandN)
	if err != nil {
		return "", "", "", fmt.Errorf("generate api key: %w", err)
	}
	raw = APIKeyPrefix + randPart
	prefix = raw[:13] // "ltl_live_XXXX"
	return raw, prefix, HashToken(raw), nil
}

// HashToken returns the lowercase hex-encoded SHA-256 digest of a token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
