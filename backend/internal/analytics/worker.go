package analytics

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/domain"
	"github.com/ashok/make-the-link-little/backend/internal/observability"
	"github.com/ashok/make-the-link-little/backend/internal/repository"
)

const (
	defaultMaxFlushAttempts = 5
	defaultRetryBackoff     = 100 * time.Millisecond
	defaultMaxRetryBackoff  = 5 * time.Second
	defaultPersistTimeout   = 5 * time.Second
)

// ErrPendingBufferOverflow is reported when the bounded in-memory pending retry queue reaches
// capacity during an extended persistence outage and the oldest unpersisted batch is evicted.
var ErrPendingBufferOverflow = errors.New("analytics pending retry buffer capacity exceeded")

// FailureReason classifies why an unpersisted batch was routed to the explicit failure handler.
type FailureReason string

const (
	FailureReasonRetriesExhausted FailureReason = "retries_exhausted"
	FailureReasonBufferOverflow   FailureReason = "buffer_overflow"
	FailureReasonShutdownTimeout  FailureReason = "shutdown_timeout"
)

// FailureHandler defines the explicit policy for batches that cannot be persisted after retries,
// are evicted due to bounded memory protection, or remain unpersisted when shutdown times out.
type FailureHandler func(events []domain.ClickEvent, reason FailureReason, err error)

type pendingBatch struct {
	events      []domain.ClickEvent
	attempts    int
	nextRetryAt time.Time
	lastErr     error
}

// Tracker collects click events on a bounded non-blocking channel and persists them in batches.
// Failed batches are retained in a bounded in-memory retry queue with jittered exponential backoff
// until persistence succeeds, retries are exhausted, or the bounded memory ceiling forces eviction.
type Tracker struct {
	ch               chan domain.ClickEvent
	repo             repository.AnalyticsRepository
	salt             string
	batchSize        int
	flushInterval    time.Duration
	maxFlushAttempts int
	retryBackoff     time.Duration
	maxRetryBackoff  time.Duration
	maxPendingEvents int
	onFailure        FailureHandler
	metrics          *observability.Metrics
	logger           *slog.Logger

	mu           sync.RWMutex
	closed       bool
	shutdownCtx  context.Context
	shutdownErr  error
	runCtx       context.Context
	runCancel    context.CancelFunc
	pendingCount atomic.Int64
	started      atomic.Bool
	startOnce    sync.Once
	stopOnce     sync.Once
	done         chan struct{}
}

// NewTracker constructs a non-blocking analytics Tracker with bounded retries and memory limits.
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
	maxPending := bufferSize * 2
	if minCap := batchSize * 4; maxPending < minCap {
		maxPending = minCap
	}
	runCtx, runCancel := context.WithCancel(context.Background())
	t := &Tracker{
		ch:               make(chan domain.ClickEvent, bufferSize),
		repo:             repo,
		salt:             salt,
		batchSize:        batchSize,
		flushInterval:    flushInterval,
		maxFlushAttempts: defaultMaxFlushAttempts,
		retryBackoff:     defaultRetryBackoff,
		maxRetryBackoff:  defaultMaxRetryBackoff,
		maxPendingEvents: maxPending,
		metrics:          metrics,
		logger:           logger,
		runCtx:           runCtx,
		runCancel:        runCancel,
		done:             make(chan struct{}),
	}
	t.onFailure = t.defaultFailureHandler
	return t
}

// WithRetryPolicy overrides max persistence attempts, base backoff, and max backoff cap.
func (t *Tracker) WithRetryPolicy(maxAttempts int, baseBackoff time.Duration) *Tracker {
	if maxAttempts > 0 {
		t.maxFlushAttempts = maxAttempts
	}
	if baseBackoff >= 0 {
		t.retryBackoff = baseBackoff
	}
	return t
}

// WithMaxRetryBackoff caps the exponential retry backoff delay.
func (t *Tracker) WithMaxRetryBackoff(maxBackoff time.Duration) *Tracker {
	if maxBackoff >= 0 {
		t.maxRetryBackoff = maxBackoff
	}
	return t
}

// WithMaxPendingEvents sets the hard upper bound on unpersisted events retained in the retry queue.
func (t *Tracker) WithMaxPendingEvents(maxEvents int) *Tracker {
	if maxEvents > 0 {
		t.maxPendingEvents = maxEvents
	}
	return t
}

// WithFailureHandler configures the explicit dead-letter/eviction policy for unpersisted batches.
func (t *Tracker) WithFailureHandler(fn FailureHandler) *Tracker {
	if fn != nil {
		t.onFailure = fn
	}
	return t
}

