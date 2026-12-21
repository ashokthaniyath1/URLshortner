package service

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
)

var pageSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-_]{1,62}$`)

// PagesCampaignsService manages Link-in-Bio landing pages and UTM campaigns.
type PagesCampaignsService struct {
	repo        repository.PagesCampaignsRepository
	tenancyRepo repository.TenancyRepository
	linkSvc     *LinkService
	now         func() time.Time
}

// NewPagesCampaignsService constructs a PagesCampaignsService.
func NewPagesCampaignsService(
	repo repository.PagesCampaignsRepository,
	tenancyRepo repository.TenancyRepository,
	linkSvc *LinkService,
) *PagesCampaignsService {
	return &PagesCampaignsService{
		repo:        repo,
		tenancyRepo: tenancyRepo,
		linkSvc:     linkSvc,
		now:         time.Now,
	}
}

func normalizeTheme(theme string) string {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case domain.PageThemeDark:
		return domain.PageThemeDark
	case domain.PageThemePaper:
		return domain.PageThemePaper
	default:
		return domain.PageThemeMonochrome
	}
}

func sanitizeBlocks(pageID string, raw []domain.PageBlock) []domain.PageBlock {
	if len(raw) > 50 {
		raw = raw[:50]
	}
	out := make([]domain.PageBlock, 0, len(raw))
	for i, b := range raw {
		bt := strings.ToLower(strings.TrimSpace(b.BlockType))
		switch bt {
		case domain.BlockTypeLink, domain.BlockTypeHeading, domain.BlockTypeText, domain.BlockTypeDivider:
		default:
			bt = domain.BlockTypeLink
		}
		blockURL := strings.TrimSpace(b.URL)
		if bt == domain.BlockTypeLink && blockURL != "" {
			if parsed, err := url.Parse(blockURL); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
				blockURL = ""
			}
		}
		id := strings.TrimSpace(b.ID)
		if id == "" {
			id = uuid.NewString()
		}
		out = append(out, domain.PageBlock{
			ID:        id,
			PageID:    pageID,
			Position:  i,
			BlockType: bt,
			Label:     strings.TrimSpace(b.Label),
			URL:       blockURL,
			Body:      strings.TrimSpace(b.Body),
			IsVisible: b.IsVisible,
		})
	}
	return out
}

// CreatePage enforces the Free-tier 2-page quota, validates slug/blocks, and persists the landing page.
func (s *PagesCampaignsService) CreatePage(ctx context.Context, userID, workspaceID string, input domain.CreatePageInput) (*domain.LandingPage, error) {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot create pages in this workspace.")
	}

	existing, err := s.repo.ListPagesByWorkspace(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	if wsSummary.Organization.PlanTier == domain.PlanFree && len(existing) >= domain.FreePlanMaxLandingPages {
		return nil, apperror.PaymentRequired(apperror.CodeQuotaExceeded, "Free plan allows up to 2 landing pages. Upgrade to create more.")
	}

	slug := strings.ToLower(strings.TrimSpace(input.Slug))
	if !pageSlugPattern.MatchString(slug) {
		return nil, apperror.BadRequest(apperror.CodeInvalidPageSlug, "Page slug must be 2-63 lowercase alphanumeric characters, hyphens, or underscores.", "slug")
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return nil, apperror.BadRequest(apperror.CodeInvalidPageSlug, "Page title is required.", "title")
	}

	now := s.now().UTC()
	pageID := uuid.NewString()
	page := &domain.LandingPage{
		ID:          pageID,
		WorkspaceID: workspaceID,
		Slug:        slug,
		Title:       title,
		Bio:         strings.TrimSpace(input.Bio),
		Theme:       normalizeTheme(input.Theme),
		IsPublished: input.IsPublished,
		Blocks:      sanitizeBlocks(pageID, input.Blocks),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.CreatePage(ctx, page); err != nil {
		return nil, err
	}
	return page, nil
}

// ListPages returns all landing pages for a workspace.
func (s *PagesCampaignsService) ListPages(ctx context.Context, userID, workspaceID string) ([]domain.LandingPage, error) {
	if _, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	return s.repo.ListPagesByWorkspace(ctx, workspaceID)
}

// UpdatePage modifies page metadata, publication status, and ordered blocks.
func (s *PagesCampaignsService) UpdatePage(ctx context.Context, userID, workspaceID, pageID string, input domain.UpdatePageInput) (*domain.LandingPage, error) {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot update pages in this workspace.")
	}

	page, err := s.repo.GetPageByID(ctx, pageID)
	if err != nil || page.WorkspaceID != workspaceID {
		return nil, apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	if input.Title != nil {
		t := strings.TrimSpace(*input.Title)
		if t == "" {
			return nil, apperror.BadRequest(apperror.CodeInvalidPageSlug, "Page title cannot be empty.", "title")
		}
		page.Title = t
	}
	if input.Bio != nil {
		page.Bio = strings.TrimSpace(*input.Bio)
	}
	if input.Theme != nil {
		page.Theme = normalizeTheme(*input.Theme)
	}
	if input.IsPublished != nil {
		page.IsPublished = *input.IsPublished
	}
	if input.Blocks != nil {
		page.Blocks = sanitizeBlocks(page.ID, *input.Blocks)
	}
	page.UpdatedAt = s.now().UTC()
	if err := s.repo.UpdatePage(ctx, page); err != nil {
		return nil, err
	}
	return page, nil
}

// DeletePage deletes a landing page from a workspace.
func (s *PagesCampaignsService) DeletePage(ctx context.Context, userID, workspaceID, pageID string) error {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot delete pages in this workspace.")
	}
	return s.repo.DeletePage(ctx, workspaceID, pageID)
}

// ViewPublicPage fetches a published page by slug and increments its view counter.
func (s *PagesCampaignsService) ViewPublicPage(ctx context.Context, slug string) (*domain.LandingPage, error) {
	page, err := s.repo.GetPublishedPageBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	_ = s.repo.IncrementPageViews(ctx, page.ID)
	page.ViewCount++
	return page, nil
}

// CreateCampaign creates a new UTM campaign in a workspace.
func (s *PagesCampaignsService) CreateCampaign(ctx context.Context, userID, workspaceID string, input domain.CreateCampaignInput) (*domain.Campaign, error) {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot create campaigns in this workspace.")
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 120 {
		return nil, apperror.BadRequest(apperror.CodeInvalidCampaign, "Campaign name must be 1-120 characters.", "name")
	}
	utmCampaign := strings.TrimSpace(input.DefaultUTMCampaign)
	if utmCampaign == "" {
		utmCampaign = strings.ToLower(strings.ReplaceAll(name, " ", "_"))
	}
	now := s.now().UTC()
	c := &domain.Campaign{
		ID:                 uuid.NewString(),
		WorkspaceID:        workspaceID,
		Name:               name,
		Description:        strings.TrimSpace(input.Description),
		DefaultUTMSource:   strings.TrimSpace(input.DefaultUTMSource),
		DefaultUTMMedium:   strings.TrimSpace(input.DefaultUTMMedium),
		DefaultUTMCampaign: utmCampaign,
		Links:              []domain.CampaignLink{},
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := s.repo.CreateCampaign(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

// ListCampaigns returns all campaigns and their hydrated channel links/clicks for a workspace.
func (s *PagesCampaignsService) ListCampaigns(ctx context.Context, userID, workspaceID string) ([]domain.Campaign, error) {
	if _, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	return s.repo.ListCampaignsByWorkspace(ctx, workspaceID)
}

// AddCampaignLink creates a UTM-tracked short link under the campaign and attaches it with a channel label.
func (s *PagesCampaignsService) AddCampaignLink(ctx context.Context, userID, workspaceID, campaignID string, input domain.AddCampaignLinkInput, clientIP string) (*domain.Campaign, error) {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot add campaign links in this workspace.")
	}

	camp, err := s.repo.GetCampaignByID(ctx, campaignID)
	if err != nil || camp.WorkspaceID != workspaceID {
		return nil, apperror.NotFound(apperror.CodeCampaignNotFound, "Campaign not found.")
	}

	channel := strings.TrimSpace(input.ChannelLabel)
	if channel == "" {
		channel = "General"
	}
	utmSource := strings.TrimSpace(input.UTMSource)
	if utmSource == "" {
		utmSource = camp.DefaultUTMSource
	}
	if utmSource == "" {
		utmSource = strings.ToLower(strings.ReplaceAll(channel, " ", "_"))
	}
	utmMedium := strings.TrimSpace(input.UTMMedium)
	if utmMedium == "" {
		utmMedium = camp.DefaultUTMMedium
	}

	uid := userID
	link, err := s.linkSvc.CreateLink(ctx, domain.CreateLinkInput{
		DestinationURL: input.DestinationURL,
		CustomSlug:     input.CustomSlug,
		WorkspaceID:    workspaceID,
		Title:          camp.Name + " — " + channel,
		UTM: domain.UTMParams{
			UTMSource:   utmSource,
			UTMMedium:   utmMedium,
			UTMCampaign: camp.DefaultUTMCampaign,
		},
		OwnerID: &uid,
	}, clientIP)
	if err != nil {
		return nil, err
	}
	if err := s.repo.AttachCampaignLink(ctx, campaignID, link.ID, channel); err != nil {
		return nil, err
	}
	return s.repo.GetCampaignByID(ctx, campaignID)
}

// DeleteCampaign removes a campaign without deleting its underlying short links.
func (s *PagesCampaignsService) DeleteCampaign(ctx context.Context, userID, workspaceID, campaignID string) error {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot delete campaigns in this workspace.")
	}
	return s.repo.DeleteCampaign(ctx, workspaceID, campaignID)
}
