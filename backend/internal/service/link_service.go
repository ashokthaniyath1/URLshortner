package service

import (
	"context"
	"errors"
	"sync"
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
	verifiedDomainCacheTTL    = 60 * time.Second
	unknownDomainCacheTTL     = 15 * time.Second
	maxUnknownDomainCacheSize = 2048
	maxVerifiedDomainCache    = 10000
)

// ResolveResult represents the outcome of resolving a short code on GET /:code.
type ResolveResult struct {
	LinkID         string
	DestinationURL string
	CacheStatus    cache.LookupStatus
}

// LinkService coordinates link validation, persistence, cache invalidation, and hot-path resolution.
type LinkService struct {
	links             repository.LinkRepository
	analytics         repository.AnalyticsRepository
	tenancy           repository.TenancyRepository
	cache             cache.LinkCache
	validator         *validator.Validator
	botVerifier       auth.BotVerifier
	anonMaxTTL        time.Duration
	metrics           *observability.Metrics
	now               func() time.Time
	defaultHosts      map[string]struct{}
	strictHostRouting bool

	resolveGroup    flightGroup[cache.CachedLink]
	domainGroup     flightGroup[bool]
	domainMu        sync.RWMutex
	verifiedDomains map[string]time.Time
	unknownDomains  map[string]time.Time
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
	defaultHosts := make(map[string]struct{})
	if val != nil {
		for _, h := range val.ShortDomains() {
			if norm := cache.NormalizeHost(h); norm != "" {
				defaultHosts[norm] = struct{}{}
			}
		}
	}
	return &LinkService{
		links:           links,
		analytics:       analyticsRepo,
		cache:           linkCache,
		validator:       val,
		botVerifier:     auth.NoopBotVerifier{},
		anonMaxTTL:      defaultAnonMaxTTL,
		metrics:         metrics,
		now:             time.Now,
		defaultHosts:    defaultHosts,
		verifiedDomains: make(map[string]time.Time),
		unknownDomains:  make(map[string]time.Time),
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
	if repo != nil {
		s.strictHostRouting = true
	}
	return s
}

// WithDefaultHosts configures the exact hostnames that resolve default-domain links (domain_host = "")
// and enables strict isolation between default hosts and custom domains.
func (s *LinkService) WithDefaultHosts(hosts []string) *LinkService {
	next := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		if norm := cache.NormalizeHost(h); norm != "" {
			next[norm] = struct{}{}
		}
	}
	s.defaultHosts = next
	s.strictHostRouting = true
	return s
}

// InvalidateCustomDomain evicts a hostname from the local custom-domain verification cache.
func (s *LinkService) InvalidateCustomDomain(hostname string) {
	norm := cache.NormalizeHost(hostname)
	if norm == "" {
		return
	}
	s.domainMu.Lock()
	delete(s.verifiedDomains, norm)
	delete(s.unknownDomains, norm)
	s.domainMu.Unlock()
}

