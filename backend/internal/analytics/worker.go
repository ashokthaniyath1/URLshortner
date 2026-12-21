package analytics

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
)

// Tracker collects click events on a bounded non-blocking channel and flushes them in batches.
type Tracker struct {
	ch            chan domain.ClickEvent
	repo          repository.AnalyticsRepository
	salt          string
	batchSize     int
	flushInterval time.Duration
	metrics       *observability.Metrics
	logger        *slog.Logger

	startOnce sync.Once
	stopOnce  sync.Once
	done      chan struct{}
}

// NewTracker constructs a non-blocking analytics Tracker.
func NewTracker(
	repo repository.AnalyticsRepository,
	salt string,
	bufferSize, batchSize int,
	flushInterval time.Duration,
	metrics *observability.Metrics,
	logger *slog.Logger,
) *Tracker {
	if bufferSize <= 0 {
		bufferSize = 4096
	}
	if batchSize <= 0 {
		batchSize = 100
	}
	if flushInterval <= 0 {
		flushInterval = time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Tracker{
		ch:            make(chan domain.ClickEvent, bufferSize),
		repo:          repo,
		salt:          salt,
		batchSize:     batchSize,
		flushInterval: flushInterval,
		metrics:       metrics,
		logger:        logger,
		done:          make(chan struct{}),
	}
}

// Start launches the background batch flush worker once.
func (t *Tracker) Start() {
	t.startOnce.Do(func() {
		go t.run()
	})
}

// Enqueue records a click event WITHOUT EVER blocking the caller (redirect hot path).
// If the bounded buffer is saturated, the event is dropped and counted in metrics.
func (t *Tracker) Enqueue(linkID, clientIP, userAgent, referer, countryCode string, now time.Time) bool {
	return t.EnqueueWithChannel(linkID, clientIP, userAgent, referer, countryCode, domain.ChannelLinkClick, now)
}

// EnqueueWithChannel records a click or QR scan event WITHOUT EVER blocking the redirect hot path.
func (t *Tracker) EnqueueWithChannel(linkID, clientIP, userAgent, referer, countryCode, channel string, now time.Time) bool {
	if channel != domain.ChannelQRScan {
		channel = domain.ChannelLinkClick
	}
	evt := domain.ClickEvent{
		LinkID:       linkID,
		ClickedAt:    now.UTC(),
		VisitorHash:  HashVisitor(clientIP, userAgent, t.salt, now),
		ReferrerHost: ExtractReferrerHost(referer),
		CountryCode:  NormalizeCountry(countryCode),
		DeviceType:   ParseDeviceType(userAgent),
		Channel:      channel,
	}
	select {
	case t.ch <- evt:
		if t.metrics != nil {
			t.metrics.IncAnalyticsEnqueued()
		}
		return true
	default:
		if t.metrics != nil {
			t.metrics.IncAnalyticsDropped()
		}
		return false
	}
}

// Shutdown closes the input channel and waits for the worker to drain all queued events
// until ctx expires.
func (t *Tracker) Shutdown(ctx context.Context) error {
	t.stopOnce.Do(func() {
		close(t.ch)
	})
	select {
	case <-t.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *Tracker) run() {
	defer close(t.done)

	ticker := time.NewTicker(t.flushInterval)
	defer ticker.Stop()

	batch := make([]domain.ClickEvent, 0, t.batchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		toSend := make([]domain.ClickEvent, len(batch))
		copy(toSend, batch)
		batch = batch[:0]

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := t.repo.RecordClicksBatch(ctx, toSend); err != nil {
			t.logger.Error("failed to flush click analytics batch", "count", len(toSend), "error", err)
			return
		}
		if t.metrics != nil {
			t.metrics.AddAnalyticsFlushed(int64(len(toSend)))
		}
	}

	for {
		select {
		case evt, ok := <-t.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, evt)
			if len(batch) >= t.batchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// HashVisitor computes a privacy-preserving daily-rotated HMAC-SHA256 visitor fingerprint.
func HashVisitor(ip, userAgent, salt string, now time.Time) string {
	mac := hmac.New(sha256.New, []byte(salt))
	mac.Write([]byte(ip))
	mac.Write([]byte("|"))
	mac.Write([]byte(userAgent))
	mac.Write([]byte("|"))
	mac.Write([]byte(now.UTC().Format("2006-01-02")))
	return hex.EncodeToString(mac.Sum(nil))
}

// ExtractReferrerHost extracts a normalized lowercase host or returns "direct".
func ExtractReferrerHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "direct"
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Hostname() == "" {
		return "direct"
	}
	h := strings.ToLower(u.Hostname())
	if len(h) > 255 {
		h = h[:255]
	}
	return h
}

// ParseDeviceType performs lightweight user-agent classification without external dependencies.
func ParseDeviceType(ua string) string {
	lower := strings.ToLower(ua)
	if strings.Contains(lower, "bot") || strings.Contains(lower, "crawler") || strings.Contains(lower, "spider") {
		return "bot"
	}
	if strings.Contains(lower, "ipad") || strings.Contains(lower, "tablet") {
		return "tablet"
	}
	if strings.Contains(lower, "mobile") || strings.Contains(lower, "android") || strings.Contains(lower, "iphone") {
		return "mobile"
	}
	return "desktop"
}

// NormalizeCountry validates an ISO-3166-1 alpha-2 country code header (e.g. CF-IPCountry).
func NormalizeCountry(raw string) string {
	c := strings.ToUpper(strings.TrimSpace(raw))
	if len(c) != 2 {
		return "XX"
	}
	for i := 0; i < 2; i++ {
		if c[i] < 'A' || c[i] > 'Z' {
			return "XX"
		}
	}
	return c
}
