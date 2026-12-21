package domain

import "time"

// Click event attribution channels.
const (
	ChannelLinkClick = "link_click"
	ChannelQRScan    = "qr_scan"
)

// QR module styles.
const (
	QRStyleSharp   = "sharp"
	QRStyleRounded = "rounded"
)

// QRCode represents a persisted dynamic QR code bound to a short link.
type QRCode struct {
	ID             string    `json:"id"`
	WorkspaceID    string    `json:"workspace_id"`
	LinkID         string    `json:"link_id"`
	ShortCode      string    `json:"short_code"`
	ShortURL       string    `json:"short_url"`
	DestinationURL string    `json:"destination_url"`
	Title          string    `json:"title"`
	FgColor        string    `json:"fg_color"`
	BgColor        string    `json:"bg_color"`
	ModuleStyle    string    `json:"module_style"`
	ScanCount      int64     `json:"scan_count"`
	IsArchived     bool      `json:"is_archived"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// CreateQRCodeInput is the request payload for POST /api/v1/workspaces/:wsId/qrcodes.
type CreateQRCodeInput struct {
	LinkID         string `json:"link_id,omitempty"`
	DestinationURL string `json:"destination_url,omitempty"`
	CustomSlug     string `json:"custom_slug,omitempty"`
	DomainID       string `json:"domain_id,omitempty"`
	Title          string `json:"title,omitempty"`
	FgColor        string `json:"fg_color,omitempty"`
	BgColor        string `json:"bg_color,omitempty"`
	ModuleStyle    string `json:"module_style,omitempty"`
}

// UpdateQRCodeInput is the request payload for PATCH /api/v1/workspaces/:wsId/qrcodes/:qrId.
type UpdateQRCodeInput struct {
	DestinationURL *string `json:"destination_url,omitempty"`
	Title          *string `json:"title,omitempty"`
	FgColor        *string `json:"fg_color,omitempty"`
	BgColor        *string `json:"bg_color,omitempty"`
	ModuleStyle    *string `json:"module_style,omitempty"`
	IsArchived     *bool   `json:"is_archived,omitempty"`
}

// BulkRowError describes a single failed row during bulk CSV link upload.
type BulkRowError struct {
	Row     int    `json:"row"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// BulkUploadJob records the outcome of a bulk CSV link creation request.
type BulkUploadJob struct {
	ID            string         `json:"id"`
	WorkspaceID   string         `json:"workspace_id"`
	UserID        string         `json:"user_id"`
	Filename      string         `json:"filename"`
	Status        string         `json:"status"`
	TotalRows     int            `json:"total_rows"`
	SucceededRows int            `json:"succeeded_rows"`
	FailedRows    int            `json:"failed_rows"`
	Errors        []BulkRowError `json:"errors"`
	CreatedAt     time.Time      `json:"created_at"`
	CompletedAt   *time.Time     `json:"completed_at,omitempty"`
}
