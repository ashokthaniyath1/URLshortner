package memory

import (
	"context"
	"sort"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

type qrStore struct {
	qrByID   map[string]*domain.QRCode
	bulkJobs map[string]*domain.BulkUploadJob
}

func newQRStore() *qrStore {
	return &qrStore{
		qrByID:   make(map[string]*domain.QRCode),
		bulkJobs: make(map[string]*domain.BulkUploadJob),
	}
}

func (r *Repository) ensureQR() *qrStore {
	if r.qr == nil {
		r.qr = newQRStore()
	}
	return r.qr
}

func (r *Repository) hydrateQR(qr *domain.QRCode) domain.QRCode {
	cp := *qr
	if l, ok := r.byID[qr.LinkID]; ok {
		cp.ShortCode = l.ShortCode
		cp.ShortURL = r.formatShortURL(l.DomainHost, l.ShortCode)
		cp.DestinationURL = l.DestinationURL
	}
	var scans int64
	for _, ev := range r.events[qr.LinkID] {
		if ev.Channel == domain.ChannelQRScan {
			scans++
		}
	}
	cp.ScanCount = scans
	return cp
}

func (r *Repository) CreateQRCode(_ context.Context, qr *domain.QRCode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensureQR()
	cp := *qr
	s.qrByID[cp.ID] = &cp
	hydrated := r.hydrateQR(&cp)
	*qr = hydrated
	return nil
}

func (r *Repository) GetQRCodeByID(_ context.Context, id string) (*domain.QRCode, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.qr == nil {
		return nil, apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
	}
	qr, ok := r.qr.qrByID[id]
	if !ok {
		return nil, apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
	}
	hydrated := r.hydrateQR(qr)
	return &hydrated, nil
}

func (r *Repository) ListQRCodesByWorkspace(_ context.Context, workspaceID string) ([]domain.QRCode, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.qr == nil {
		return []domain.QRCode{}, nil
	}
	out := make([]domain.QRCode, 0)
	for _, qr := range r.qr.qrByID {
		if qr.WorkspaceID == workspaceID {
			out = append(out, r.hydrateQR(qr))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (r *Repository) UpdateQRCode(_ context.Context, qr *domain.QRCode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensureQR()
	if _, ok := s.qrByID[qr.ID]; !ok {
		return apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
	}
	cp := *qr
	s.qrByID[cp.ID] = &cp
	hydrated := r.hydrateQR(&cp)
	*qr = hydrated
	return nil
}

func (r *Repository) DeleteQRCode(_ context.Context, workspaceID, qrID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.qr == nil {
		return apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
	}
	qr, ok := r.qr.qrByID[qrID]
	if !ok || qr.WorkspaceID != workspaceID {
		return apperror.NotFound(apperror.CodeQRCodeNotFound, "QR code not found.")
	}
	delete(r.qr.qrByID, qrID)
	return nil
}

func (r *Repository) CreateBulkJob(_ context.Context, job *domain.BulkUploadJob) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensureQR()
	cp := *job
	if len(job.Errors) > 0 {
		cp.Errors = append([]domain.BulkRowError(nil), job.Errors...)
	} else {
		cp.Errors = []domain.BulkRowError{}
	}
	s.bulkJobs[cp.ID] = &cp
	return nil
}

func (r *Repository) ListBulkJobsByWorkspace(_ context.Context, workspaceID string) ([]domain.BulkUploadJob, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.qr == nil {
		return []domain.BulkUploadJob{}, nil
	}
	out := make([]domain.BulkUploadJob, 0)
	for _, job := range r.qr.bulkJobs {
		if job.WorkspaceID == workspaceID {
			cp := *job
			cp.Errors = append([]domain.BulkRowError(nil), job.Errors...)
			out = append(out, cp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}
