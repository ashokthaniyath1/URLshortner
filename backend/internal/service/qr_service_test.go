package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/cache"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/repository/memory"
	"github.com/ashok/make-the-link-little/backend/internal/validator"
)

func setupQRTest(t *testing.T) (*QRService, *TenancyService, *LinkService, string, string) {
	t.Helper()
	repo := memory.New("https://relay.link")
	val := validator.New([]string{"relay.link"}, nil)
	linkSvc := NewLinkService(repo, repo, cache.NoopCache{}, val, nil).WithTenancy(repo)
	tenancySvc := NewTenancyService(repo, "edge.relay.link")
	qrSvc := NewQRService(repo, repo, linkSvc)

	userID := "usr_qr_1"
	ws, err := tenancySvc.EnsurePersonalWorkspace(context.Background(), userID, "qr@example.com")
	if err != nil {
		t.Fatalf("ensure workspace: %v", err)
	}
	return qrSvc, tenancySvc, linkSvc, userID, ws.Workspace.ID
}

func TestQRService_CreateUpdateAndQuotaEnforcement(t *testing.T) {
	qrSvc, _, _, userID, wsID := setupQRTest(t)
	ctx := context.Background()

	// Free plan allows 2 QR codes per month.
	qr1, err := qrSvc.CreateQRCode(ctx, userID, wsID, domain.CreateQRCodeInput{
		DestinationURL: "https://example.com/menu",
		Title:          "Table Menu",
		FgColor:        "#111111",
		ModuleStyle:    "rounded",
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create qr1: %v", err)
	}
	if qr1.ModuleStyle != domain.QRStyleRounded {
		t.Fatalf("expected rounded style, got %s", qr1.ModuleStyle)
	}

	// Dynamic destination update must change destination without changing short code.
	newDest := "https://example.com/summer-specials"
	updated, err := qrSvc.UpdateQRCode(ctx, userID, wsID, qr1.ID, domain.UpdateQRCodeInput{
		DestinationURL: &newDest,
	})
	if err != nil {
		t.Fatalf("update qr1 destination: %v", err)
	}
	if updated.ShortCode != qr1.ShortCode {
		t.Fatalf("short code changed on dynamic update: %s != %s", updated.ShortCode, qr1.ShortCode)
	}
	if updated.DestinationURL != newDest {
		t.Fatalf("expected destination %s, got %s", newDest, updated.DestinationURL)
	}

	// Second QR succeeds.
	if _, err := qrSvc.CreateQRCode(ctx, userID, wsID, domain.CreateQRCodeInput{
		DestinationURL: "https://example.com/promo",
	}, "127.0.0.1"); err != nil {
		t.Fatalf("create qr2: %v", err)
	}

	// Third QR must fail with 402 QUOTA_EXCEEDED.
	_, err = qrSvc.CreateQRCode(ctx, userID, wsID, domain.CreateQRCodeInput{
		DestinationURL: "https://example.com/third",
	}, "127.0.0.1")
	var appErr *apperror.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperror.CodeQuotaExceeded || appErr.HTTPStatus != 402 {
		t.Fatalf("expected 402 QUOTA_EXCEEDED, got %v", err)
	}
}

func TestQRService_ProcessBulkCSV_PartialErrors(t *testing.T) {
	qrSvc, _, linkSvc, userID, wsID := setupQRTest(t)
	ctx := context.Background()

	csvData := strings.Join([]string{
		"destination_url,custom_slug,title,utm_source,tags",
		"https://example.com/launch,launch-ok,Launch Page,newsletter,release;q4",
		"http://169.254.169.254/latest/meta-data,ssrf-bad,Bad SSRF,,",
		"https://example.com/docs,docs-ok,Docs,,docs",
	}, "\n")

	job, err := qrSvc.ProcessBulkCSV(ctx, userID, wsID, "campaign.csv", strings.NewReader(csvData), "127.0.0.1")
	if err != nil {
		t.Fatalf("process bulk csv: %v", err)
	}
	if job.TotalRows != 3 || job.SucceededRows != 2 || job.FailedRows != 1 {
		t.Fatalf("unexpected counts: total=%d ok=%d failed=%d", job.TotalRows, job.SucceededRows, job.FailedRows)
	}
	if job.Status != "partial" {
		t.Fatalf("expected status partial, got %s", job.Status)
	}
	if len(job.Errors) != 1 || job.Errors[0].Row != 3 || job.Errors[0].Code != apperror.CodeSSRFBlockedHost {
		t.Fatalf("unexpected row error: %+v", job.Errors)
	}

	listed, err := linkSvc.ListLinks(ctx, domain.LinkListFilter{OwnerID: &userID, Limit: 10})
	if err != nil || listed.Total != 2 {
		t.Fatalf("expected 2 created links, got total=%d err=%v", listed.Total, err)
	}
}

func TestQRService_ConcurrentQuotaEnforcement(t *testing.T) {
	qrSvc, _, _, userID, wsID := setupQRTest(t)
	ctx := context.Background()

	const workers = 10
	start := make(chan struct{})
	var wg sync.WaitGroup
	var okCount atomic.Int64
	var quotaCount atomic.Int64

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			<-start
			_, err := qrSvc.CreateQRCode(ctx, userID, wsID, domain.CreateQRCodeInput{
				DestinationURL: fmt.Sprintf("https://example.com/qr-%d", idx),
			}, "127.0.0.1")
			if err == nil {
				okCount.Add(1)
				return
			}
			if appErr := apperror.As(err); appErr != nil && appErr.Code == apperror.CodeQuotaExceeded {
				quotaCount.Add(1)
				return
			}
			t.Errorf("unexpected QR create error: %v", err)
		}(i)
	}

	close(start)
	wg.Wait()

	if got := okCount.Load(); got != 2 {
		t.Fatalf("expected exactly 2 QR codes created under free quota, got %d", got)
	}
	if got := quotaCount.Load(); got != workers-2 {
		t.Fatalf("expected %d QUOTA_EXCEEDED responses, got %d", workers-2, got)
	}
}

func TestQRService_ProcessBulkCSV_PersistsAuditJobOnContextCancel(t *testing.T) {
	qrSvc, _, _, userID, wsID := setupQRTest(t)

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	csvData := "destination_url,title\nhttps://example.com/a,A\nhttps://example.com/b,B\n"
	job, err := qrSvc.ProcessBulkCSV(canceledCtx, userID, wsID, "interrupted.csv", strings.NewReader(csvData), "127.0.0.1")
	if err != nil {
		t.Fatalf("expected interrupted bulk job record instead of hard error, got %v", err)
	}
	if job.Status != "failed" || job.FailedRows != 1 {
		t.Fatalf("expected failed interrupted job, got %+v", job)
	}

	jobs, err := qrSvc.ListBulkJobs(context.Background(), userID, wsID)
	if err != nil || len(jobs) != 1 || jobs[0].ID != job.ID {
		t.Fatalf("expected persisted bulk audit job in repository, got jobs=%+v err=%v", jobs, err)
	}
}