// Start launches the background batch flush worker once.
func (t *Tracker) Start() {
	t.startOnce.Do(func() {
		t.started.Store(true)
		go t.run()
	})
}

// Enqueue records a click event WITHOUT EVER blocking the caller (redirect hot path).
// If the bounded buffer is saturated or shutting down, the event is dropped and counted in metrics.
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

	t.mu.RLock()
	if t.closed {
		t.mu.RUnlock()
		if t.metrics != nil {
			t.metrics.IncAnalyticsDropped()
		}
		return false
	}
	var enqueued bool
	select {
	case t.ch <- evt:
		enqueued = true
	default:
		enqueued = false
	}
	depth := int64(len(t.ch)) + t.pendingCount.Load()
	t.mu.RUnlock()

	if t.metrics != nil {
		t.metrics.SetAnalyticsQueueDepth(depth)
		if enqueued {
			t.metrics.IncAnalyticsEnqueued()
		} else {
			t.metrics.IncAnalyticsDropped()
		}
	}
	return enqueued
}

// Shutdown closes intake without racing concurrent Enqueue callers and drains all queued and
// pending retry batches until ctx expires. Returns a non-nil error if any events could not be
// persisted before shutdown completed (never loses events silently).
func (t *Tracker) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	t.stopOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		t.shutdownCtx = ctx
		close(t.ch)
		t.mu.Unlock()
	})

	if !t.started.Load() {
		defer t.runCancel()
		return t.drainWithoutWorker(ctx)
	}

	// Cancel in-flight persistence calls if the shutdown deadline expires while draining.
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			t.runCancel()
		case <-stopWatch:
		}
	}()
	defer close(stopWatch)

	select {
	case <-t.done:
		t.runCancel()
		return t.shutdownErr
	case <-ctx.Done():
		t.runCancel()
		// Wait briefly for the worker to observe cancellation and report unpersisted events cleanly.
		select {
		case <-t.done:
			if t.shutdownErr != nil {
				return t.shutdownErr
			}
		case <-time.After(100 * time.Millisecond):
		}
		return fmt.Errorf("analytics shutdown deadline exceeded with %d buffered/pending events: %w",
			int64(len(t.ch))+t.pendingCount.Load(), ctx.Err())
	}
}

func (t *Tracker) drainWithoutWorker(ctx context.Context) error {
	var staged []domain.ClickEvent
	for evt := range t.ch {
		staged = append(staged, evt)
	}
	if len(staged) == 0 {
		return nil
	}
	var pending []*pendingBatch
	for len(staged) > 0 {
		n := t.batchSize
		if n > len(staged) {
			n = len(staged)
		}
		chunk := make([]domain.ClickEvent, n)
		copy(chunk, staged[:n])
		staged = staged[n:]
		pending = append(pending, &pendingBatch{events: chunk})
	}
	t.pendingCount.Store(int64(countPendingEvents(pending)))
	t.updateQueueDepth(0)
	return t.drainPendingOnShutdown(ctx, pending)
}

