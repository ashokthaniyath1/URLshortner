package repository

import (
	"context"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

// LinkRepository abstracts permanent short-link storage (PostgreSQL in staging/production).
type LinkRepository interface {
	Create(ctx context.Context, link *domain.Link) error
	CreateWithQuota(ctx context.Context, link *domain.Link, quota *domain.LinkQuotaCharge, tagNames []string) ([]string, error)
	GetByID(ctx context.Context, id string) (*domain.Link, error)
	GetByShortCode(ctx context.Context, shortCode string) (*domain.Link, error)
	GetByHostAndShortCode(ctx context.Context, domainHost, shortCode string) (*domain.Link, error)
	List(ctx context.Context, filter domain.LinkListFilter) (*domain.LinkListResult, error)
	Update(ctx context.Context, link *domain.Link) error
	Delete(ctx context.Context, id string) (deletedShortCode string, err error)
	Ping(ctx context.Context) error
}

// AnalyticsRepository abstracts batched click event persistence and analytics queries.
type AnalyticsRepository interface {
	RecordClicksBatch(ctx context.Context, events []domain.ClickEvent) error
	GetLinkAnalytics(ctx context.Context, linkID string, days int, now time.Time) (*domain.LinkAnalytics, error)
	GetWorkspaceAnalytics(ctx context.Context, ownerID, workspaceID, linkID, channel string, days int, now time.Time) (*domain.WorkspaceAnalytics, error)
}

// AuthRepository abstracts user accounts, rotating refresh sessions, and scoped API keys.
type AuthRepository interface {
	CreateUser(ctx context.Context, user *domain.User) error
	GetUserByEmail(ctx context.Context, email string) (*domain.User, error)
	GetUserByID(ctx context.Context, id string) (*domain.User, error)

	CreateSession(ctx context.Context, session *domain.Session) error
	GetSessionByTokenHash(ctx context.Context, tokenHash string) (*domain.Session, error)
	RotateSession(ctx context.Context, currentTokenHash string, nextSession *domain.Session, now time.Time) (*domain.User, error)
	RevokeSession(ctx context.Context, sessionID string, revokedAt time.Time) error
	RevokeAllUserSessions(ctx context.Context, userID string, revokedAt time.Time) error

	CreateAPIKey(ctx context.Context, key *domain.APIKey) error
	GetAPIKeyByHash(ctx context.Context, keyHash string) (*domain.APIKey, error)
	ListAPIKeysByUser(ctx context.Context, userID string) ([]domain.APIKey, error)
	RevokeAPIKey(ctx context.Context, userID, keyID string, revokedAt time.Time) error
	TouchAPIKeyLastUsed(ctx context.Context, keyID string, usedAt time.Time) error
}

// TenancyRepository abstracts Organizations, Workspaces (Groups), Quotas, Custom Domains, and Tags.
type TenancyRepository interface {
	CreateOrganizationWithWorkspace(ctx context.Context, org *domain.Organization, ws *domain.Workspace, userID string, ent domain.PlanEntitlements) error
	ListWorkspacesByUser(ctx context.Context, userID string, periodYM string) ([]domain.WorkspaceSummary, error)
	GetWorkspaceForUser(ctx context.Context, userID, workspaceID string) (*domain.WorkspaceSummary, error)
	CreateWorkspace(ctx context.Context, ws *domain.Workspace, userID string) error

	GetEntitlementsAndUsage(ctx context.Context, orgID, periodYM string) (domain.PlanEntitlements, domain.UsageCounter, error)
	ConsumeQuota(ctx context.Context, orgID, periodYM string, linksDelta, customSlugDelta, qrDelta int) error
	IncrementUsage(ctx context.Context, orgID, periodYM string, linksDelta, customSlugDelta, qrDelta int) error

	CreateCustomDomain(ctx context.Context, d *domain.CustomDomain) error
	GetCustomDomainByID(ctx context.Context, id string) (*domain.CustomDomain, error)
	GetCustomDomainByHostname(ctx context.Context, hostname string) (*domain.CustomDomain, error)
	ListCustomDomainsByWorkspace(ctx context.Context, workspaceID string) ([]domain.CustomDomain, error)
	UpdateCustomDomainStatus(ctx context.Context, id, dnsStatus, tlsStatus string, verifiedAt *time.Time) (*domain.CustomDomain, error)
	DeleteCustomDomain(ctx context.Context, workspaceID, domainID string) error

	CreateTag(ctx context.Context, tag *domain.Tag) error
	ListTagsByWorkspace(ctx context.Context, workspaceID string) ([]domain.Tag, error)
	DeleteTag(ctx context.Context, workspaceID, tagID string) error
	SetLinkTags(ctx context.Context, workspaceID, linkID string, tagNames []string) ([]string, error)
	GetLinkTags(ctx context.Context, linkID string) ([]string, error)
}

// QRRepository abstracts dynamic QR code persistence and bulk CSV upload job records.
type QRRepository interface {
	CreateQRCode(ctx context.Context, qr *domain.QRCode) error
	GetQRCodeByID(ctx context.Context, id string) (*domain.QRCode, error)
	ListQRCodesByWorkspace(ctx context.Context, workspaceID string) ([]domain.QRCode, error)
	UpdateQRCode(ctx context.Context, qr *domain.QRCode) error
	DeleteQRCode(ctx context.Context, workspaceID, qrID string) error

	CreateBulkJob(ctx context.Context, job *domain.BulkUploadJob) error
	ListBulkJobsByWorkspace(ctx context.Context, workspaceID string) ([]domain.BulkUploadJob, error)
}

// PagesCampaignsRepository abstracts Link-in-Bio landing pages and UTM campaigns.
type PagesCampaignsRepository interface {
	CreatePage(ctx context.Context, page *domain.LandingPage) error
	GetPageByID(ctx context.Context, id string) (*domain.LandingPage, error)
	GetPublishedPageBySlug(ctx context.Context, slug string) (*domain.LandingPage, error)
	IncrementPageViews(ctx context.Context, pageID string) error
	FlushPageViewsBatch(ctx context.Context, deltas map[string]int64) error
	ListPagesByWorkspace(ctx context.Context, workspaceID string) ([]domain.LandingPage, error)
	UpdatePage(ctx context.Context, page *domain.LandingPage) error
	DeletePage(ctx context.Context, workspaceID, pageID string) error

	CreateCampaign(ctx context.Context, c *domain.Campaign) error
	GetCampaignByID(ctx context.Context, id string) (*domain.Campaign, error)
	ListCampaignsByWorkspace(ctx context.Context, workspaceID string) ([]domain.Campaign, error)
	AttachCampaignLink(ctx context.Context, campaignID, linkID, channelLabel string) error
	DeleteCampaign(ctx context.Context, workspaceID, campaignID string) error
}
