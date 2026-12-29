package service

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
)

const (
	maxBulkCSVRows  = 500
	maxBulkCSVBytes = 2 << 20
)

var hexColorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// QRService manages persisted Dynamic QR codes and Bulk CSV link uploads.
type QRService struct {
	qrRepo      repository.QRRepository
	tenancyRepo repository.TenancyRepository
	linkSvc     *LinkService
	now         func() time.Time
}

// NewQRService constructs a QRService.
func NewQRService(
	qrRepo repository.QRRepository,
	tenancyRepo repository.TenancyRepository,
	linkSvc *LinkService,
) *QRService {
	return &QRService{
		qrRepo:      qrRepo,
		tenancyRepo: tenancyRepo,
		linkSvc:     linkSvc,
		now:         time.Now,
	}
}

func validateQRColors(fg, bg string) (string, string, error) {
	fg = strings.TrimSpace(fg)
	bg = strings.TrimSpace(bg)
	if fg == "" {
		fg = "#111111"
	}
	if bg == "" {
		bg = "#FFFFFF"
	}
	if !hexColorPattern.MatchString(fg) {
		return "", "", apperror.BadRequest(apperror.CodeInvalidQRColor, "Foreground color must be a 6-digit hex code (e.g. #111111).", "fg_color")
	}
	if !hexColorPattern.MatchString(bg) {
		return "", "", apperror.BadRequest(apperror.CodeInvalidQRColor, "Background color must be a 6-digit hex code (e.g. #FFFFFF).", "bg_color")
	}
	return strings.ToUpper(fg), strings.ToUpper(bg), nil
}

func normalizeQRStyle(style string) string {
	if strings.EqualFold(strings.TrimSpace(style), domain.QRStyleRounded) {
		return domain.QRStyleRounded
	}
	return domain.QRStyleSharp
}

// CreateQRCode verifies workspace access & monthly QR quota, creates or binds a short link, and persists the QR code.
func (s *QRService) CreateQRCode(ctx context.Context, userID, workspaceID string, input domain.CreateQRCodeInput, clientIP string) (*domain.QRCode, error) {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot create QR codes in this workspace.")
	}

	now := s.now().UTC()
	periodYM := now.Format("2006-01")

	fg, bg, err := validateQRColors(input.FgColor, input.BgColor)
	if err != nil {
		return nil, err
	}

	var existingLink *domain.Link
	if strings.TrimSpace(input.LinkID) != "" {
		existingLink, err = s.linkSvc.GetLink(ctx, userID, strings.TrimSpace(input.LinkID))
		if err != nil {
			return nil, err
		}
		if existingLink.WorkspaceID != nil && *existingLink.WorkspaceID != workspaceID {
			return nil, apperror.NotFound(apperror.CodeLinkNotFound, "Short link not found in this workspace.")
		}
	}

	if err := s.tenancyRepo.ConsumeQuota(ctx, wsSummary.Organization.ID, periodYM, 0, 0, 1); err != nil {
		return nil, err
	}
	quotaReserved := true
	defer func() {
		if !quotaReserved {
			return
		}
		rCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if rErr := s.tenancyRepo.IncrementUsage(rCtx, wsSummary.Organization.ID, periodYM, 0, 0, -1); rErr != nil {
			slog.Default().Error("failed to release reserved QR quota after create failure",
				"org_id", wsSummary.Organization.ID, "period_ym", periodYM, "error", rErr)
		}
	}()

	link := existingLink
	if link == nil {
		uid := userID
		link, err = s.linkSvc.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: input.DestinationURL,
			CustomSlug:     input.CustomSlug,
			WorkspaceID:    workspaceID,
			DomainID:       input.DomainID,
			Title:          input.Title,
			OwnerID:        &uid,
		}, clientIP)
		if err != nil {
			return nil, err
		}
	}

	title := strings.TrimSpace(input.Title)
	if title == "" {
		title = link.Title
	}
	if len(title) > 200 {
		title = title[:200]
	}

	qr := &domain.QRCode{
		ID:          uuid.NewString(),
		WorkspaceID: workspaceID,
		LinkID:      link.ID,
		Title:       title,
		FgColor:     fg,
		BgColor:     bg,
		ModuleStyle: normalizeQRStyle(input.ModuleStyle),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.qrRepo.CreateQRCode(ctx, qr); err != nil {
		return nil, err
	}
	quotaReserved = false
	return qr, nil
}

