package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
)

const (
	argonMemory      = 64 * 1024 // 64 MiB
	argonIterations  = 3
	argonParallelism = 2
	argonSaltLen     = 16
	argonKeyLen      = 32

	MinPasswordLength = 10
	MaxPasswordLength = 128
)

// ValidatePassword enforces baseline password length rules.
func ValidatePassword(password string) error {
	if len(password) < MinPasswordLength {
		return apperror.BadRequest(apperror.CodeWeakPassword, "Password must be at least 10 characters long.", "password")
	}
	if len(password) > MaxPasswordLength {
		return apperror.BadRequest(apperror.CodeWeakPassword, "Password must not exceed 128 characters.", "password")
	}
	return nil
}

// HashPassword hashes a plaintext password with Argon2id and a random 16-byte salt in PHC format.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate argon2 salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonParallelism, argonKeyLen)

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonIterations, argonParallelism, b64Salt, b64Hash), nil
}

// VerifyPassword checks a plaintext password against a PHC-encoded Argon2id hash in constant time.
func VerifyPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("invalid argon2id hash format")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("unsupported argon2id version")
	}
	var memory, iterations uint32
	var parallelism uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil {
		return false, errors.New("invalid argon2id parameters")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("decode salt: %w", err)
	}
	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("decode hash: %w", err)
	}

	computed := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(expectedHash)))
	if subtle.ConstantTimeCompare(computed, expectedHash) == 1 {
		return true, nil
	}
	return false, nil
}

// VerifyDummyPassword performs an Argon2id derivation with the exact production cost parameters
// to equalize login response timing when a queried email address does not exist.
func VerifyDummyPassword(password string) {
	var dummySalt [argonSaltLen]byte
	var dummyHash [argonKeyLen]byte
	computed := argon2.IDKey([]byte(password), dummySalt[:], argonIterations, argonMemory, argonParallelism, argonKeyLen)
	_ = subtle.ConstantTimeCompare(computed, dummyHash[:])
}
