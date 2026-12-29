package apperror

import (
	"errors"
	"net/http"
)

// Error codes aligned with API_SPEC.md.
const (
	CodeInvalidJSON          = "INVALID_JSON"
	CodeInvalidLongURL       = "INVALID_ARG_LONG_URL"
	CodeInvalidScheme        = "INVALID_ARG_SCHEME"
	CodeAlreadyShortLink     = "ALREADY_SHORT_LINK"
	CodeSSRFBlockedHost      = "SSRF_BLOCKED_HOST"
	CodeFailedAbuseCheck     = "FAILED_ABUSE_CHECK"
	CodeInvalidKeyword       = "INVALID_ARG_KEYWORD"
	CodeReservedSlug         = "RESERVED_SLUG"
	CodeInvalidExpiry        = "INVALID_EXPIRY"
	CodeKeywordAlreadyExists = "KEYWORD_ALREADY_EXISTS"
	CodeLinkNotFound         = "LINK_NOT_FOUND"
	CodeLinkInactiveExpired  = "LINK_INACTIVE_OR_EXPIRED"
	CodeRateLimitExceeded    = "RATE_LIMIT_EXCEEDED"
	CodeUnauthorized         = "UNAUTHORIZED"
	CodeForbidden            = "FORBIDDEN"
	CodeInvalidCredentials   = "INVALID_CREDENTIALS"
	CodeEmailAlreadyExists   = "EMAIL_ALREADY_EXISTS"
	CodeInvalidEmail         = "INVALID_EMAIL"
	CodeWeakPassword         = "WEAK_PASSWORD"
	CodeInvalidRefreshToken  = "INVALID_REFRESH_TOKEN"
	CodeInvalidAPIKey        = "INVALID_API_KEY"
	CodeInsufficientScope    = "INSUFFICIENT_SCOPE"
	CodeInvalidScope         = "INVALID_SCOPE"
	CodeBotCheckFailed       = "BOT_CHECK_FAILED"
	CodeQuotaExceeded        = "QUOTA_EXCEEDED"
	CodeSubscriptionNotFound = "SUBSCRIPTION_NOT_FOUND"
	CodeSubscriptionInactive = "SUBSCRIPTION_INACTIVE"
	CodeWorkspaceNotFound    = "WORKSPACE_NOT_FOUND"
	CodeDomainNotFound       = "DOMAIN_NOT_FOUND"
	CodeDomainAlreadyExists  = "DOMAIN_ALREADY_EXISTS"
	CodeInvalidDomain        = "INVALID_DOMAIN"
	CodeDomainNotVerified    = "DOMAIN_NOT_VERIFIED"
	CodeTagNotFound          = "TAG_NOT_FOUND"
	CodeInvalidTag           = "INVALID_TAG"
	CodeQRCodeNotFound       = "QR_CODE_NOT_FOUND"
	CodeInvalidQRColor       = "INVALID_QR_COLOR"
	CodeInvalidCSV           = "INVALID_CSV"
	CodePageNotFound         = "PAGE_NOT_FOUND"
	CodePageSlugExists       = "PAGE_SLUG_ALREADY_EXISTS"
	CodeInvalidPageSlug      = "INVALID_PAGE_SLUG"
	CodeCampaignNotFound     = "CAMPAIGN_NOT_FOUND"
	CodeInvalidCampaign      = "INVALID_CAMPAIGN"
	CodePayloadTooLarge      = "PAYLOAD_TOO_LARGE"
	CodeInternalError        = "INTERNAL_ERROR"
)

// AppError represents a structured client-safe error with HTTP status mapping.
type AppError struct {
	Code       string
	Message    string
	Field      string
	HTTPStatus int
	Err        error
}

func (e *AppError) Error() string {
	if e.Err != nil {
		return e.Code + ": " + e.Message + " (" + e.Err.Error() + ")"
	}
	return e.Code + ": " + e.Message
}

func (e *AppError) Unwrap() error {
	return e.Err
}

// New creates a new structured AppError.
func New(status int, code, message, field string) *AppError {
	return &AppError{
		Code:       code,
		Message:    message,
		Field:      field,
		HTTPStatus: status,
	}
}

// Wrap wraps an underlying cause inside an AppError without exposing the cause to clients.
func Wrap(status int, code, message string, err error) *AppError {
	return &AppError{
		Code:       code,
		Message:    message,
		HTTPStatus: status,
		Err:        err,
	}
}

// BadRequest builds a 400 AppError.
func BadRequest(code, message, field string) *AppError {
	return New(http.StatusBadRequest, code, message, field)
}

// NotFound builds a 404 AppError.
func NotFound(code, message string) *AppError {
	return New(http.StatusNotFound, code, message, "")
}

// Conflict builds a 409 AppError.
func Conflict(code, message, field string) *AppError {
	return New(http.StatusConflict, code, message, field)
}

// Gone builds a 410 AppError.
func Gone(code, message string) *AppError {
	return New(http.StatusGone, code, message, "")
}

// Unauthorized builds a 401 AppError.
func Unauthorized(code, message string) *AppError {
	return New(http.StatusUnauthorized, code, message, "")
}

// Forbidden builds a 403 AppError.
func Forbidden(code, message string) *AppError {
	return New(http.StatusForbidden, code, message, "")
}

// TooManyRequests builds a 429 AppError.
func TooManyRequests(message string) *AppError {
	return New(http.StatusTooManyRequests, CodeRateLimitExceeded, message, "")
}

// PayloadTooLarge builds a 413 AppError when an HTTP request body exceeds configured bounds.
func PayloadTooLarge(message string) *AppError {
	return New(http.StatusRequestEntityTooLarge, CodePayloadTooLarge, message, "")
}

// PaymentRequired builds a 402 AppError for monthly plan quota limits.
func PaymentRequired(code, message string) *AppError {
	return New(http.StatusPaymentRequired, code, message, "")
}

// Internal builds a 500 AppError that keeps internal details hidden from callers.
func Internal(err error) *AppError {
	return Wrap(http.StatusInternalServerError, CodeInternalError, "An unexpected error occurred.", err)
}

// As extracts an *AppError or converts an unknown error to a safe 500 AppError.
func As(err error) *AppError {
	if err == nil {
		return nil
	}
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr
	}
	return Internal(err)
}
