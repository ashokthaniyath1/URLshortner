package memory

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

type tenancyStore struct {
	orgs          map[string]*domain.Organization
	workspaces    map[string]*domain.Workspace
	orgMembers    map[string]map[string]string // orgID -> userID -> role
	wsMembers     map[string]map[string]string // wsID -> userID -> role
	entitlements  map[string]domain.PlanEntitlements
	usage         map[string]domain.UsageCounter // orgID|periodYM -> UsageCounter
	domainsByID   map[string]*domain.CustomDomain
	domainsByHost map[string]string // hostname -> domainID
	tagsByID      map[string]*domain.Tag
	linkTags      map[string][]string // linkID -> []tagName
}

func newTenancyStore() *tenancyStore {
	return &tenancyStore{
		orgs:          make(map[string]*domain.Organization),
		workspaces:    make(map[string]*domain.Workspace),
		orgMembers:    make(map[string]map[string]string),
		wsMembers:     make(map[string]map[string]string),
		entitlements:  make(map[string]domain.PlanEntitlements),
		usage:         make(map[string]domain.UsageCounter),
		domainsByID:   make(map[string]*domain.CustomDomain),
		domainsByHost: make(map[string]string),
		tagsByID:      make(map[string]*domain.Tag),
		linkTags:      make(map[string][]string),
	}
}

func (r *Repository) ensureTenancy() *tenancyStore {
	if r.tenancy == nil {
		r.tenancy = newTenancyStore()
	}
	return r.tenancy
}

func (r *Repository) CreateOrganizationWithWorkspace(_ context.Context, org *domain.Organization, ws *domain.Workspace, userID string, ent domain.PlanEntitlements) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.ensureTenancy()

	orgCopy := *org
	wsCopy := *ws
	t.orgs[org.ID] = &orgCopy
	t.workspaces[ws.ID] = &wsCopy
	if t.orgMembers[org.ID] == nil {
		t.orgMembers[org.ID] = make(map[string]string)
	}
	t.orgMembers[org.ID][userID] = domain.OrgRoleOwner
	if t.wsMembers[ws.ID] == nil {
		t.wsMembers[ws.ID] = make(map[string]string)
	}
	t.wsMembers[ws.ID][userID] = domain.WorkspaceRoleAdmin
	t.entitlements[org.ID] = ent
	return nil
}

func (r *Repository) ListWorkspacesByUser(_ context.Context, userID, periodYM string) ([]domain.WorkspaceSummary, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tenancy == nil {
		return []domain.WorkspaceSummary{}, nil
	}
	t := r.tenancy
	var out []domain.WorkspaceSummary
	for wsID, members := range t.wsMembers {
		role, ok := members[userID]
		if !ok {
			continue
		}
		ws, ok := t.workspaces[wsID]
		if !ok {
			continue
		}
		org, ok := t.orgs[ws.OrgID]
		if !ok {
			continue
		}
		ent, ok := t.entitlements[org.ID]
		if !ok {
			ent = domain.PlanEntitlements{Status: domain.SubscriptionStatusMissing}
		}
		u := t.usage[org.ID+"|"+periodYM]
		u.OrgID = org.ID
		u.PeriodYM = periodYM
		out = append(out, domain.WorkspaceSummary{
			Workspace:    *ws,
			Organization: *org,
			Role:         role,
			Entitlements: ent,
			Usage:        u,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Workspace.CreatedAt.Before(out[j].Workspace.CreatedAt)
	})
	return out, nil
}

func (r *Repository) GetWorkspaceForUser(_ context.Context, userID, workspaceID string) (*domain.WorkspaceSummary, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tenancy == nil {
		return nil, apperror.NotFound(apperror.CodeWorkspaceNotFound, "Workspace not found.")
	}
	t := r.tenancy
	role, ok := t.wsMembers[workspaceID][userID]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeWorkspaceNotFound, "Workspace not found.")
	}
	ws, ok := t.workspaces[workspaceID]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeWorkspaceNotFound, "Workspace not found.")
	}
	org, ok := t.orgs[ws.OrgID]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeWorkspaceNotFound, "Workspace not found.")
	}
	ent, ok := t.entitlements[org.ID]
	if !ok {
		ent = domain.PlanEntitlements{Status: domain.SubscriptionStatusMissing}
	}
	periodYM := time.Now().UTC().Format("2006-01")
	u := t.usage[org.ID+"|"+periodYM]
	u.OrgID = org.ID
	u.PeriodYM = periodYM
	return &domain.WorkspaceSummary{
		Workspace:    *ws,
		Organization: *org,
		Role:         role,
		Entitlements: ent,
		Usage:        u,
	}, nil
}

