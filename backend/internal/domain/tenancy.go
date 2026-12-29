package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
)

// Plan tiers aligned with Bitly parity blueprint.
const (
	PlanFree       = "free"
	PlanCore       = "core"
	PlanGrowth     = "growth"
	PlanPremium    = "premium"
	PlanEnterprise = "enterprise"
)

// Organization and workspace roles.
const (
	OrgRoleOwner  = "owner"
	OrgRoleAdmin  = "admin"
	OrgRoleMember = "member"
	OrgRoleViewer = "viewer"

	WorkspaceRoleAdmin  = "admin"
	WorkspaceRoleEditor = "editor"
	WorkspaceRoleViewer = "viewer"
)

// Domain DNS / TLS verification states.
const (
	DomainStatusPending  = "pending"
	DomainStatusVerified = "verified"
	DomainStatusFailed   = "failed"

	TLSStatusPending = "pending"
	TLSStatusIssuing = "issuing"
	TLSStatusActive  = "active"
	TLSStatusError   = "error"
)

// Organization represents a billing and security boundary owning one or more workspaces.
type Organization struct {
	ID        string    `json:"id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	PlanTier  string    `json:"plan_tier"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Workspace (Bitly Group equivalent) scopes links, tags, custom domains, QR codes, and pages.
type Workspace struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"org_id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Subscription lifecycle states.
const (
	SubscriptionStatusActive   = "active"
	SubscriptionStatusTrialing = "trialing"
	SubscriptionStatusMissing  = "missing"
)

// PlanEntitlements defines numeric monthly limits for an organization.
type PlanEntitlements struct {
	PlanTier                     string `json:"plan_tier"`
	Status                       string `json:"status"`
	MonthlyLinksLimit            int    `json:"monthly_links_limit"`
	MonthlyCustomBackhalvesLimit int    `json:"monthly_custom_backhalves_limit"`
	MonthlyQRCodesLimit          int    `json:"monthly_qr_codes_limit"`
	MaxCustomDomains             int    `json:"max_custom_domains"`
	AnalyticsRetentionDays       int    `json:"analytics_retention_days"`
}

// LinkQuotaCharge describes the monthly usage charge applied atomically with link creation.
type LinkQuotaCharge struct {
	OrgID           string
	PeriodYM        string
	LinksDelta      int
	CustomSlugDelta int
}

// IsActiveStatus reports whether the subscription status permits quota-gated resource creation.
func (e PlanEntitlements) IsActiveStatus() bool {
	switch strings.ToLower(strings.TrimSpace(e.Status)) {
	case SubscriptionStatusActive, SubscriptionStatusTrialing:
		return true
	default:
		return false
	}
}

// CheckQuota validates subscription status, entitlement integrity, and numeric monthly limits
// in fail-closed fashion. Zero limits deny consumption (never treated as unlimited); negative
// limits fail closed as corrupted entitlement data.
func (e PlanEntitlements) CheckQuota(u UsageCounter, linksDelta, customSlugDelta, qrDelta int) error {
	if linksDelta < 0 || customSlugDelta < 0 || qrDelta < 0 {
		return apperror.Internal(fmt.Errorf("invalid negative quota delta: links=%d custom=%d qr=%d", linksDelta, customSlugDelta, qrDelta))
	}
	if strings.EqualFold(strings.TrimSpace(e.Status), SubscriptionStatusMissing) {
		return apperror.PaymentRequired(apperror.CodeSubscriptionNotFound, "Organization subscription record was not found.")
	}
	if !e.IsActiveStatus() {
		return apperror.PaymentRequired(apperror.CodeSubscriptionInactive, "Organization subscription is not active.")
	}
	if e.MonthlyLinksLimit < 0 || e.MonthlyCustomBackhalvesLimit < 0 || e.MonthlyQRCodesLimit < 0 {
		return apperror.Internal(fmt.Errorf(
			"corrupted negative entitlement limits: links=%d custom=%d qr=%d",
			e.MonthlyLinksLimit, e.MonthlyCustomBackhalvesLimit, e.MonthlyQRCodesLimit,
		))
	}
	if linksDelta > 0 && u.LinksCreated+linksDelta > e.MonthlyLinksLimit {
		return apperror.PaymentRequired(apperror.CodeQuotaExceeded, "Monthly link creation limit reached for your plan.")
	}
	if customSlugDelta > 0 && u.CustomBackhalvesUsed+customSlugDelta > e.MonthlyCustomBackhalvesLimit {
		return apperror.PaymentRequired(apperror.CodeQuotaExceeded, "Monthly custom back-half limit reached for your plan.")
	}
	if qrDelta > 0 && u.QRCodesCreated+qrDelta > e.MonthlyQRCodesLimit {
		return apperror.PaymentRequired(apperror.CodeQuotaExceeded, "Monthly QR code limit reached for your plan.")
	}
	return nil
}

// UsageCounter tracks monthly resource consumption for an organization.
type UsageCounter struct {
	OrgID                string `json:"org_id"`
	PeriodYM             string `json:"period_ym"`
	LinksCreated         int    `json:"links_created"`
	CustomBackhalvesUsed int    `json:"custom_backhalves_used"`
	QRCodesCreated       int    `json:"qr_codes_created"`
}

// WorkspaceSummary is returned by GET /api/v1/workspaces.
type WorkspaceSummary struct {
	Workspace    Workspace        `json:"workspace"`
	Organization Organization     `json:"organization"`
	Role         string           `json:"role"`
	Entitlements PlanEntitlements `json:"entitlements"`
	Usage        UsageCounter     `json:"usage"`
}

// CreateWorkspaceInput is the request payload for POST /api/v1/workspaces.
type CreateWorkspaceInput struct {
	OrgID string `json:"org_id"`
	Name  string `json:"name"`
}

// DNSRecord describes a DNS record required to verify and route a custom domain.
type DNSRecord struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// CustomDomain represents a customer-owned branded short domain (e.g. go.brand.com).
type CustomDomain struct {
	ID                  string      `json:"id"`
	OrgID               string      `json:"org_id"`
	WorkspaceID         string      `json:"workspace_id"`
	Hostname            string      `json:"hostname"`
	VerificationToken   string      `json:"verification_token"`
	DNSStatus           string      `json:"dns_status"`
	TLSStatus           string      `json:"tls_status"`
	RootRedirectURL     string      `json:"root_redirect_url"`
	NotFoundRedirectURL string      `json:"not_found_redirect_url"`
	RequiredRecords     []DNSRecord `json:"required_records,omitempty"`
	VerifiedAt          *time.Time  `json:"verified_at,omitempty"`
	CreatedAt           time.Time   `json:"created_at"`
}

// CreateCustomDomainInput is the request payload for POST /api/v1/workspaces/:wsId/domains.
type CreateCustomDomainInput struct {
	Hostname            string `json:"hostname"`
	RootRedirectURL     string `json:"root_redirect_url"`
	NotFoundRedirectURL string `json:"not_found_redirect_url"`
}

// Tag categorizes links inside a workspace.
type Tag struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	Name        string    `json:"name"`
	Color       string    `json:"color"`
	CreatedAt   time.Time `json:"created_at"`
}

// CreateTagInput is the request payload for POST /api/v1/workspaces/:wsId/tags.
type CreateTagInput struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// DefaultFreeEntitlements returns the baseline Free-tier limits (matching observed Bitly quotas).
func DefaultFreeEntitlements() PlanEntitlements {
	return PlanEntitlements{
		PlanTier:                     PlanFree,
		Status:                       "active",
		MonthlyLinksLimit:            50,
		MonthlyCustomBackhalvesLimit: 3,
		MonthlyQRCodesLimit:          2,
		MaxCustomDomains:             1,
		AnalyticsRetentionDays:       30,
	}
}

// DefaultInternalEntitlements returns high operational limits for opt-in internal-tool workspaces.
func DefaultInternalEntitlements() PlanEntitlements {
	return PlanEntitlements{
		PlanTier:                     PlanEnterprise,
		Status:                       "active",
		MonthlyLinksLimit:            1000000,
		MonthlyCustomBackhalvesLimit: 100000,
		MonthlyQRCodesLimit:          100000,
		MaxCustomDomains:             100,
		AnalyticsRetentionDays:       365,
	}
}
