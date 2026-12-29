package memory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

// Repository is a thread-safe in-memory implementation of LinkRepository and AnalyticsRepository
// used for fast unit/HTTP testing and zero-dependency local development previews.
type Repository struct {
	mu           sync.RWMutex
	baseShortURL string
	byID         map[string]*domain.Link
	bySlug       map[string]string // short_code -> id
	events       map[string][]domain.ClickEvent

	usersByID      map[string]*domain.User
	usersByEmail   map[string]string
	sessionsByHash map[string]*domain.Session
	sessionsByID   map[string]*domain.Session
	apiKeysByHash  map[string]*domain.APIKey
	apiKeysByID    map[string]*domain.APIKey
	tenancy        *tenancyStore
	qr             *qrStore
	pc             *pagesCampaignsStore
}

// New constructs a fresh in-memory Repository.
func New(baseShortURL string) *Repository {
	return &Repository{
		baseShortURL:   strings.TrimRight(baseShortURL, "/"),
		byID:           make(map[string]*domain.Link),
		bySlug:         make(map[string]string),
		events:         make(map[string][]domain.ClickEvent),
		usersByID:      make(map[string]*domain.User),
		usersByEmail:   make(map[string]string),
		sessionsByHash: make(map[string]*domain.Session),
		sessionsByID:   make(map[string]*domain.Session),
		apiKeysByHash:  make(map[string]*domain.APIKey),
		apiKeysByID:    make(map[string]*domain.APIKey),
		tenancy:        newTenancyStore(),
		qr:             newQRStore(),
		pc:             newPagesCampaignsStore(),
	}
}

func (r *Repository) Ping(_ context.Context) error { return nil }

func slugKey(domainHost, shortCode string) string {
	h := strings.ToLower(strings.TrimSpace(domainHost))
	if h == "" {
		return shortCode
	}
	return h + "|" + shortCode
}

func (r *Repository) formatShortURL(domainHost, shortCode string) string {
	if h := strings.ToLower(strings.TrimSpace(domainHost)); h != "" {
		return "https://" + h + "/" + shortCode
	}
	return r.baseShortURL + "/" + shortCode
}

func (r *Repository) Create(_ context.Context, link *domain.Link) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := slugKey(link.DomainHost, link.ShortCode)
	if _, exists := r.bySlug[key]; exists {
		return apperror.Conflict(apperror.CodeKeywordAlreadyExists, "Short code is already in use.", "custom_slug")
	}
	cp := cloneLink(link)
	cp.ShortURL = r.formatShortURL(cp.DomainHost, cp.ShortCode)
	link.ShortURL = cp.ShortURL
	r.byID[cp.ID] = cp
	r.bySlug[key] = cp.ID
	return nil
}

// CreateWithQuota mirrors the single-transaction PostgreSQL CreateWithQuota semantics:
// entitlement verification, quota enforcement, slug uniqueness check, link insertion,
// tag attachment, and usage increment all execute atomically under one mutex acquisition.
func (r *Repository) CreateWithQuota(_ context.Context, link *domain.Link, quota *domain.LinkQuotaCharge, tagNames []string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var (
		t        *tenancyStore
		usageKey string
		nextU    domain.UsageCounter
	)
	if quota != nil {
		t = r.ensureTenancy()
		ent, ok := t.entitlements[quota.OrgID]
		if !ok {
			return nil, apperror.PaymentRequired(apperror.CodeSubscriptionNotFound, "Organization subscription record was not found.")
		}
		usageKey = quota.OrgID + "|" + quota.PeriodYM
		u := t.usage[usageKey]
		u.OrgID = quota.OrgID
		u.PeriodYM = quota.PeriodYM
		if err := ent.CheckQuota(u, quota.LinksDelta, quota.CustomSlugDelta, 0); err != nil {
			return nil, err
		}
		nextU = u
		nextU.LinksCreated += quota.LinksDelta
		nextU.CustomBackhalvesUsed += quota.CustomSlugDelta
	}

	key := slugKey(link.DomainHost, link.ShortCode)
	if _, exists := r.bySlug[key]; exists {
		return nil, apperror.Conflict(apperror.CodeKeywordAlreadyExists, "Short code is already in use.", "custom_slug")
	}

	cp := cloneLink(link)
	cp.ShortURL = r.formatShortURL(cp.DomainHost, cp.ShortCode)
	var cleanTags []string
	if len(tagNames) > 0 && link.WorkspaceID != nil && *link.WorkspaceID != "" {
		cleanTags = r.attachLinkTagsLocked(*link.WorkspaceID, cp.ID, tagNames)
		cp.Tags = append([]string(nil), cleanTags...)
	}

	r.byID[cp.ID] = cp
	r.bySlug[key] = cp.ID
	if quota != nil {
		t.usage[usageKey] = nextU
	}
	link.ShortURL = cp.ShortURL
	if len(cleanTags) > 0 {
		link.Tags = cleanTags
	}
	return cleanTags, nil
}

