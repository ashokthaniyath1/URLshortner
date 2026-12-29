package domain

import (
	"strings"
	"time"
)

// UTMParams holds optional campaign tracking parameters merged into destination URLs.
type UTMParams struct {
	UTMSource   string `json:"utm_source"`
	UTMMedium   string `json:"utm_medium"`
	UTMCampaign string `json:"utm_campaign"`
	UTMTerm     string `json:"utm_term"`
}

// HasAny reports whether at least one UTM field is non-empty.
func (u UTMParams) HasAny() bool {
	return u.UTMSource != "" || u.UTMMedium != "" || u.UTMCampaign != "" || u.UTMTerm != ""
}

// Link is the core persisted short-link entity.
type Link struct {
	ID             string     `json:"id"`
	ShortCode      string     `json:"short_code"`
	ShortURL       string     `json:"short_url"`
	DestinationURL string     `json:"destination_url"`
	OwnerID        *string    `json:"owner_id,omitempty"`
	WorkspaceID    *string    `json:"workspace_id,omitempty"`
	DomainID       *string    `json:"domain_id,omitempty"`
	DomainHost     string     `json:"domain_host,omitempty"`
	Title          string     `json:"title"`
	Tags           []string   `json:"tags,omitempty"`
	UTM            UTMParams  `json:"utm"`
	IsActive       bool       `json:"is_active"`
	IsArchived     bool       `json:"is_archived"`
	ArchivedAt     *time.Time `json:"archived_at,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at"`
	ClickCount     int64      `json:"click_count"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// IsExpired reports whether the link has passed its expiration timestamp.
func (l *Link) IsExpired(now time.Time) bool {
	return l.ExpiresAt != nil && !now.Before(*l.ExpiresAt)
}

// CreateLinkInput defines the payload for creating a short link.
type CreateLinkInput struct {
	DestinationURL string     `json:"destination_url"`
	CustomSlug     string     `json:"custom_slug"`
	WorkspaceID    string     `json:"workspace_id,omitempty"`
	DomainID       string     `json:"domain_id,omitempty"`
	Title          string     `json:"title"`
	Tags           []string   `json:"tags,omitempty"`
	ExpiresIn      string     `json:"expires_in"`
	ExpiresAt      *time.Time `json:"expires_at"`
	UTM            UTMParams  `json:"utm"`
	BotToken       string     `json:"bot_token,omitempty"`
	OwnerID        *string    `json:"-"`
}

// UpdateLinkInput defines partial update fields for PATCH /api/v1/links/:id.
type UpdateLinkInput struct {
	DestinationURL *string    `json:"destination_url"`
	Title          *string    `json:"title"`
	Tags           *[]string  `json:"tags"`
	IsActive       *bool      `json:"is_active"`
	IsArchived     *bool      `json:"is_archived"`
	ExpiresIn      *string    `json:"expires_in"`
	ExpiresAt      *time.Time `json:"expires_at"`
	ClearExpiry    bool       `json:"clear_expiry"`
	UTM            *UTMParams `json:"utm"`
}

// LinkListFilter constrains GET /api/v1/links queries.
type LinkListFilter struct {
	OwnerID         *string
	WorkspaceID     *string
	DomainID        *string
	Tag             string
	Query           string
	Status          string // "all" | "active" | "paused" | "archived"
	IncludeArchived bool
	HasUTM          *bool
	Limit           int
	Offset          int
	Cursor          string // optional keyset pagination cursor (RFC3339Nano|id)
}

// LinkListResult represents a paginated response of links.
type LinkListResult struct {
	Items      []Link `json:"items"`
	Total      int    `json:"total"`
	Limit      int    `json:"limit"`
	Offset     int    `json:"offset"`
	NextCursor string `json:"next_cursor,omitempty"`
}

// EncodeLinkCursor builds a keyset pagination cursor from a link's (created_at, id).
func EncodeLinkCursor(createdAt time.Time, id string) string {
	return createdAt.UTC().Format(time.RFC3339Nano) + "|" + id
}

// DecodeLinkCursor parses a keyset pagination cursor into (created_at, id).
func DecodeLinkCursor(raw string) (time.Time, string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, "", false
	}
	parts := strings.SplitN(trimmed, "|", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return time.Time{}, "", false
	}
	ts, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return time.Time{}, "", false
	}
	return ts.UTC(), parts[1], true
}

// ClickEvent captures one privacy-safe redirect telemetry event.
type ClickEvent struct {
	LinkID       string
	ClickedAt    time.Time
	VisitorHash  string
	ReferrerHost string
	CountryCode  string
	DeviceType   string
	Channel      string
}

// DailyClickStat represents aggregated counts for one UTC date.
type DailyClickStat struct {
	Date           string `json:"date"`
	Clicks         int64  `json:"clicks"`
	UniqueVisitors int64  `json:"unique_visitors"`
}

// BreakdownItem represents a labeled metric count for referrers, countries, or devices.
type BreakdownItem struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// LinkAnalytics is the response payload for GET /api/v1/links/:id/analytics.
type LinkAnalytics struct {
	LinkID         string           `json:"link_id"`
	ShortCode      string           `json:"short_code"`
	Days           int              `json:"days"`
	TotalClicks    int64            `json:"total_clicks"`
	UniqueVisitors int64            `json:"unique_visitors"`
	Daily          []DailyClickStat `json:"daily"`
	TopReferrers   []BreakdownItem  `json:"top_referrers"`
	TopCountries   []BreakdownItem  `json:"top_countries"`
	Devices        []BreakdownItem  `json:"devices"`
}

// RecentClickEvent is a privacy-safe live click/scan entry for the real-time feed.
type RecentClickEvent struct {
	ClickedAt    time.Time `json:"clicked_at"`
	LinkID       string    `json:"link_id"`
	ShortCode    string    `json:"short_code"`
	Channel      string    `json:"channel"`
	DeviceType   string    `json:"device_type"`
	ReferrerHost string    `json:"referrer_host"`
	CountryCode  string    `json:"country_code"`
}

// WorkspaceAnalytics powers the real-time 7-widget analytics dashboard.
type WorkspaceAnalytics struct {
	Days              int                `json:"days"`
	Channel           string             `json:"channel"`
	TotalClicks       int64              `json:"total_clicks"`
	PrevTotalClicks   int64              `json:"prev_total_clicks"`
	DeltaPct          float64            `json:"delta_pct"`
	UniqueVisitors    int64              `json:"unique_visitors"`
	LinkClicks        int64              `json:"link_clicks"`
	QRScans           int64              `json:"qr_scans"`
	TopDay            string             `json:"top_day"`
	TopDayClicks      int64              `json:"top_day_clicks"`
	TopLocation       string             `json:"top_location"`
	TopLocationClicks int64              `json:"top_location_clicks"`
	Daily             []DailyClickStat   `json:"daily"`
	PrevDaily         []DailyClickStat   `json:"prev_daily"`
	TopReferrers      []BreakdownItem    `json:"top_referrers"`
	TopCountries      []BreakdownItem    `json:"top_countries"`
	Devices           []BreakdownItem    `json:"devices"`
	RecentEvents      []RecentClickEvent `json:"recent_events"`
}