// ListQRCodes returns all QR codes for a workspace the user can access.
func (s *QRService) ListQRCodes(ctx context.Context, userID, workspaceID string) ([]domain.QRCode, error) {
	if _, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	return s.qrRepo.ListQRCodesByWorkspace(ctx, workspaceID)
}

// UpdateQRCode mutates QR styling and optionally updates the bound short link's destination URL dynamically.
func (s *QRService) UpdateQRCode(ctx context.Context, userID, workspaceID, qrID string, input domain.UpdateQRCodeInput) (*domain.QRCode, error) {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot update QR codes in this workspace.")
	}

	qr, err := s.qrRepo.GetQRCodeByID(ctx, qrID)
	if err != nil || qr.WorkspaceID != workspaceID {
		return nil, apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
	}

	if input.DestinationURL != nil && strings.TrimSpace(*input.DestinationURL) != "" {
		dest := strings.TrimSpace(*input.DestinationURL)
		if _, err := s.linkSvc.UpdateLink(ctx, userID, qr.LinkID, domain.UpdateLinkInput{
			DestinationURL: &dest,
		}); err != nil {
			return nil, err
		}
	}

	if input.Title != nil {
		t := strings.TrimSpace(*input.Title)
		if len(t) > 200 {
			t = t[:200]
		}
		qr.Title = t
	}
	if input.FgColor != nil || input.BgColor != nil {
		fg := qr.FgColor
		bg := qr.BgColor
		if input.FgColor != nil {
			fg = *input.FgColor
		}
		if input.BgColor != nil {
			bg = *input.BgColor
		}
		validFg, validBg, err := validateQRColors(fg, bg)
		if err != nil {
			return nil, err
		}
		qr.FgColor = validFg
		qr.BgColor = validBg
	}
	if input.ModuleStyle != nil {
		qr.ModuleStyle = normalizeQRStyle(*input.ModuleStyle)
	}
	if input.IsArchived != nil {
		qr.IsArchived = *input.IsArchived
	}
	qr.UpdatedAt = s.now().UTC()

	if err := s.qrRepo.UpdateQRCode(ctx, qr); err != nil {
		return nil, err
	}
	return qr, nil
}

// DeleteQRCode removes a QR code record (the underlying short link remains intact).
func (s *QRService) DeleteQRCode(ctx context.Context, userID, workspaceID, qrID string) error {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot delete QR codes in this workspace.")
	}
	return s.qrRepo.DeleteQRCode(ctx, workspaceID, qrID)
}