func (r *Repository) CreateWorkspace(_ context.Context, ws *domain.Workspace, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.ensureTenancy()
	role, ok := t.orgMembers[ws.OrgID][userID]
	if !ok || (role != domain.OrgRoleOwner && role != domain.OrgRoleAdmin) {
		return apperror.Forbidden(apperror.CodeForbidden, "Only organization owners or admins can create workspaces.")
	}
	wsCopy := *ws
	t.workspaces[ws.ID] = &wsCopy
	t.wsMembers[ws.ID] = map[string]string{userID: domain.WorkspaceRoleAdmin}
	return nil
}

// SetOrgEntitlements overrides an organization's subscription entitlements in memory (for tests).
func (r *Repository) SetOrgEntitlements(orgID string, ent domain.PlanEntitlements) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureTenancy().entitlements[orgID] = ent
}

// DeleteOrgEntitlements removes an organization's subscription record in memory (for tests).
func (r *Repository) DeleteOrgEntitlements(orgID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tenancy != nil {
		delete(r.tenancy.entitlements, orgID)
	}
}

func (r *Repository) GetEntitlementsAndUsage(_ context.Context, orgID, periodYM string) (domain.PlanEntitlements, domain.UsageCounter, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tenancy == nil {
		return domain.PlanEntitlements{}, domain.UsageCounter{}, apperror.PaymentRequired(
			apperror.CodeSubscriptionNotFound,
			"Organization subscription record was not found.",
		)
	}
	ent, ok := r.tenancy.entitlements[orgID]
	if !ok {
		return domain.PlanEntitlements{}, domain.UsageCounter{}, apperror.PaymentRequired(
			apperror.CodeSubscriptionNotFound,
			"Organization subscription record was not found.",
		)
	}
	u := r.tenancy.usage[orgID+"|"+periodYM]
	u.OrgID = orgID
	u.PeriodYM = periodYM
	return ent, u, nil
}

func (r *Repository) ConsumeQuota(_ context.Context, orgID, periodYM string, linksDelta, customSlugDelta, qrDelta int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.ensureTenancy()

	ent, ok := t.entitlements[orgID]
	if !ok {
		return apperror.PaymentRequired(apperror.CodeSubscriptionNotFound, "Organization subscription record was not found.")
	}
	key := orgID + "|" + periodYM
	u := t.usage[key]
	u.OrgID = orgID
	u.PeriodYM = periodYM

	if err := ent.CheckQuota(u, linksDelta, customSlugDelta, qrDelta); err != nil {
		return err
	}

	u.LinksCreated += linksDelta
	u.CustomBackhalvesUsed += customSlugDelta
	u.QRCodesCreated += qrDelta
	t.usage[key] = u
	return nil
}

func (r *Repository) IncrementUsage(_ context.Context, orgID, periodYM string, linksDelta, customSlugDelta, qrDelta int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.ensureTenancy()
	key := orgID + "|" + periodYM
	u := t.usage[key]
	u.OrgID = orgID
	u.PeriodYM = periodYM
	u.LinksCreated = max(0, u.LinksCreated+linksDelta)
	u.CustomBackhalvesUsed = max(0, u.CustomBackhalvesUsed+customSlugDelta)
	u.QRCodesCreated = max(0, u.QRCodesCreated+qrDelta)
	t.usage[key] = u
	return nil
}

func (r *Repository) CreateCustomDomain(_ context.Context, d *domain.CustomDomain) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.ensureTenancy()
	if _, exists := t.domainsByHost[d.Hostname]; exists {
		return apperror.Conflict(apperror.CodeDomainAlreadyExists, "Custom domain is already registered.", "hostname")
	}
	cp := *d
	t.domainsByID[cp.ID] = &cp
	t.domainsByHost[cp.Hostname] = cp.ID
	return nil
}

func (r *Repository) GetCustomDomainByID(_ context.Context, id string) (*domain.CustomDomain, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tenancy == nil {
		return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
	}
	d, ok := r.tenancy.domainsByID[id]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
	}
	cp := *d
	return &cp, nil
}

