package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
)

// BotVerifier validates anti-bot tokens for anonymous link creation.
type BotVerifier interface {
	Verify(ctx context.Context, token, remoteIP string) error
}

// NoopBotVerifier allows anonymous requests without a bot token (development only).
type NoopBotVerifier struct{}

func (NoopBotVerifier) Verify(_ context.Context, _, _ string) error { return nil }

// TurnstileVerifier validates Cloudflare Turnstile tokens via the official siteverify API.
type TurnstileVerifier struct {
	secretKey string
	endpoint  string
	client    *http.Client
}

// NewTurnstileVerifier creates a Cloudflare Turnstile verifier.
func NewTurnstileVerifier(secretKey string) *TurnstileVerifier {
	return &TurnstileVerifier{
		secretKey: secretKey,
		endpoint:  "https://challenges.cloudflare.com/turnstile/v0/siteverify",
		client:    &http.Client{Timeout: 5 * time.Second},
	}
}

func (v *TurnstileVerifier) Verify(ctx context.Context, token, remoteIP string) error {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return apperror.BadRequest(apperror.CodeBotCheckFailed, "Bot verification token is required for anonymous link creation.", "bot_token")
	}

	form := url.Values{}
	form.Set("secret", v.secretKey)
	form.Set("response", tok)
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return apperror.Internal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := v.client.Do(req)
	if err != nil {
		return apperror.BadRequest(apperror.CodeBotCheckFailed, "Bot verification service could not be reached. Please retry.", "bot_token")
	}
	defer resp.Body.Close()

	var result struct {
		Success bool `json:"success"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || !result.Success {
		return apperror.BadRequest(apperror.CodeBotCheckFailed, "Bot verification failed. Please complete the challenge and retry.", "bot_token")
	}
	return nil
}