// Validator returns the configured URL/SSRF/abuse validator.
func (s *LinkService) Validator() *validator.Validator {
	return s.validator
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
		quotaCharge    *domain.LinkQuotaCharge
		customDelta    int
		periodYM       = now.Format("2006-01")
	)
	if customSlug != "" {
		customDelta = 1
	}

	if !isAnonymous && s.tenancy != nil {
		wsSummary, err := s.resolveWorkspaceForCreate(ctx, *input.OwnerID, input.WorkspaceID)
		if err != nil {
			return nil, err
		}
		if wsSummary == nil {
			return nil, apperror.NotFound(apperror.CodeWorkspaceNotFound, "Workspace not found.")
		}
		if wsSummary.Role == domain.WorkspaceRoleViewer {
			return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot create links in this workspace.")
		}
		wsID := wsSummary.Workspace.ID
		workspaceIDPtr = &wsID

		// Optional custom domain validation before entering the atomic link+quota transaction.
		if input.DomainID != "" {
			dom, err := s.tenancy.GetCustomDomainByID(ctx, input.DomainID)
			if err != nil {
				var appErr *apperror.AppError
				if errors.As(err, &appErr) && appErr.Code == apperror.CodeDomainNotFound {
					return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found in this workspace.")
				}
				return nil, err
			}
			if dom.WorkspaceID != wsID {
				return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found in this workspace.")
			}
			if dom.DNSStatus != domain.DomainStatusVerified {
				return nil, apperror.BadRequest(apperror.CodeDomainNotVerified, "Custom domain DNS must be verified before creating links on it.", "domain_id")
			}
			dID := dom.ID
			domainIDPtr = &dID
			domainHost = dom.Hostname
		}

		quotaCharge = &domain.LinkQuotaCharge{
			OrgID:           wsSummary.Organization.ID,
			PeriodYM:        periodYM,
			LinksDelta:      1,
			CustomSlugDelta: customDelta,
		}
	}

	persistLink := func(link *domain.Link) (*domain.Link, error) {
		if quotaCharge != nil || (len(input.Tags) > 0 && workspaceIDPtr != nil) {
			tags, err := s.links.CreateWithQuota(ctx, link, quotaCharge, input.Tags)
			if err != nil {
				return nil, err
			}
			if len(tags) > 0 {
				link.Tags = tags
			}
		} else {
			if err := s.links.Create(ctx, link); err != nil {
				return nil, err
			}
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
		return persistLink(link)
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
		created, err := persistLink(link)
		if err == nil {
			return created, nil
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
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, apperror.NotFound(apperror.CodeWorkspaceNotFound, "Workspace not found.")
	}
	return &list[0], nil
}

// ResolveSlug executes the ultra-fast look-aside cache path for GET /:code on the default domain.
func (s *LinkService) ResolveSlug(ctx context.Context, shortCode string) (*ResolveResult, error) {
	return s.ResolveHostSlug(ctx, "", shortCode)
}

// ResolveHostSlug executes the ultra-fast Host + slug look-aside cache path with
// canonical host normalization, strict custom-domain isolation, and singleflight coalescing.
func (s *LinkService) ResolveHostSlug(ctx context.Context, host, shortCode string) (*ResolveResult, error) {
	now := s.now().UTC()
	canonicalHost, err := s.resolveCanonicalHost(ctx, host)
	if err != nil {
		return nil, err
	}

	cacheKey := cache.HostSlugKey(canonicalHost, shortCode)
	cached, status := s.cache.Get(ctx, cacheKey)
	switch status {
	case cache.StatusNegHit:
		return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	case cache.StatusHit:
		return s.finalizeResolve(cached, cache.StatusHit, now)
	}

	entry, _, err := s.resolveGroup.Do(ctx, cacheKey, func(lookupCtx context.Context) (cache.CachedLink, error) {
		link, err := s.links.GetByHostAndShortCode(lookupCtx, canonicalHost, shortCode)
		if err != nil {
			var appErr *apperror.AppError
			if errors.As(err, &appErr) && appErr.Code == apperror.CodeLinkNotFound {
				s.cache.SetNotFound(lookupCtx, cacheKey)
			}
			return cache.CachedLink{}, err
		}

		cl := cache.CachedLink{
			ID:             link.ID,
			DestinationURL: link.DestinationURL,
			IsActive:       link.IsActive && !link.IsArchived,
			ExpiresAt:      link.ExpiresAt,
		}
		s.cache.Set(lookupCtx, cacheKey, &cl)
		return cl, nil
	})
	if err != nil {
		return nil, err
	}

	return s.finalizeResolve(&entry, status, now)
}

func (s *LinkService) finalizeResolve(entry *cache.CachedLink, status cache.LookupStatus, now time.Time) (*ResolveResult, error) {
	if !entry.IsActive || (entry.ExpiresAt != nil && !now.Before(*entry.ExpiresAt)) {
		return nil, apperror.Gone(apperror.CodeLinkInactiveExpired, "This short link is paused or has expired.")
	}
	if s.metrics != nil {
		s.metrics.IncRedirect()
	}
	return &ResolveResult{
		LinkID:         entry.ID,
		DestinationURL: entry.DestinationURL,
		CacheStatus:    status,
	}, nil
}

func (s *LinkService) resolveCanonicalHost(ctx context.Context, rawHost string) (string, error) {
	normHost := cache.NormalizeHost(rawHost)
	if normHost == "" || !s.strictHostRouting {
		return "", nil
	}
	if _, ok := s.defaultHosts[normHost]; ok {
		return "", nil
	}
	if s.tenancy == nil {
		return normHost, nil
	}
	verified, err := s.isVerifiedCustomDomain(ctx, normHost)
	if err != nil {
		return "", err
	}
	if !verified {
		return "", apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	return normHost, nil
}

func (s *LinkService) isVerifiedCustomDomain(ctx context.Context, normHost string) (bool, error) {
	now := s.now().UTC()
	s.domainMu.RLock()
	if exp, ok := s.verifiedDomains[normHost]; ok && now.Before(exp) {
		s.domainMu.RUnlock()
		return true, nil
	}
	if exp, ok := s.unknownDomains[normHost]; ok && now.Before(exp) {
		s.domainMu.RUnlock()
		return false, nil
	}
	s.domainMu.RUnlock()

	verified, _, err := s.domainGroup.Do(ctx, normHost, func(lookupCtx context.Context) (bool, error) {
		dom, err := s.tenancy.GetCustomDomainByHostname(lookupCtx, normHost)
		if err != nil {
			var appErr *apperror.AppError
			if errors.As(err, &appErr) && appErr.Code == apperror.CodeDomainNotFound {
				s.cacheDomainStatus(normHost, false)
				return false, nil
			}
			return false, err
		}
		ok := dom.DNSStatus == domain.DomainStatusVerified
		s.cacheDomainStatus(normHost, ok)
		return ok, nil
	})
	return verified, err
}

func (s *LinkService) cacheDomainStatus(normHost string, verified bool) {
	now := s.now().UTC()
	s.domainMu.Lock()
	defer s.domainMu.Unlock()

	if verified {
		delete(s.unknownDomains, normHost)
		if len(s.verifiedDomains) >= maxVerifiedDomainCache {
			for k, exp := range s.verifiedDomains {
				if !now.Before(exp) {
					delete(s.verifiedDomains, k)
				}
			}
		}
		s.verifiedDomains[normHost] = now.Add(verifiedDomainCacheTTL)
		return
	}

	delete(s.verifiedDomains, normHost)
	if len(s.unknownDomains) >= maxUnknownDomainCacheSize {
		for k, exp := range s.unknownDomains {
			if !now.Before(exp) {
				delete(s.unknownDomains, k)
			}
		}
		if len(s.unknownDomains) >= maxUnknownDomainCacheSize {
			return
		}
	}
	s.unknownDomains[normHost] = now.Add(unknownDomainCacheTTL)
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
// When filter.WorkspaceID is specified, workspace membership is strictly verified.
func (s *LinkService) ListLinks(ctx context.Context, filter domain.LinkListFilter) (*domain.LinkListResult, error) {
	if s.tenancy != nil && filter.WorkspaceID != nil && *filter.WorkspaceID != "" {
		ownerID := ""
		if filter.OwnerID != nil {
			ownerID = *filter.OwnerID
		}
		if ownerID == "" {
			return nil, apperror.NotFound(apperror.CodeWorkspaceNotFound, "Workspace not found.")
		}
		if _, err := s.tenancy.GetWorkspaceForUser(ctx, ownerID, *filter.WorkspaceID); err != nil {
			return nil, err
		}
	}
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
		tags, err := s.tenancy.SetLinkTags(ctx, wsID, link.ID, *input.Tags)
		if err != nil {
			return nil, err
		}
		link.Tags = tags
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
		return link.OwnerID == nil
	}
	return link.OwnerID != nil && *link.OwnerID == ownerID
}
