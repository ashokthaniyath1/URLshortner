package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

func (r *Repository) CreateQRCode(ctx context.Context, qr *domain.QRCode) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO qr_codes (
			id, workspace_id, link_id, title, fg_color, bg_color, module_style, is_archived, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		qr.ID, qr.WorkspaceID, qr.LinkID, qr.Title, qr.FgColor, qr.BgColor, qr.ModuleStyle, qr.IsArchived, qr.CreatedAt, qr.UpdatedAt,
	)
	if err != nil {
		return apperror.Internal(fmt.Errorf("insert qr code: %w", err))
	}
	hydrated, err := r.GetQRCodeByID(ctx, qr.ID)
	if err != nil {
		return err
	}
	*qr = *hydrated
	return nil
}

func (r *Repository) GetQRCodeByID(ctx context.Context, id string) (*domain.QRCode, error) {
	const q = `
		SELECT q.id, q.workspace_id, q.link_id, l.short_code, l.domain_host, l.destination_url,
		       q.title, q.fg_color, q.bg_color, q.module_style, q.is_archived,
		       l.qr_scan_count,
		       q.created_at, q.updated_at
		FROM qr_codes q
		JOIN links l ON l.id = q.link_id
		WHERE q.id = $1`
	var qr domain.QRCode
	var domainHost string
	err := r.pool.QueryRow(ctx, q, id).Scan(
		&qr.ID, &qr.WorkspaceID, &qr.LinkID, &qr.ShortCode, &domainHost, &qr.DestinationURL,
		&qr.Title, &qr.FgColor, &qr.BgColor, &qr.ModuleStyle, &qr.IsArchived,
		&qr.ScanCount, &qr.CreatedAt, &qr.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return nil, apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
		}
		return nil, apperror.Internal(fmt.Errorf("get qr code: %w", err))
	}
	qr.ShortURL = r.formatShortURL(domainHost, qr.ShortCode)
	return &qr, nil
}

func (r *Repository) ListQRCodesByWorkspace(ctx context.Context, workspaceID string) ([]domain.QRCode, error) {
	const q = `
		SELECT q.id, q.workspace_id, q.link_id, l.short_code, l.domain_host, l.destination_url,
		       q.title, q.fg_color, q.bg_color, q.module_style, q.is_archived,
		       l.qr_scan_count,
		       q.created_at, q.updated_at
		FROM qr_codes q
		JOIN links l ON l.id = q.link_id
		WHERE q.workspace_id = $1
		ORDER BY q.created_at DESC`
	rows, err := r.pool.Query(ctx, q, workspaceID)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list qr codes: %w", err))
	}
	defer rows.Close()

	out := make([]domain.QRCode, 0)
	for rows.Next() {
		var qr domain.QRCode
		var domainHost string
		if err := rows.Scan(
			&qr.ID, &qr.WorkspaceID, &qr.LinkID, &qr.ShortCode, &domainHost, &qr.DestinationURL,
			&qr.Title, &qr.FgColor, &qr.BgColor, &qr.ModuleStyle, &qr.IsArchived,
			&qr.ScanCount, &qr.CreatedAt, &qr.UpdatedAt,
		); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan qr code: %w", err))
		}
		qr.ShortURL = r.formatShortURL(domainHost, qr.ShortCode)
		out = append(out, qr)
	}
	if err := rows.Err(); err != nil {
		return nil, apperror.Internal(fmt.Errorf("iterate qr codes: %w", err))
	}
	return out, nil
}

func (r *Repository) UpdateQRCode(ctx context.Context, qr *domain.QRCode) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE qr_codes
		SET title = $2, fg_color = $3, bg_color = $4, module_style = $5, is_archived = $6, updated_at = $7
		WHERE id = $1`,
		qr.ID, qr.Title, qr.FgColor, qr.BgColor, qr.ModuleStyle, qr.IsArchived, qr.UpdatedAt,
	)
	if err != nil {
		return apperror.Internal(fmt.Errorf("update qr code: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
	}
	hydrated, err := r.GetQRCodeByID(ctx, qr.ID)
	if err != nil {
		return err
	}
	*qr = *hydrated
	return nil
}

func (r *Repository) DeleteQRCode(ctx context.Context, workspaceID, qrID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM qr_codes WHERE id = $1 AND workspace_id = $2`, qrID, workspaceID)
	if err != nil {
		return apperror.Internal(fmt.Errorf("delete qr code: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
	}
	return nil
}

func (r *Repository) CreateBulkJob(ctx context.Context, job *domain.BulkUploadJob) error {
	errs := job.Errors
	if errs == nil {
		errs = []domain.BulkRowError{}
	}
	raw, err := json.Marshal(errs)
	if err != nil {
		return apperror.Internal(fmt.Errorf("marshal bulk errors: %w", err))
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO bulk_upload_jobs (
			id, workspace_id, user_id, filename, status,
			total_rows, succeeded_rows, failed_rows, errors_json, created_at, completed_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		job.ID, job.WorkspaceID, job.UserID, job.Filename, job.Status,
		job.TotalRows, job.SucceededRows, job.FailedRows, raw, job.CreatedAt, job.CompletedAt,
	)
	if err != nil {
		return apperror.Internal(fmt.Errorf("insert bulk upload job: %w", err))
	}
	return nil
}

func (r *Repository) ListBulkJobsByWorkspace(ctx context.Context, workspaceID string) ([]domain.BulkUploadJob, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, workspace_id, user_id, filename, status,
		       total_rows, succeeded_rows, failed_rows, errors_json, created_at, completed_at
		FROM bulk_upload_jobs
		WHERE workspace_id = $1
		ORDER BY created_at DESC
		LIMIT 25`, workspaceID)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("list bulk upload jobs: %w", err))
	}
	defer rows.Close()

	out := make([]domain.BulkUploadJob, 0)
	for rows.Next() {
		var job domain.BulkUploadJob
		var raw []byte
		if err := rows.Scan(
			&job.ID, &job.WorkspaceID, &job.UserID, &job.Filename, &job.Status,
			&job.TotalRows, &job.SucceededRows, &job.FailedRows, &raw, &job.CreatedAt, &job.CompletedAt,
		); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan bulk upload job: %w", err))
		}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &job.Errors)
		}
		if job.Errors == nil {
			job.Errors = []domain.BulkRowError{}
		}
		out = append(out, job)
	}
	if err := rows.Err(); err != nil {
		return nil, apperror.Internal(fmt.Errorf("iterate bulk upload jobs: %w", err))
	}
	return out, nil
}
