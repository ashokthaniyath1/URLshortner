package domain

import "time"

// Free-tier landing pages limit verified via REA on Bitly Billing & Usage (2 pages).
const FreePlanMaxLandingPages = 2

// Landing page themes.
const (
	PageThemeMonochrome = "monochrome"
	PageThemeDark       = "dark"
	PageThemePaper      = "paper"
)

// Landing page block types.
const (
	BlockTypeLink    = "link"
	BlockTypeHeading = "heading"
	BlockTypeText    = "text"
	BlockTypeDivider = "divider"
)

// PageBlock is one ordered content element inside a Link-in-Bio landing page.
type PageBlock struct {
	ID        string `json:"id"`
	PageID    string `json:"page_id,omitempty"`
	Position  int    `json:"position"`
	BlockType string `json:"block_type"`
	Label     string `json:"label"`
	URL       string `json:"url"`
	Body      string `json:"body"`
	IsVisible bool   `json:"is_visible"`
}

// LandingPage represents a published or draft Link-in-Bio page hosted at /p/:slug.
type LandingPage struct {
	ID          string      `json:"id"`
	WorkspaceID string      `json:"workspace_id"`
	Slug        string      `json:"slug"`
	PublicURL   string      `json:"public_url"`
	Title       string      `json:"title"`
	Bio         string      `json:"bio"`
	Theme       string      `json:"theme"`
	IsPublished bool        `json:"is_published"`
	ViewCount   int64       `json:"view_count"`
	Blocks      []PageBlock `json:"blocks"`
	CreatedAt   time.Time   `json:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at"`
}

// CreatePageInput is the request payload for POST /api/v1/workspaces/:wsId/pages.
type CreatePageInput struct {
	Slug        string      `json:"slug"`
	Title       string      `json:"title"`
	Bio         string      `json:"bio"`
	Theme       string      `json:"theme"`
	IsPublished bool        `json:"is_published"`
	Blocks      []PageBlock `json:"blocks"`
}

// UpdatePageInput is the request payload for PATCH /api/v1/workspaces/:wsId/pages/:pageId.
type UpdatePageInput struct {
	Title       *string      `json:"title,omitempty"`
	Bio         *string      `json:"bio,omitempty"`
	Theme       *string      `json:"theme,omitempty"`
	IsPublished *bool        `json:"is_published,omitempty"`
	Blocks      *[]PageBlock `json:"blocks,omitempty"`
}

// CampaignLink represents a short link attached to a UTM campaign with a channel label.
type CampaignLink struct {
	LinkID         string `json:"link_id"`
	ShortCode      string `json:"short_code"`
	ShortURL       string `json:"short_url"`
	DestinationURL string `json:"destination_url"`
	ChannelLabel   string `json:"channel_label"`
	ClickCount     int64  `json:"click_count"`
}

// Campaign groups tracked links across marketing channels for unified attribution.
type Campaign struct {
	ID                 string         `json:"id"`
	WorkspaceID        string         `json:"workspace_id"`
	Name               string         `json:"name"`
	Description        string         `json:"description"`
	DefaultUTMSource   string         `json:"default_utm_source"`
	DefaultUTMMedium   string         `json:"default_utm_medium"`
	DefaultUTMCampaign string         `json:"default_utm_campaign"`
	TotalClicks        int64          `json:"total_clicks"`
	Links              []CampaignLink `json:"links"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}

// CreateCampaignInput is the request payload for POST /api/v1/workspaces/:wsId/campaigns.
type CreateCampaignInput struct {
	Name               string `json:"name"`
	Description        string `json:"description"`
	DefaultUTMSource   string `json:"default_utm_source"`
	DefaultUTMMedium   string `json:"default_utm_medium"`
	DefaultUTMCampaign string `json:"default_utm_campaign"`
}

// AddCampaignLinkInput creates and attaches a channel-tracked link to a campaign.
type AddCampaignLinkInput struct {
	DestinationURL string `json:"destination_url"`
	ChannelLabel   string `json:"channel_label"`
	UTMSource      string `json:"utm_source"`
	UTMMedium      string `json:"utm_medium"`
	CustomSlug     string `json:"custom_slug"`
}
