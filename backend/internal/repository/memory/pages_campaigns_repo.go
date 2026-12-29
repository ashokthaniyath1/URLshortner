package memory

import (
	"context"
	"sort"
	"strings"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

type campaignLinkBinding struct {
	linkID       string
	channelLabel string
}

type pagesCampaignsStore struct {
	pagesByID     map[string]*domain.LandingPage
	pagesBySlug   map[string]string
	campaignsByID map[string]*domain.Campaign
	campaignLinks map[string][]campaignLinkBinding
}

func newPagesCampaignsStore() *pagesCampaignsStore {
	return &pagesCampaignsStore{
		pagesByID:     make(map[string]*domain.LandingPage),
		pagesBySlug:   make(map[string]string),
		campaignsByID: make(map[string]*domain.Campaign),
		campaignLinks: make(map[string][]campaignLinkBinding),
	}
}

func (r *Repository) ensurePC() *pagesCampaignsStore {
	if r.pc == nil {
		r.pc = newPagesCampaignsStore()
	}
	return r.pc
}

func (r *Repository) clonePage(p *domain.LandingPage) domain.LandingPage {
	cp := *p
	cp.PublicURL = r.baseShortURL + "/p/" + cp.Slug
	cp.Blocks = make([]domain.PageBlock, len(p.Blocks))
	copy(cp.Blocks, p.Blocks)
	return cp
}

func (r *Repository) CreatePage(_ context.Context, page *domain.LandingPage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensurePC()
	slug := strings.ToLower(strings.TrimSpace(page.Slug))
	if _, exists := s.pagesBySlug[slug]; exists {
		return apperror.Conflict(apperror.CodePageSlugExists, "Page slug is already in use.", "slug")
	}
	cp := r.clonePage(page)
	cp.Slug = slug
	s.pagesByID[cp.ID] = &cp
	s.pagesBySlug[slug] = cp.ID
	*page = r.clonePage(&cp)
	return nil
}

func (r *Repository) GetPageByID(_ context.Context, id string) (*domain.LandingPage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.pc == nil {
		return nil, apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	p, ok := r.pc.pagesByID[id]
	if !ok {
		return nil, apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	cp := r.clonePage(p)
	return &cp, nil
}

func (r *Repository) GetPublishedPageBySlug(_ context.Context, slug string) (*domain.LandingPage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.pc == nil {
		return nil, apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	id, ok := r.pc.pagesBySlug[strings.ToLower(strings.TrimSpace(slug))]
	if !ok {
		return nil, apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	p := r.pc.pagesByID[id]
	if !p.IsPublished {
		return nil, apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	cp := r.clonePage(p)
	return &cp, nil
}

func (r *Repository) IncrementPageViews(_ context.Context, pageID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pc == nil {
		return nil
	}
	if p, ok := r.pc.pagesByID[pageID]; ok {
		p.ViewCount++
	}
	return nil
}

func (r *Repository) FlushPageViewsBatch(_ context.Context, deltas map[string]int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pc == nil {
		return nil
	}
	for pageID, delta := range deltas {
		if delta <= 0 {
			continue
		}
		if p, ok := r.pc.pagesByID[pageID]; ok {
			p.ViewCount += delta
		}
	}
	return nil
}

func (r *Repository) ListPagesByWorkspace(_ context.Context, workspaceID string) ([]domain.LandingPage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.pc == nil {
		return []domain.LandingPage{}, nil
	}
	out := make([]domain.LandingPage, 0)
	for _, p := range r.pc.pagesByID {
		if p.WorkspaceID == workspaceID {
			out = append(out, r.clonePage(p))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (r *Repository) UpdatePage(_ context.Context, page *domain.LandingPage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensurePC()
	if _, ok := s.pagesByID[page.ID]; !ok {
		return apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	cp := r.clonePage(page)
	s.pagesByID[cp.ID] = &cp
	*page = r.clonePage(&cp)
	return nil
}

func (r *Repository) DeletePage(_ context.Context, workspaceID, pageID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pc == nil {
		return apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	p, ok := r.pc.pagesByID[pageID]
	if !ok || p.WorkspaceID != workspaceID {
		return apperror.NotFound(apperror.CodePageNotFound, "Landing page not found.")
	}
	delete(r.pc.pagesBySlug, p.Slug)
	delete(r.pc.pagesByID, pageID)
	return nil
}

func (r *Repository) hydrateCampaign(c *domain.Campaign) domain.Campaign {
	cp := *c
	bindings := r.pc.campaignLinks[c.ID]
	cp.Links = make([]domain.CampaignLink, 0, len(bindings))
	var total int64
	for _, b := range bindings {
		if l, ok := r.byID[b.linkID]; ok {
			total += l.ClickCount
			cp.Links = append(cp.Links, domain.CampaignLink{
				LinkID:         l.ID,
				ShortCode:      l.ShortCode,
				ShortURL:       r.formatShortURL(l.DomainHost, l.ShortCode),
				DestinationURL: l.DestinationURL,
				ChannelLabel:   b.channelLabel,
				ClickCount:     l.ClickCount,
			})
		}
	}
	cp.TotalClicks = total
	return cp
}

func (r *Repository) CreateCampaign(_ context.Context, c *domain.Campaign) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensurePC()
	cp := *c
	s.campaignsByID[cp.ID] = &cp
	*c = r.hydrateCampaign(&cp)
	return nil
}

func (r *Repository) GetCampaignByID(_ context.Context, id string) (*domain.Campaign, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.pc == nil {
		return nil, apperror.NotFound(apperror.CodeCampaignNotFound, "Campaign not found.")
	}
	c, ok := r.pc.campaignsByID[id]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeCampaignNotFound, "Campaign not found.")
	}
	hydrated := r.hydrateCampaign(c)
	return &hydrated, nil
}

func (r *Repository) ListCampaignsByWorkspace(_ context.Context, workspaceID string) ([]domain.Campaign, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.pc == nil {
		return []domain.Campaign{}, nil
	}
	out := make([]domain.Campaign, 0)
	for _, c := range r.pc.campaignsByID {
		if c.WorkspaceID == workspaceID {
			out = append(out, r.hydrateCampaign(c))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (r *Repository) AttachCampaignLink(_ context.Context, campaignID, linkID, channelLabel string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensurePC()
	if _, ok := s.campaignsByID[campaignID]; !ok {
		return apperror.NotFound(apperror.CodeCampaignNotFound, "Campaign not found.")
	}
	for _, existing := range s.campaignLinks[campaignID] {
		if existing.linkID == linkID {
			return nil
		}
	}
	s.campaignLinks[campaignID] = append(s.campaignLinks[campaignID], campaignLinkBinding{
		linkID:       linkID,
		channelLabel: channelLabel,
	})
	return nil
}

func (r *Repository) DeleteCampaign(_ context.Context, workspaceID, campaignID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pc == nil {
		return apperror.NotFound(apperror.CodeCampaignNotFound, "Campaign not found.")
	}
	c, ok := r.pc.campaignsByID[campaignID]
	if !ok || c.WorkspaceID != workspaceID {
		return apperror.NotFound(apperror.CodeCampaignNotFound, "Campaign not found.")
	}
	delete(r.pc.campaignsByID, campaignID)
	delete(r.pc.campaignLinks, campaignID)
	return nil
}