func (r *Repository) GetByID(_ context.Context, id string) (*domain.Link, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	l, ok := r.byID[id]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	return cloneLink(l), nil
}

func (r *Repository) GetByShortCode(_ context.Context, shortCode string) (*domain.Link, error) {
	return r.GetByHostAndShortCode(context.Background(), "", shortCode)
}

func (r *Repository) GetByHostAndShortCode(_ context.Context, domainHost, shortCode string) (*domain.Link, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.bySlug[slugKey(domainHost, shortCode)]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	return cloneLink(r.byID[id]), nil
}

func (r *Repository) List(_ context.Context, filter domain.LinkListFilter) (*domain.LinkListResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	q := strings.ToLower(strings.TrimSpace(filter.Query))
	var matched []domain.Link
	for _, l := range r.byID {
		if filter.OwnerID != nil {
			if l.OwnerID == nil || *l.OwnerID != *filter.OwnerID {
				continue
			}
		}
		if filter.WorkspaceID != nil {
			if l.WorkspaceID == nil || *l.WorkspaceID != *filter.WorkspaceID {
				continue
			}
		}
		if filter.DomainID != nil {
			if l.DomainID == nil || *l.DomainID != *filter.DomainID {
				continue
			}
		}
		if filter.Status == "archived" {
			if !l.IsArchived {
				continue
			}
		} else {
			if !filter.IncludeArchived && l.IsArchived {
				continue
			}
			if filter.Status == "active" && !l.IsActive {
				continue
			}
			if filter.Status == "paused" && l.IsActive {
				continue
			}
		}
		if tagFilter := strings.TrimSpace(filter.Tag); tagFilter != "" {
			matchedTag := false
			for _, tg := range l.Tags {
				if strings.EqualFold(tg, tagFilter) {
					matchedTag = true
					break
				}
			}
			if !matchedTag {
				continue
			}
		}
		if filter.HasUTM != nil && l.UTM.HasAny() != *filter.HasUTM {
			continue
		}
		if q != "" {
			hay := strings.ToLower(l.ShortCode + " " + l.DestinationURL + " " + l.Title + " " + l.UTM.UTMCampaign)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		matched = append(matched, *cloneLink(l))
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].ID > matched[j].ID
		}
		return matched[i].CreatedAt.After(matched[j].CreatedAt)
	})

	total := len(matched)
	limit := filter.Limit
	if limit <= 0 || limit > 100 {
		limit = 25
	}

	if cursorTS, cursorID, ok := domain.DecodeLinkCursor(filter.Cursor); ok {
		filtered := make([]domain.Link, 0, limit)
		hasMore := false
		for _, item := range matched {
			if item.CreatedAt.Before(cursorTS) || (item.CreatedAt.Equal(cursorTS) && item.ID < cursorID) {
				if len(filtered) < limit {
					filtered = append(filtered, item)
				} else {
					hasMore = true
					break
				}
			}
		}
		nextCursor := ""
		if hasMore && len(filtered) > 0 {
			last := filtered[len(filtered)-1]
			nextCursor = domain.EncodeLinkCursor(last.CreatedAt, last.ID)
		}
		return &domain.LinkListResult{
			Items:      filtered,
			Total:      total,
			Limit:      limit,
			Offset:     0,
			NextCursor: nextCursor,
		}, nil
	}

	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return &domain.LinkListResult{Items: []domain.Link{}, Total: total, Limit: limit, Offset: offset}, nil
	}
	end := offset + limit
	hasMore := end < total
	if end > total {
		end = total
	}
	items := matched[offset:end]
	nextCursor := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor = domain.EncodeLinkCursor(last.CreatedAt, last.ID)
	}
	return &domain.LinkListResult{
		Items:      items,
		Total:      total,
		Limit:      limit,
		Offset:     offset,
		NextCursor: nextCursor,
	}, nil
}

