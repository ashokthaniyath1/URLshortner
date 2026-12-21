package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
	"github.com/ashok/make-the-link-little/backend/internal/shortcode"
)

var (
	hostnamePattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	tagColorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
)

// DNSResolver abstracts DNS lookups for custom domain verification (mockable in tests).
type DNSResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupCNAME(ctx context.Context, host string) (string, error)
}

type stdDNSResolver struct{}

func (stdDNSResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	return net.DefaultResolver.LookupTXT(ctx, name)
}

func (stdDNSResolver) LookupCNAME(ctx context.Context, host string) (string, error) {
	return net.DefaultResolver.LookupCNAME(ctx, host)
}

// TenancyService manages Organizations, Workspaces (Groups), Plan Quotas, Custom Domains, and Tags.
type TenancyService struct {
	repo       repository.TenancyRepository
	dns        DNSResolver
	edgeTarget string
	now        func() time.Time
}

// NewTenancyService constructs a TenancyService.
func NewTenancyService(repo repository.TenancyRepository, edgeTarget string) *TenancyService {
	if strings.TrimSpace(edgeTarget) == "" {
		edgeTarget = "edge.little.link"
	}
	return &TenancyService{
		repo:       repo,
		dns:        stdDNSResolver{},
		edgeTarget: strings.ToLower(strings.TrimSpace(edgeTarget)),
		now:        time.Now,
	}
}

// WithDNSResolver overrides the DNS resolver (for deterministic unit tests).
func (s *TenancyService) WithDNSResolver(r DNSResolver) *TenancyService {
	if r != nil {
		s.dns = r
	}
	return s
}

// EnsurePersonalWorkspace guarantees that an authenticated user has at least one Organization and Workspace.
func (s *TenancyService) EnsurePersonalWorkspace(ctx context.Context, userID, email string) (*domain.WorkspaceSummary, error) {
	periodYM := s.now().UTC().Format("2006-01")
	existing, err := s.repo.ListWorkspacesByUser(ctx, userID, periodYM)
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		return &existing[0], nil
	}

	now := s.now().UTC()
	orgSlug, err := shortcode.Generate(8)
	if err != nil {
		return nil, apperror.Internal(err)
	}
	wsSlug, err := shortcode.Generate(10)
	if err != nil {
		return nil, apperror.Internal(err)
	}

	orgName := "Personal"
	if idx := strings.Index(email, "@"); idx > 0 {
		orgName = email[:idx] + "'s Org"
	}

	org := &domain.Organization{
		ID:        uuid.NewString(),
		Slug:      "org_" + strings.ToLower(orgSlug),
		Name:      orgName,
		PlanTier:  domain.PlanFree,
		CreatedAt: now,
		UpdatedAt: now,
	}
	ws := &domain.Workspace{
		ID:        uuid.NewString(),
		OrgID:     org.ID,
		Slug:      "ws_" + wsSlug,
		Name:      "Default Workspace",
		CreatedAt: now,
		UpdatedAt: now,
	}
	ent := domain.DefaultFreeEntitlements()
	if err := s.repo.CreateOrganizationWithWorkspace(ctx, org, ws, userID, ent); err != nil {
		return nil, err
	}

	return &domain.WorkspaceSummary{
		Workspace:    *ws,
		Organization: *org,
		Role:         domain.WorkspaceRoleAdmin,
		Entitlements: ent,
		Usage: domain.UsageCounter{
			OrgID:    org.ID,
			PeriodYM: periodYM,
		},
	}, nil
}

// ListWorkspaces lists all workspaces accessible to userID (auto-provisioning a default workspace if needed).
func (s *TenancyService) ListWorkspaces(ctx context.Context, userID, email string) ([]domain.WorkspaceSummary, error) {
	periodYM := s.now().UTC().Format("2006-01")
	list, err := s.repo.ListWorkspacesByUser(ctx, userID, periodYM)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		ws, err := s.EnsurePersonalWorkspace(ctx, userID, email)
		if err != nil {
			return nil, err
		}
		return []domain.WorkspaceSummary{*ws}, nil
	}
	return list, nil
}