// ProcessBulkCSV parses a CSV stream (max 500 rows) and creates short links through LinkService validation & quotas.
func (s *QRService) ProcessBulkCSV(ctx context.Context, userID, workspaceID, filename string, reader io.Reader, clientIP string) (*domain.BulkUploadJob, error) {
	wsSummary, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if wsSummary.Role == domain.WorkspaceRoleViewer {
		return nil, apperror.Forbidden(apperror.CodeForbidden, "Viewers cannot upload links in this workspace.")
	}

	csvReader := csv.NewReader(io.LimitReader(reader, maxBulkCSVBytes))
	csvReader.TrimLeadingSpace = true
	csvReader.FieldsPerRecord = -1

	header, err := csvReader.Read()
	if err != nil {
		return nil, apperror.BadRequest(apperror.CodeInvalidCSV, "CSV file is empty or unreadable.", "file")
	}

	colIdx := make(map[string]int, len(header))
	for i, h := range header {
		colIdx[strings.ToLower(strings.TrimSpace(h))] = i
	}
	if _, ok := colIdx["destination_url"]; !ok {
		return nil, apperror.BadRequest(apperror.CodeInvalidCSV, "CSV header must include a 'destination_url' column.", "file")
	}

	getCol := func(row []string, name string) string {
		idx, ok := colIdx[name]
		if !ok || idx >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[idx])
	}

	now := s.now().UTC()
	job := &domain.BulkUploadJob{
		ID:          uuid.NewString(),
		WorkspaceID: workspaceID,
		UserID:      userID,
		Filename:    strings.TrimSpace(filename),
		Status:      "completed",
		Errors:      make([]domain.BulkRowError, 0),
		CreatedAt:   now,
	}
	if job.Filename == "" {
		job.Filename = "bulk-upload.csv"
	}

	rowNum := 1
	uid := userID
	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			job.FailedRows++
			job.Errors = append(job.Errors, domain.BulkRowError{
				Row:     rowNum + 1,
				Code:    apperror.CodeInternalError,
				Message: "Bulk upload interrupted before remaining rows could be processed.",
			})
			break
		}
		rec, rErr := csvReader.Read()
		if errors.Is(rErr, io.EOF) {
			break
		}
		rowNum++
		if rErr != nil {
			job.TotalRows++
			job.FailedRows++
			job.Errors = append(job.Errors, domain.BulkRowError{
				Row:     rowNum,
				Code:    apperror.CodeInvalidCSV,
				Message: "Malformed CSV row.",
			})
			continue
		}
		if len(rec) == 0 || (len(rec) == 1 && strings.TrimSpace(rec[0]) == "") {
			continue
		}
		if job.TotalRows >= maxBulkCSVRows {
			job.FailedRows++
			job.Errors = append(job.Errors, domain.BulkRowError{
				Row:     rowNum,
				Code:    apperror.CodeInvalidCSV,
				Message: "Maximum of 500 rows per bulk upload exceeded.",
			})
			break
		}

		job.TotalRows++
		dest := getCol(rec, "destination_url")
		var tags []string
		if rawTags := getCol(rec, "tags"); rawTags != "" {
			for _, t := range strings.Split(rawTags, ";") {
				if clean := strings.TrimSpace(t); clean != "" {
					tags = append(tags, clean)
				}
			}
		}

		_, cErr := s.linkSvc.CreateLink(ctx, domain.CreateLinkInput{
			DestinationURL: dest,
			CustomSlug:     getCol(rec, "custom_slug"),
			WorkspaceID:    workspaceID,
			Title:          getCol(rec, "title"),
			Tags:           tags,
			UTM: domain.UTMParams{
				UTMSource:   getCol(rec, "utm_source"),
				UTMMedium:   getCol(rec, "utm_medium"),
				UTMCampaign: getCol(rec, "utm_campaign"),
				UTMTerm:     getCol(rec, "utm_term"),
			},
			OwnerID: &uid,
		}, clientIP)
		if cErr != nil {
			job.FailedRows++
			appErr := apperror.As(cErr)
			job.Errors = append(job.Errors, domain.BulkRowError{
				Row:     rowNum,
				Code:    appErr.Code,
				Message: appErr.Message,
			})
			continue
		}
		job.SucceededRows++
	}

	done := s.now().UTC()
	job.CompletedAt = &done
	if job.FailedRows > 0 && job.SucceededRows == 0 {
		job.Status = "failed"
	} else if job.FailedRows > 0 {
		job.Status = "partial"
	}
	// Always persist the job audit record even if the client disconnected mid-upload.
	saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer saveCancel()
	if err := s.qrRepo.CreateBulkJob(saveCtx, job); err != nil {
		return nil, err
	}
	return job, nil
}

// ListBulkJobs returns recent bulk upload jobs for a workspace.
func (s *QRService) ListBulkJobs(ctx context.Context, userID, workspaceID string) ([]domain.BulkUploadJob, error) {
	if _, err := s.tenancyRepo.GetWorkspaceForUser(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	return s.qrRepo.ListBulkJobsByWorkspace(ctx, workspaceID)
}
