package service

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/auth"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
	"github.com/ashok/make-the-link-little/backend/internal/shortcode"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

const (
	maxSlugGenerationAttempts = 5
	defaultAnonMaxTTL         = 90 * 24 * time.Hour
)

// ResolveResult represents the outcome of resolving a short code on GET /:code.
type ResolveResult struct {
	LinkID         string
	DestinationURL string
	CacheStatus    cache.LookupStatus
}

// LinkService coordinates link validation, persistence, cache invalidation, and hot-path resolution.
type LinkService struct {
	links       repository.LinkRepository
	analytics   repository.AnalyticsRepository
	tenancy     repository.TenancyRepository
	cache       cache.LinkCache
	validator   *validator.Validator
	botVerifier auth.BotVerifier
	anonMaxTTL  time.Duration
	metrics     *observability.Metrics
	now         func() time.Time
}

// NewLinkService constructs a LinkService.
func NewLinkService(
	links repository.LinkRepository,
	analyticsRepo repository.AnalyticsRepository,
	linkCache cache.LinkCache,
	val *validator.Validator,
	metrics *observability.Metrics,
) *LinkService {
	if linkCache == nil {
		linkCache = cache.NoopCache{}
	}
	return &LinkService{
		links:       links,
		analytics:   analyticsRepo,
		cache:       linkCache,
		validator:   val,
		botVerifier: auth.NoopBotVerifier{},
		anonMaxTTL:  defaultAnonMaxTTL,
		metrics:     metrics,
		now:         time.Now,
	}
}

// WithAnonymousPolicy configures the anti-bot verifier and max expiration window for anonymous links.
func (s *LinkService) WithAnonymousPolicy(verifier auth.BotVerifier, maxTTL time.Duration) *LinkService {
	if verifier != nil {
		s.botVerifier = verifier
	}
	if maxTTL > 0 {
		s.anonMaxTTL = maxTTL
	}
	return s
}

// WithTenancy enables workspace scoping, monthly plan quotas, custom domain binding, and link tags.
func (s *LinkService) WithTenancy(repo repository.TenancyRepository) *LinkService {
	s.tenancy = repo
	return s
}