// CreateWorkspace creates a new workspace (group) inside an organization where userID is owner/admin.
func (s *TenancyService) CreateWorkspace(ctx context.Context, userID string, input domain.CreateWorkspaceInput) (*domain.Workspace, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 80 {
		return nil, apperror.BadRequest(apperror.CodeInvalidJSON, "Workspace name must be between 1 and 80 characters.", "name")
	}
	if strings.TrimSpace(input.OrgID) == "" {
		return nil, apperror.BadRequest(apperror.CodeInvalidJSON, "org_id is required.", "org_id")
	}

	wsSlug, err := shortcode.Generate(10)
	if err != nil {
		return nil, apperror.Internal(err)
	}
	now := s.now().UTC()
	ws := &domain.Workspace{
		ID:        uuid.NewString(),
		OrgID:     strings.TrimSpace(input.OrgID),
		Slug:      "ws_" + wsSlug,
		Name:      name,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.repo.CreateWorkspace(ctx, ws, userID); err != nil {
		return nil, err
	}
	return ws, nil
}

// AddCustomDomain registers a BYO branded domain in a workspace and returns required TXT & CNAME DNS records.
func (s *TenancyService) AddCustomDomain(ctx context.Context, userID, workspaceID string, input domain.CreateCustomDomainInput) (*domain.CustomDomain, error) {
	ws, err := s.repo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if ws.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot manage custom domains.")
	}

	host := strings.ToLower(strings.TrimSpace(input.Hostname))
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimSuffix(host, "/")
	if !hostnamePattern.MatchString(host) || len(host) > 253 || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return nil, apperror.BadRequest(apperror.CodeInvalidDomain, "Please provide a valid public domain or subdomain (e.g. go.brand.com).", "hostname")
	}

	existingDomains, err := s.repo.ListCustomDomainsByWorkspace(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	if ws.Entitlements.MaxCustomDomains >= 0 && len(existingDomains) >= ws.Entitlements.MaxCustomDomains {
		return nil, apperror.PaymentRequired(apperror.CodeQuotaExceeded, "Custom domain limit reached for your current plan.")
	}

	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, apperror.Internal(err)
	}
	verifyToken := "little-verify=" + hex.EncodeToString(tokenBytes)

	d := &domain.CustomDomain{
		ID:                  uuid.NewString(),
		OrgID:               ws.Organization.ID,
		WorkspaceID:         workspaceID,
		Hostname:            host,
		VerificationToken:   verifyToken,
		DNSStatus:           domain.DomainStatusPending,
		TLSStatus:           domain.TLSStatusPending,
		RootRedirectURL:     strings.TrimSpace(input.RootRedirectURL),
		NotFoundRedirectURL: strings.TrimSpace(input.NotFoundRedirectURL),
		CreatedAt:           s.now().UTC(),
	}
	if err := s.repo.CreateCustomDomain(ctx, d); err != nil {
		return nil, err
	}
	d.RequiredRecords = s.requiredDNSRecords(d)
	return d, nil
}

// ListCustomDomains lists all custom domains configured in workspaceID.
func (s *TenancyService) ListCustomDomains(ctx context.Context, userID, workspaceID string) ([]domain.CustomDomain, error) {
	if _, err := s.repo.GetWorkspaceForUser(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	items, err := s.repo.ListCustomDomainsByWorkspace(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].RequiredRecords = s.requiredDNSRecords(&items[i])
	}
	return items, nil
}