func (r *Repository) GetCustomDomainByHostname(_ context.Context, hostname string) (*domain.CustomDomain, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tenancy == nil {
		return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
	}
	id, ok := r.tenancy.domainsByHost[strings.ToLower(strings.TrimSpace(hostname))]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
	}
	cp := *r.tenancy.domainsByID[id]
	return &cp, nil
}

func (r *Repository) ListCustomDomainsByWorkspace(_ context.Context, workspaceID string) ([]domain.CustomDomain, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tenancy == nil {
		return []domain.CustomDomain{}, nil
	}
	out := make([]domain.CustomDomain, 0)
	for _, d := range r.tenancy.domainsByID {
		if d.WorkspaceID == workspaceID {
			out = append(out, *d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (r *Repository) UpdateCustomDomainStatus(_ context.Context, id, dnsStatus, tlsStatus string, verifiedAt *time.Time) (*domain.CustomDomain, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.ensureTenancy()
	d, ok := t.domainsByID[id]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
	}
	d.DNSStatus = dnsStatus
	d.TLSStatus = tlsStatus
	d.VerifiedAt = verifiedAt
	cp := *d
	return &cp, nil
}

func (r *Repository) DeleteCustomDomain(_ context.Context, workspaceID, domainID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.ensureTenancy()
	d, ok := t.domainsByID[domainID]
	if !ok || d.WorkspaceID != workspaceID {
		return apperror.NotFound(apperror.CodeDomainNotFound, "Custom domain not found.")
	}
	delete(t.domainsByHost, d.Hostname)
	delete(t.domainsByID, domainID)
	return nil
}

func (r *Repository) CreateTag(_ context.Context, tag *domain.Tag) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.ensureTenancy()
	for _, existing := range t.tagsByID {
		if existing.WorkspaceID == tag.WorkspaceID && strings.EqualFold(existing.Name, tag.Name) {
			return apperror.Conflict(apperror.CodeInvalidTag, "Tag already exists in this workspace.", "name")
		}
	}
	cp := *tag
	t.tagsByID[cp.ID] = &cp
	return nil
}

func (r *Repository) ListTagsByWorkspace(_ context.Context, workspaceID string) ([]domain.Tag, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tenancy == nil {
		return []domain.Tag{}, nil
	}
	out := make([]domain.Tag, 0)
	for _, tg := range r.tenancy.tagsByID {
		if tg.WorkspaceID == workspaceID {
			out = append(out, *tg)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r *Repository) DeleteTag(_ context.Context, workspaceID, tagID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.ensureTenancy()
	tg, ok := t.tagsByID[tagID]
	if !ok || tg.WorkspaceID != workspaceID {
		return apperror.NotFound(apperror.CodeTagNotFound, "Tag not found.")
	}
	delete(t.tagsByID, tagID)
	return nil
}

func (r *Repository) SetLinkTags(_ context.Context, workspaceID, linkID string, tagNames []string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	clean := r.attachLinkTagsLocked(workspaceID, linkID, tagNames)
	if l, ok := r.byID[linkID]; ok {
		l.Tags = append([]string(nil), clean...)
	}
	return clean, nil
}

func (r *Repository) attachLinkTagsLocked(workspaceID, linkID string, tagNames []string) []string {
	t := r.ensureTenancy()
	clean := make([]string, 0, len(tagNames))
	seen := make(map[string]struct{}, len(tagNames))
	for _, raw := range tagNames {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		lower := strings.ToLower(name)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		clean = append(clean, name)

		// Auto-register workspace tag if missing.
		if workspaceID != "" {
			found := false
			for _, tg := range t.tagsByID {
				if tg.WorkspaceID == workspaceID && strings.EqualFold(tg.Name, name) {
					found = true
					break
				}
			}
			if !found {
				id := uuid.NewString()
				t.tagsByID[id] = &domain.Tag{
					ID:          id,
					WorkspaceID: workspaceID,
					Name:        name,
					Color:       "#111111",
					CreatedAt:   time.Now().UTC(),
				}
			}
		}
	}
	t.linkTags[linkID] = clean
	return clean
}

func (r *Repository) GetLinkTags(_ context.Context, linkID string) ([]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tenancy == nil {
		return nil, nil
	}
	return append([]string(nil), r.tenancy.linkTags[linkID]...), nil
}