func (t *Tracker) run() {
	defer close(t.done)

	ticker := time.NewTicker(t.flushInterval)
	defer ticker.Stop()

	retryTimer := time.NewTimer(time.Hour)
	if !retryTimer.Stop() {
		select {
		case <-retryTimer.C:
		default:
		}
	}
	defer retryTimer.Stop()

	batch := make([]domain.ClickEvent, 0, t.batchSize)
	pending := make([]*pendingBatch, 0)

	syncMetrics := func() {
		t.pendingCount.Store(int64(countPendingEvents(pending) + len(batch)))
		t.updateQueueDepth(0)
	}

	stageBatch := func() {
		if len(batch) == 0 {
			return
		}
		events := make([]domain.ClickEvent, len(batch))
		copy(events, batch)
		batch = batch[:0]

		pending = t.appendPendingBounded(pending, &pendingBatch{events: events})
		syncMetrics()
	}

	armRetryTimer := func() {
		if !retryTimer.Stop() {
			select {
			case <-retryTimer.C:
			default:
			}
		}
		if len(pending) == 0 {
			return
		}
		delay := time.Until(pending[0].nextRetryAt)
		if delay < 0 {
			delay = 0
		}
		retryTimer.Reset(delay)
	}

	flushReady := func() {
		now := time.Now()
		for len(pending) > 0 {
			head := pending[0]
			if !head.nextRetryAt.IsZero() && now.Before(head.nextRetryAt) {
				break
			}
			// Keep head in pending until RecordClicksBatch confirms persistence!
			pCtx, cancel := context.WithTimeout(t.runCtx, defaultPersistTimeout)
			err := t.repo.RecordClicksBatch(pCtx, head.events)
			cancel()
			if err == nil {
				flushed := int64(len(head.events))
				pending = pending[1:]
				if t.metrics != nil {
					t.metrics.AddAnalyticsFlushed(flushed)
				}
				syncMetrics()
				now = time.Now()
				continue
			}
			if t.runCtx.Err() != nil {
				// Shutdown deadline fired while this batch was in-flight; retain it in pending
				// so the shutdown path reports all remaining unpersisted events explicitly.
				syncMetrics()
				break
			}

			head.attempts++
			head.lastErr = err
			if head.attempts >= t.maxFlushAttempts {
				failed := head.events
				pending = pending[1:]
				t.handleDeadLetter(failed, FailureReasonRetriesExhausted, head.attempts, err)
				syncMetrics()
				now = time.Now()
				continue
			}

			if t.metrics != nil {
				t.metrics.IncAnalyticsRetry()
			}
			backoff := t.computeJitteredBackoff(head.attempts)
			head.nextRetryAt = time.Now().Add(backoff)
			t.logger.Warn("retaining failed click analytics batch for retry",
				"attempt", head.attempts,
				"max_attempts", t.maxFlushAttempts,
				"count", len(head.events),
				"backoff_ms", backoff.Milliseconds(),
				"pending_events", countPendingEvents(pending),
				"error", err,
			)
			syncMetrics()
			break
		}
		armRetryTimer()
	}

	for {
		select {
		case evt, ok := <-t.ch:
			if !ok {
				stageBatch()
				t.mu.RLock()
				sCtx := t.shutdownCtx
				t.mu.RUnlock()
				if sCtx == nil {
					sCtx = context.Background()
				}
				err := t.drainPendingOnShutdown(sCtx, pending)
				if err != nil {
					t.shutdownErr = err
				}
				t.pendingCount.Store(0)
				t.updateQueueDepth(0)
				return
			}
			batch = append(batch, evt)
			syncMetrics()
			if len(batch) >= t.batchSize {
				stageBatch()
				flushReady()
			}
		case <-ticker.C:
			stageBatch()
			flushReady()
		case <-retryTimer.C:
			flushReady()
		}
	}
}

func (t *Tracker) drainPendingOnShutdown(ctx context.Context, pending []*pendingBatch) error {
	var (
		lostEvents int64
		lastErr    error
	)

	for len(pending) > 0 {
		head := pending[0]
		if !head.nextRetryAt.IsZero() {
			wait := time.Until(head.nextRetryAt)
			if wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					rem := flattenPending(pending)
					lostEvents += int64(len(rem))
					lastErr = ctx.Err()
					t.handleShutdownTimeout(rem, ctx.Err())
					t.pendingCount.Store(0)
					t.updateQueueDepth(0)
					return fmt.Errorf("analytics shutdown timed out with %d unpersisted events: %w", lostEvents, lastErr)
				}
			}
		}

		if ctxErr := ctx.Err(); ctxErr != nil {
			rem := flattenPending(pending)
			lostEvents += int64(len(rem))
			lastErr = ctxErr
			t.handleShutdownTimeout(rem, ctxErr)
			t.pendingCount.Store(0)
			t.updateQueueDepth(0)
			return fmt.Errorf("analytics shutdown cancelled with %d unpersisted events: %w", lostEvents, lastErr)
		}

		attemptCtx, cancel := context.WithTimeout(ctx, defaultPersistTimeout)
		err := t.repo.RecordClicksBatch(attemptCtx, head.events)
		cancel()
		if err == nil {
			flushed := int64(len(head.events))
			pending = pending[1:]
			if t.metrics != nil {
				t.metrics.AddAnalyticsFlushed(flushed)
			}
			t.pendingCount.Store(int64(countPendingEvents(pending)))
			t.updateQueueDepth(0)
			continue
		}

		if ctxErr := ctx.Err(); ctxErr != nil {
			rem := flattenPending(pending)
			lostEvents += int64(len(rem))
			t.handleShutdownTimeout(rem, ctxErr)
			t.pendingCount.Store(0)
			t.updateQueueDepth(0)
			return fmt.Errorf("analytics shutdown interrupted with %d unpersisted events: %w", lostEvents, ctxErr)
		}

		head.attempts++
		head.lastErr = err
		lastErr = err
		if head.attempts >= t.maxFlushAttempts {
			failed := head.events
			pending = pending[1:]
			lostEvents += int64(len(failed))
			t.handleDeadLetter(failed, FailureReasonRetriesExhausted, head.attempts, err)
			t.pendingCount.Store(int64(countPendingEvents(pending)))
			t.updateQueueDepth(0)
			continue
		}

		if t.metrics != nil {
			t.metrics.IncAnalyticsRetry()
		}
		backoff := t.computeJitteredBackoff(head.attempts)
		head.nextRetryAt = time.Now().Add(backoff)
		t.logger.Warn("retrying pending analytics batch during shutdown",
			"attempt", head.attempts,
			"max_attempts", t.maxFlushAttempts,
			"count", len(head.events),
			"backoff_ms", backoff.Milliseconds(),
			"error", err,
		)
	}

	if lostEvents > 0 {
		return fmt.Errorf("analytics shutdown finished with %d unpersisted events after exhausting retries: %w", lostEvents, lastErr)
	}
	return nil
}