// VerifyCustomDomain performs live DNS TXT (+ optional CNAME) verification for a custom domain.
func (s *TenancyService) VerifyCustomDomain(ctx context.Context, userID, workspaceID, domainID string) (*domain.CustomDomain, error) {
	ws, err := s.repo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if ws.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot verify custom domains.")
	}

	d, err := s.repo.GetCustomDomainByID(ctx, domainID)
	if err != nil || d.WorkspaceID != workspaceID {
		return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
	}

	dnsCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	txtHost := "_little-verify." + d.Hostname
	txtRecords, err := s.dns.LookupTXT(dnsCtx, txtHost)
	verified := false
	if err == nil {
		for _, rec := range txtRecords {
			if strings.TrimSpace(rec) == d.VerificationToken {
				verified = true
				break
			}
		}
	}

	if !verified {
		updated, uErr := s.repo.UpdateCustomDomainStatus(ctx, d.ID, domain.DomainStatusFailed, domain.TLSStatusPending, nil)
		if uErr != nil {
			return nil, uErr
		}
		updated.RequiredRecords = s.requiredDNSRecords(updated)
		return updated, nil
	}

	// Check if CNAME points to edge target to decide TLS status (Cloudflare for SaaS activates once CNAME resolves).
	tlsStatus := domain.TLSStatusIssuing
	if cname, cErr := s.dns.LookupCNAME(dnsCtx, d.Hostname); cErr == nil {
		if strings.EqualFold(strings.TrimSuffix(cname, "."), s.edgeTarget) {
			tlsStatus = domain.TLSStatusActive
		}
	}

	now := s.now().UTC()
	updated, err := s.repo.UpdateCustomDomainStatus(ctx, d.ID, domain.DomainStatusVerified, tlsStatus, &now)
	if err != nil {
		return nil, err
	}
	updated.RequiredRecords = s.requiredDNSRecords(updated)
	return updated, nil
}

// DeleteCustomDomain removes a custom domain from workspaceID.
func (s *TenancyService) DeleteCustomDomain(ctx context.Context, userID, workspaceID, domainID string) error {
	ws, err := s.repo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return err
	}
	if ws.Role == domain.WorkspaceRoleViewer {
		return apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot delete custom domains.")
	}
	return s.repo.DeleteCustomDomain(ctx, workspaceID, domainID)
}

// CreateTag creates a new tag inside workspaceID.
func (s *TenancyService) CreateTag(ctx context.Context, userID, workspaceID string, input domain.CreateTagInput) (*domain.Tag, error) {
	ws, err := s.repo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if ws.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot create tags.")
	}

	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 64 {
		return nil, apperror.BadRequest(apperror.CodeInvalidTag, "Tag name must be between 1 and 64 characters.", "name")
	}
	color := strings.TrimSpace(input.Color)
	if color == "" {
		color = "#111111"
	} else if !tagColorPattern.MatchString(color) {
		return nil, apperror.BadRequest(apperror.CodeInvalidTag, "Tag color must be a 6-digit hex code (e.g. #111111).", "color")
	}

	tag := &domain.Tag{
		ID:          uuid.NewString(),
		WorkspaceID: workspaceID,
		Name:        name,
		Color:       color,
		CreatedAt:   s.now().UTC(),
	}
	if err := s.repo.CreateTag(ctx, tag); err != nil {
		return nil, err
	}
	return tag, nil
}

// ListTags returns all tags defined in workspaceID.
func (s *TenancyService) ListTags(ctx context.Context, userID, workspaceID string) ([]domain.Tag, error) {
	if _, err := s.repo.GetWorkspaceForUser(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	return s.repo.ListTagsByWorkspace(ctx, workspaceID)
}

// DeleteTag removes a tag from workspaceID.
func (s *TenancyService) DeleteTag(ctx context.Context, userID, workspaceID, tagID string) error {
	ws, err := s.repo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return err
	}
	if ws.Role == domain.WorkspaceRoleViewer {
		return apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot delete tags.")
	}
	return s.repo.DeleteTag(ctx, workspaceID, tagID)
}

func (s *TenancyService) requiredDNSRecords(d *domain.CustomDomain) []domain.DNSRecord {
	return []domain.DNSRecord{
		{
			Type:  "TXT",
			Name:  "_little-verify." + d.Hostname,
			Value: d.VerificationToken,
		},
		{
			Type:  "CNAME",
			Name:  d.Hostname,
			Value: s.edgeTarget,
		},
	}
}