// CreateLink validates inputs, enforces anonymous bot-check & 7-day expiry cap, and persists the link.
func (s *LinkService) CreateLink(ctx context.Context, input domain.CreateLinkInput, clientIP string) (*domain.Link, error) {
	now := s.now().UTC()
	isAnonymous := input.OwnerID == nil || *input.OwnerID == ""

	if isAnonymous {
		if err := s.botVerifier.Verify(ctx, input.BotToken, clientIP); err != nil {
			return nil, err
		}
	}

	destURL, err := s.validator.ValidateDestinationURL(input.DestinationURL, input.UTM)
	if err != nil {
		return nil, err
	}
	customSlug, err := s.validator.ValidateCustomSlug(input.CustomSlug)
	if err != nil {
		return nil, err
	}
	title, err := validator.ValidateTitle(input.Title)
	if err != nil {
		return nil, err
	}
	expiresAt, err := validator.ResolveExpiry(input.ExpiresIn, input.ExpiresAt, now)
	if err != nil {
		return nil, err
	}

	// Anonymous links always expire within anonMaxTTL (default 7 days).
	if isAnonymous {
		maxExp := now.Add(s.anonMaxTTL)
		if expiresAt == nil || expiresAt.After(maxExp) {
			expiresAt = &maxExp
		}
	}

	var (
		workspaceIDPtr *string
		domainIDPtr    *string
		domainHost     string
		quotaOrgID     string
		periodYM       = now.Format("2006-01")
	)

	if !isAnonymous && s.tenancy != nil {
		wsSummary, err := s.resolveWorkspaceForCreate(ctx, *input.OwnerID, input.WorkspaceID)
		if err != nil {
			return nil, err
		}
		if wsSummary != nil {
			if wsSummary.Role == domain.WorkspaceRoleViewer {
				return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot create links in this workspace.")
			}
			wsID := wsSummary.Workspace.ID
			workspaceIDPtr = &wsID
			quotaOrgID = wsSummary.Organization.ID

			// Enforce monthly link & custom back-half quotas.
			ent, usage, err := s.tenancy.GetEntitlementsAndUsage(ctx, quotaOrgID, periodYM)
			if err != nil {
				return nil, err
			}
			if ent.MonthlyLinksLimit > 0 && usage.LinksCreated >= ent.MonthlyLinksLimit {
				return nil, apperror.PaymentRequired(apperror.CodeQuotaExceeded, "Monthly link creation limit reached for your plan.")
			}
			if customSlug != "" && ent.MonthlyCustomBackhalvesLimit > 0 && usage.CustomBackhalvesUsed >= ent.MonthlyCustomBackhalvesLimit {
				return nil, apperror.PaymentRequired(apperror.CodeQuotaExceeded, "Monthly custom back-half limit reached for your plan.")
			}

			// Optional custom domain validation.
			if input.DomainID != "" {
				dom, err := s.tenancy.GetCustomDomainByID(ctx, input.DomainID)
				if err != nil || dom.WorkspaceID != wsID {
					return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found in this workspace.")
				}
				if dom.DNSStatus != domain.DomainStatusVerified {
					return nil, apperror.BadRequest(apperror.CodeDomainNotVerified, "Custom domain DNS must be verified before creating links on it.", "domain_id")
				}
				dID := dom.ID
				domainIDPtr = &dID
				domainHost = dom.Hostname
			}
		}
	}

	finalizeCreate := func(link *domain.Link) (*domain.Link, error) {
		if len(input.Tags) > 0 && s.tenancy != nil && workspaceIDPtr != nil {
			if tags, err := s.tenancy.SetLinkTags(ctx, *workspaceIDPtr, link.ID, input.Tags); err == nil {
				link.Tags = tags
			}
		}
		if quotaOrgID != "" && s.tenancy != nil {
			customDelta := 0
			if customSlug != "" {
				customDelta = 1
			}
			_ = s.tenancy.IncrementUsage(ctx, quotaOrgID, periodYM, 1, customDelta, 0)
		}
		s.cache.Invalidate(ctx, cache.HostSlugKey(link.DomainHost, link.ShortCode))
		return link, nil
	}

	if customSlug != "" {
		link := &domain.Link{
			ID:             uuid.NewString(),
			ShortCode:      customSlug,
			DestinationURL: destURL,
			OwnerID:        input.OwnerID,
			WorkspaceID:    workspaceIDPtr,
			DomainID:       domainIDPtr,
			DomainHost:     domainHost,
			Title:          title,
			UTM:            input.UTM,
			IsActive:       true,
			ExpiresAt:      expiresAt,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := s.links.Create(ctx, link); err != nil {
			return nil, err
		}
		return finalizeCreate(link)
	}

	for attempt := 0; attempt < maxSlugGenerationAttempts; attempt++ {
		code, err := shortcode.Generate(shortcode.DefaultLength)
		if err != nil {
			return nil, apperror.Internal(err)
		}
		if _, vErr := s.validator.ValidateCustomSlug(code); vErr != nil {
			continue
		}
		link := &domain.Link{
			ID:             uuid.NewString(),
			ShortCode:      code,
			DestinationURL: destURL,
			OwnerID:        input.OwnerID,
			WorkspaceID:    workspaceIDPtr,
			DomainID:       domainIDPtr,
			DomainHost:     domainHost,
			Title:          title,
			UTM:            input.UTM,
			IsActive:       true,
			ExpiresAt:      expiresAt,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		err = s.links.Create(ctx, link)
		if err == nil {
			return finalizeCreate(link)
		}
		var appErr *apperror.AppError
		if errors.As(err, &appErr) && appErr.Code == apperror.CodeKeywordAlreadyExists {
			continue
		}
		return nil, err
	}
	return nil, apperror.Internal(errors.New("failed to generate unique short code after max attempts"))
}

func (s *LinkService) resolveWorkspaceForCreate(ctx context.Context, userID, workspaceID string) (*domain.WorkspaceSummary, error) {
	if workspaceID != "" {
		return s.tenancy.GetWorkspaceForUser(ctx, userID, workspaceID)
	}
	list, err := s.tenancy.ListWorkspacesByUser(ctx, userID, s.now().UTC().Format("2006-01"))
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// ResolveSlug executes the ultra-fast look-aside cache path for GET /:code on the default domain.
func (s *LinkService) ResolveSlug(ctx context.Context, shortCode string) (*ResolveResult, error) {
	return s.ResolveHostSlug(ctx, "", shortCode)
}

// ResolveHostSlug executes the ultra-fast Host + slug look-aside cache path for custom and default domains.
func (s *LinkService) ResolveHostSlug(ctx context.Context, host, shortCode string) (*ResolveResult, error) {
	now := s.now().UTC()
	normHost := cache.NormalizeHost(host)
	cacheKey := cache.HostSlugKey(normHost, shortCode)
	cached, status := s.cache.Get(ctx, cacheKey)
	switch status {
	case cache.StatusNegHit:
		return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	case cache.StatusHit:
		if !cached.IsActive || (cached.ExpiresAt != nil && !now.Before(*cached.ExpiresAt)) {
			return nil, apperror.Gone(apperror.CodeLinkInactiveExpired, "This short link is paused or has expired.")
		}
		if s.metrics != nil {
			s.metrics.IncRedirect()
		}
		return &ResolveResult{
			LinkID:         cached.ID,
			DestinationURL: cached.DestinationURL,
			CacheStatus:    cache.StatusHit,
		}, nil
	}

	link, err := s.links.GetByHostAndShortCode(ctx, normHost, shortCode)
	if err != nil {
		var appErr *apperror.AppError
		if errors.As(err, &appErr) && appErr.Code == apperror.CodeLinkNotFound {
			s.cache.SetNotFound(ctx, cacheKey)
		}
		return nil, err
	}

	s.cache.Set(ctx, cacheKey, &cache.CachedLink{
		ID:             link.ID,
		DestinationURL: link.DestinationURL,
		IsActive:       link.IsActive && !link.IsArchived,
		ExpiresAt:      link.ExpiresAt,
	})

	if !link.IsActive || link.IsArchived || link.IsExpired(now) {
		return nil, apperror.Gone(apperror.CodeLinkInactiveExpired, "This short link is paused or has expired.")
	}
	if s.metrics != nil {
		s.metrics.IncRedirect()
	}
	return &ResolveResult{
		LinkID:         link.ID,
		DestinationURL: link.DestinationURL,
		CacheStatus:    status,
	}, nil
}

// GetLink retrieves a single link owned by ownerID (returning 404 on cross-tenant access).
func (s *LinkService) GetLink(ctx context.Context, ownerID, id string) (*domain.Link, error) {
	link, err := s.links.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !ownsLink(ownerID, link) {
		return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	return link, nil
}

// ListLinks returns a paginated, filtered list of links scoped to filter.OwnerID.
func (s *LinkService) ListLinks(ctx context.Context, filter domain.LinkListFilter) (*domain.LinkListResult, error) {
	return s.links.List(ctx, filter)
}

// UpdateLink mutates an owned link in PostgreSQL and synchronously invalidates Redis.
func (s *LinkService) UpdateLink(ctx context.Context, ownerID, id string, input domain.UpdateLinkInput) (*domain.Link, error) {
	link, err := s.links.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !ownsLink(ownerID, link) {
		return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}

	now := s.now().UTC()
	if input.UTM != nil {
		link.UTM = *input.UTM
	}
	if input.DestinationURL != nil || input.UTM != nil {
		rawDest := link.DestinationURL
		if input.DestinationURL != nil {
			rawDest = *input.DestinationURL
		}
		validated, err := s.validator.ValidateDestinationURL(rawDest, link.UTM)
		if err != nil {
			return nil, err
		}
		link.DestinationURL = validated
	}
	if input.Title != nil {
		title, err := validator.ValidateTitle(*input.Title)
		if err != nil {
			return nil, err
		}
		link.Title = title
	}
	if input.IsActive != nil {
		link.IsActive = *input.IsActive
	}
	if input.IsArchived != nil {
		link.IsArchived = *input.IsArchived
		if link.IsArchived {
			t := now
			link.ArchivedAt = &t
		} else {
			link.ArchivedAt = nil
		}
	}
	if input.ClearExpiry {
		link.ExpiresAt = nil
	} else if input.ExpiresIn != nil || input.ExpiresAt != nil {
		expIn := ""
		if input.ExpiresIn != nil {
			expIn = *input.ExpiresIn
		}
		exp, err := validator.ResolveExpiry(expIn, input.ExpiresAt, now)
		if err != nil {
			return nil, err
		}
		link.ExpiresAt = exp
	}

	link.UpdatedAt = now
	if err := s.links.Update(ctx, link); err != nil {
		return nil, err
	}
	if input.Tags != nil && s.tenancy != nil {
		wsID := ""
		if link.WorkspaceID != nil {
			wsID = *link.WorkspaceID
		}
		if tags, err := s.tenancy.SetLinkTags(ctx, wsID, link.ID, *input.Tags); err == nil {
			link.Tags = tags
		}
	}
	s.cache.Invalidate(ctx, cache.HostSlugKey(link.DomainHost, link.ShortCode))
	return link, nil
}

// DeleteLink deletes an owned link from PostgreSQL and synchronously evicts Redis.
func (s *LinkService) DeleteLink(ctx context.Context, ownerID, id string) error {
	link, err := s.links.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if !ownsLink(ownerID, link) {
		return apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	shortCode, err := s.links.Delete(ctx, id)
	if err != nil {
		return err
	}
	s.cache.Invalidate(ctx, cache.HostSlugKey(link.DomainHost, shortCode))
	return nil
}

// GetAnalytics returns aggregated click telemetry for an owned link.
func (s *LinkService) GetAnalytics(ctx context.Context, ownerID, linkID string, days int) (*domain.LinkAnalytics, error) {
	link, err := s.links.GetByID(ctx, linkID)
	if err != nil {
		return nil, err
	}
	if !ownsLink(ownerID, link) {
		return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	return s.analytics.GetLinkAnalytics(ctx, linkID, days, s.now().UTC())
}

// GetWorkspaceAnalytics returns full 7-widget real-time analytics for a workspace (optionally filtered by link/channel).
func (s *LinkService) GetWorkspaceAnalytics(ctx context.Context, ownerID, workspaceID, linkID, channel string, days int) (*domain.WorkspaceAnalytics, error) {
	if s.tenancy != nil && workspaceID != "" {
		if _, err := s.tenancy.GetWorkspaceForUser(ctx, ownerID, workspaceID); err != nil {
			return nil, err
		}
	}
	return s.analytics.GetWorkspaceAnalytics(ctx, ownerID, workspaceID, linkID, channel, days, s.now().UTC())
}

// GetLiveLinkAnalytics returns real-time WorkspaceAnalytics scoped to a single link.
// Owned links require matching ownerID; unowned anonymous links are readable by their UUID.
func (s *LinkService) GetLiveLinkAnalytics(ctx context.Context, ownerID, linkID, channel string, days int) (*domain.WorkspaceAnalytics, error) {
	link, err := s.links.GetByID(ctx, linkID)
	if err != nil {
		return nil, err
	}
	if link.OwnerID != nil {
		if ownerID == "" || *link.OwnerID != ownerID {
			return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
		}
	}
	return s.analytics.GetWorkspaceAnalytics(ctx, "", "", link.ID, channel, days, s.now().UTC())
}

func ownsLink(ownerID string, link *domain.Link) bool {
	if ownerID == "" {
		return true
	}
	return link.OwnerID != nil && *link.OwnerID == ownerID
}