func (r *Repository) Update(_ context.Context, link *domain.Link) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byID[link.ID]; !ok {
		return apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	cp := cloneLink(link)
	cp.ShortURL = r.formatShortURL(cp.DomainHost, cp.ShortCode)
	link.ShortURL = cp.ShortURL
	r.byID[cp.ID] = cp
	return nil
}

func (r *Repository) Delete(_ context.Context, id string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.byID[id]
	if !ok {
		return "", apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	delete(r.bySlug, slugKey(l.DomainHost, l.ShortCode))
	delete(r.byID, id)
	delete(r.events, id)
	return l.ShortCode, nil
}

func (r *Repository) RecordClicksBatch(_ context.Context, events []domain.ClickEvent) error {
	if len(events) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ev := range events {
		l, ok := r.byID[ev.LinkID]
		if !ok {
			continue
		}
		l.ClickCount++
		r.events[ev.LinkID] = append(r.events[ev.LinkID], ev)
	}
	return nil
}

func (r *Repository) GetLinkAnalytics(_ context.Context, linkID string, days int, now time.Time) (*domain.LinkAnalytics, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	l, ok := r.byID[linkID]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found.")
	}
	if days < 1 || days > 90 {
		days = 14
	}
	since := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -(days - 1))

	res := &domain.LinkAnalytics{
		LinkID:       l.ID,
		ShortCode:    l.ShortCode,
		Days:         days,
		Daily:        make([]domain.DailyClickStat, 0, days),
		TopReferrers: make([]domain.BreakdownItem, 0),
		TopCountries: make([]domain.BreakdownItem, 0),
		Devices:      make([]domain.BreakdownItem, 0),
	}

	uniqueAll := make(map[string]struct{})
	dailyClicks := make(map[string]int64)
	dailyUniques := make(map[string]map[string]struct{})
	refCounts := make(map[string]int64)
	countryCounts := make(map[string]int64)
	deviceCounts := make(map[string]int64)

	for _, ev := range r.events[linkID] {
		ts := ev.ClickedAt.UTC()
		if ts.Before(since) {
			continue
		}
		res.TotalClicks++
		uniqueAll[ev.VisitorHash] = struct{}{}
		dayKey := ts.Format("2006-01-02")
		dailyClicks[dayKey]++
		if dailyUniques[dayKey] == nil {
			dailyUniques[dayKey] = make(map[string]struct{})
		}
		dailyUniques[dayKey][ev.VisitorHash] = struct{}{}
		refCounts[ev.ReferrerHost]++
		countryCounts[ev.CountryCode]++
		deviceCounts[ev.DeviceType]++
	}
	res.UniqueVisitors = int64(len(uniqueAll))

	for i := 0; i < days; i++ {
		dayKey := since.AddDate(0, 0, i).Format("2006-01-02")
		res.Daily = append(res.Daily, domain.DailyClickStat{
			Date:           dayKey,
			Clicks:         dailyClicks[dayKey],
			UniqueVisitors: int64(len(dailyUniques[dayKey])),
		})
	}
	res.TopReferrers = mapToTopBreakdown(refCounts, 10)
	res.TopCountries = mapToTopBreakdown(countryCounts, 10)
	res.Devices = mapToTopBreakdown(deviceCounts, 10)
	return res, nil
}

func mapToTopBreakdown(counts map[string]int64, limit int) []domain.BreakdownItem {
	items := make([]domain.BreakdownItem, 0, len(counts))
	for k, v := range counts {
		items = append(items, domain.BreakdownItem{Name: k, Count: v})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Count == items[j].Count {
			return items[i].Name < items[j].Name
		}
		return items[i].Count > items[j].Count
	})
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}

func cloneLink(l *domain.Link) *domain.Link {
	cp := *l
	if l.ExpiresAt != nil {
		t := *l.ExpiresAt
		cp.ExpiresAt = &t
	}
	if l.OwnerID != nil {
		o := *l.OwnerID
		cp.OwnerID = &o
	}
	if l.WorkspaceID != nil {
		w := *l.WorkspaceID
		cp.WorkspaceID = &w
	}
	if l.DomainID != nil {
		d := *l.DomainID
		cp.DomainID = &d
	}
	if l.ArchivedAt != nil {
		t := *l.ArchivedAt
		cp.ArchivedAt = &t
	}
	if len(l.Tags) > 0 {
		cp.Tags = append([]string(nil), l.Tags...)
	}
	return &cp
}