func (t *Tracker) appendPendingBounded(pending []*pendingBatch, next *pendingBatch) []*pendingBatch {
	pending = append(pending, next)
	total := countPendingEvents(pending)
	for total > t.maxPendingEvents && len(pending) > 1 {
		evicted := pending[0]
		pending = pending[1:]
		total -= len(evicted.events)
		if t.metrics != nil {
			t.metrics.AddAnalyticsDropped(int64(len(evicted.events)))
			t.metrics.AddAnalyticsFailedEvents(int64(len(evicted.events)))
		}
		t.invokeFailureHandler(evicted.events, FailureReasonBufferOverflow, ErrPendingBufferOverflow)
	}
	return pending
}

func (t *Tracker) handleDeadLetter(events []domain.ClickEvent, reason FailureReason, attempts int, err error) {
	if t.metrics != nil {
		t.metrics.IncAnalyticsFlushError()
		t.metrics.AddAnalyticsFailedEvents(int64(len(events)))
	}
	t.logger.Error("analytics batch exceeded retry policy; routing to failure handler",
		"reason", string(reason),
		"attempts", attempts,
		"count", len(events),
		"error", err,
	)
	t.invokeFailureHandler(events, reason, err)
}

func (t *Tracker) handleShutdownTimeout(events []domain.ClickEvent, err error) {
	if len(events) == 0 {
		return
	}
	if t.metrics != nil {
		t.metrics.IncAnalyticsFlushError()
		t.metrics.AddAnalyticsFailedEvents(int64(len(events)))
	}
	t.logger.Error("analytics shutdown deadline expired with unpersisted events",
		"reason", string(FailureReasonShutdownTimeout),
		"count", len(events),
		"error", err,
	)
	t.invokeFailureHandler(events, FailureReasonShutdownTimeout, err)
}

func (t *Tracker) invokeFailureHandler(events []domain.ClickEvent, reason FailureReason, err error) {
	if t.onFailure == nil || len(events) == 0 {
		return
	}
	cp := make([]domain.ClickEvent, len(events))
	copy(cp, events)
	t.onFailure(cp, reason, err)
}

func (t *Tracker) defaultFailureHandler(events []domain.ClickEvent, reason FailureReason, err error) {
	firstLinkID := ""
	if len(events) > 0 {
		firstLinkID = events[0].LinkID
	}
	t.logger.Error("analytics dead-letter policy triggered",
		"reason", string(reason),
		"dropped_events", len(events),
		"sample_link_id", firstLinkID,
		"error", err,
	)
}

// computeJitteredBackoff computes equal-jitter exponential backoff:
// delay = [cap/2, cap], where cap = min(maxRetryBackoff, retryBackoff * 2^(attempt-1)).
func (t *Tracker) computeJitteredBackoff(attempt int) time.Duration {
	if t.retryBackoff <= 0 {
		return 0
	}
	shift := attempt - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 10 {
		shift = 10
	}
	delay := t.retryBackoff * time.Duration(1<<shift)
	if t.maxRetryBackoff > 0 && delay > t.maxRetryBackoff {
		delay = t.maxRetryBackoff
	}
	half := delay / 2
	if half <= 0 {
		return delay
	}
	return half + time.Duration(rand.Int64N(int64(half)+1))
}

func (t *Tracker) updateQueueDepth(extra int64) {
	if t.metrics != nil {
		t.metrics.SetAnalyticsQueueDepth(int64(len(t.ch)) + t.pendingCount.Load() + extra)
	}
}

func countPendingEvents(pending []*pendingBatch) int {
	total := 0
	for _, b := range pending {
		total += len(b.events)
	}
	return total
}

func flattenPending(pending []*pendingBatch) []domain.ClickEvent {
	total := countPendingEvents(pending)
	out := make([]domain.ClickEvent, 0, total)
	for _, b := range pending {
		out = append(out, b.events...)
	}
	return out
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
