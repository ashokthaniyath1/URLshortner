package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

const jwtIssuer = "make-the-link-little"

// JWTClaims represents the signed HS256 access token payload.
type JWTClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	TokenID   string `json:"jti"`
}

// JWTManager signs and validates short-lived HS256 JWT access tokens using stdlib crypto.
type JWTManager struct {
	secret []byte
	ttl    time.Duration
}

// NewJWTManager constructs a JWTManager.
func NewJWTManager(secret string, ttl time.Duration) *JWTManager {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	return &JWTManager{
		secret: []byte(secret),
		ttl:    ttl,
	}
}

// TTL returns the configured access token lifetime.
func (m *JWTManager) TTL() time.Duration { return m.ttl }

// Sign creates a compact HS256 JWT string for the given user identity.
func (m *JWTManager) Sign(userID, email, role string, now time.Time) (string, error) {
	if len(m.secret) == 0 {
		return "", errors.New("jwt signing secret is empty")
	}
	headerBytes := []byte(`{"alg":"HS256","typ":"JWT"}`)
	claims := JWTClaims{
		Issuer:    jwtIssuer,
		Subject:   userID,
		Email:     email,
		Role:      role,
		IssuedAt:  now.UTC().Unix(),
		ExpiresAt: now.UTC().Add(m.ttl).Unix(),
		TokenID:   uuid.NewString(),
	}
	payloadBytes, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}

	hEnc := base64.RawURLEncoding.EncodeToString(headerBytes)
	pEnc := base64.RawURLEncoding.EncodeToString(payloadBytes)
	signingInput := hEnc + "." + pEnc

	sig := m.computeMAC(signingInput)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// Verify validates signature, algorithm, issuer, and expiration of a compact HS256 JWT.
func (m *JWTManager) Verify(token string, now time.Time) (*JWTClaims, error) {
	if len(m.secret) == 0 {
		return nil, errors.New("jwt signing secret is empty")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed jwt")
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("invalid jwt header encoding")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(headerBytes, &hdr); err != nil || hdr.Alg != "HS256" {
		return nil, errors.New("unsupported jwt algorithm")
	}

	expectedSig := m.computeMAC(parts[0] + "." + parts[1])
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(gotSig, expectedSig) {
		return nil, errors.New("invalid jwt signature")
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("invalid jwt payload encoding")
	}
	var claims JWTClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, errors.New("invalid jwt claims json")
	}
	if claims.Issuer != jwtIssuer || claims.Subject == "" {
		return nil, errors.New("invalid jwt issuer or subject")
	}
	if now.UTC().Unix() >= claims.ExpiresAt {
		return nil, errors.New("jwt expired")
	}
	return &claims, nil
}

func (m *JWTManager) computeMAC(input string) []byte {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(input))
	return mac.Sum(nil)
}
