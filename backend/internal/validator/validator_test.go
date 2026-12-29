package validator

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

func TestValidateDestinationURL(t *testing.T) {
	v := New([]string{"ltl.sh", "localhost"}, []string{"phishing.test", "malware.test"})

	tests := []struct {
		name     string
		raw      string
		utm      domain.UTMParams
		wantCode string
		wantSub  string
	}{
		{
			name:    "valid https url",
			raw:     "https://example.com/product/launch",
			wantSub: "https://example.com/product/launch",
		},
		{
			name:    "valid http url with utm merge",
			raw:     "http://example.com/docs?page=1",
			utm:     domain.UTMParams{UTMSource: "newsletter", UTMMedium: "email", UTMCampaign: "q4"},
			wantSub: "utm_source=newsletter",
		},
		{
			name:     "empty url",
			raw:      "   ",
			wantCode: apperror.CodeInvalidLongURL,
		},
		{
			name:     "too long url",
			raw:      "https://example.com/" + strings.Repeat("a", MaxURLLength),
			wantCode: apperror.CodeInvalidLongURL,
		},
		{
			name:     "disallowed javascript scheme",
			raw:      "javascript:alert(1)",
			wantCode: apperror.CodeInvalidLongURL,
		},
		{
			name:     "disallowed ftp scheme",
			raw:      "ftp://files.example.com/archive.tar.gz",
			wantCode: apperror.CodeInvalidScheme,
		},
		{
			name:     "userinfo embedded rejected",
			raw:      "https://user:pass@example.com/secret",
			wantCode: apperror.CodeInvalidLongURL,
		},
		{
			name:     "recursive short domain loop",
			raw:      "https://ltl.sh/launch27",
			wantCode: apperror.CodeAlreadyShortLink,
		},
		{
			name:     "subdomain of short domain loop",
			raw:      "https://app.ltl.sh/abc",
			wantCode: apperror.CodeAlreadyShortLink,
		},
		{
			name:     "ssrf loopback ipv4",
			raw:      "http://127.0.0.1:8080/internal",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf rfc1918 private",
			raw:      "http://10.0.0.5/admin",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf cloud metadata",
			raw:      "http://169.254.169.254/latest/meta-data/",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf ipv6 loopback",
			raw:      "http://[::1]:9090/metrics",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf internal hostname",
			raw:      "http://db.internal/status",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf decimal integer loopback",
			raw:      "http://2130706433/admin",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf decimal integer cloud metadata",
			raw:      "http://2852039166/latest/meta-data",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf hex loopback",
			raw:      "http://0x7f000001/secret",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf octal loopback",
			raw:      "http://0177.0.0.1/secret",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf shorthand loopback",
			raw:      "http://127.1/secret",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "ssrf bare metadata host",
			raw:      "http://metadata.goog/computeMetadata/v1/",
			wantCode: apperror.CodeSSRFBlockedHost,
		},
		{
			name:     "control characters rejected",
			raw:      "https://example.com/ok\r\nX-Injected: 1",
			wantCode: apperror.CodeInvalidLongURL,
		},
		{
			name:     "abuse blocklisted domain",
			raw:      "https://phishing.test/login",
			wantCode: apperror.CodeFailedAbuseCheck,
		},
		{
			name:     "abuse blocklisted subdomain",
			raw:      "https://fake.malware.test/dl",
			wantCode: apperror.CodeFailedAbuseCheck,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := v.ValidateDestinationURL(tc.raw, tc.utm)
			if tc.wantCode != "" {
				if err == nil {
					t.Fatalf("expected error code %s, got nil (url=%s)", tc.wantCode, got)
				}
				var appErr *apperror.AppError
				if !errors.As(err, &appErr) {
					t.Fatalf("expected *apperror.AppError, got %T", err)
				}
				if appErr.Code != tc.wantCode {
					t.Fatalf("expected code %s, got %s (%s)", tc.wantCode, appErr.Code, appErr.Message)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("expected %q to contain %q", got, tc.wantSub)
			}
		})
	}
}

func TestValidateCustomSlug(t *testing.T) {
	v := New([]string{"ltl.sh"}, nil)

	tests := []struct {
		name     string
		slug     string
		wantCode string
	}{
		{"empty allowed", "", ""},
		{"valid alphanumeric dash underscore", "launch_2027-v2", ""},
		{"too short", "ab", apperror.CodeInvalidKeyword},
		{"invalid chars", "bad/slug", apperror.CodeInvalidKeyword},
		{"spaces rejected", "my slug", apperror.CodeInvalidKeyword},
		{"too long", strings.Repeat("a", 33), apperror.CodeInvalidKeyword},
		{"reserved api", "api", apperror.CodeReservedSlug},
		{"reserved case insensitive", "ADMIN", apperror.CodeReservedSlug},
		{"reserved health", "health", apperror.CodeReservedSlug},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := v.ValidateCustomSlug(tc.slug)
			if tc.wantCode == "" && err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.slug, err)
			}
			if tc.wantCode != "" {
				var appErr *apperror.AppError
				if !errors.As(err, &appErr) || appErr.Code != tc.wantCode {
					t.Fatalf("expected code %s for %q, got %v", tc.wantCode, tc.slug, err)
				}
			}
		})
	}
}

func TestResolveExpiry(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	if exp, err := ResolveExpiry("never", nil, now); err != nil || exp != nil {
		t.Fatalf("expected nil expiry for never, got %v, %v", exp, err)
	}
	if exp, err := ResolveExpiry("24h", nil, now); err != nil || !exp.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("expected +24h expiry, got %v, %v", exp, err)
	}
	past := now.Add(-time.Minute)
	if _, err := ResolveExpiry("", &past, now); err == nil {
		t.Fatal("expected error for past expires_at")
	}
	if _, err := ResolveExpiry("999y", nil, now); err == nil {
		t.Fatal("expected error for unsupported expires_in")
	}
}
