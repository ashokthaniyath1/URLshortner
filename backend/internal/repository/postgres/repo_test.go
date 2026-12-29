package postgres

import (
	"testing"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

func TestClickBatchDeterministicOrderingAndDeletedLinkFiltering(t *testing.T) {
	idC := "cccccccc-cccc-cccc-cccc-cccccccccccc"
	idA := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	idB := "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	idDeleted := "dddddddd-dddd-dddd-dddd-dddddddddddd"

	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	events := []domain.ClickEvent{
		{LinkID: idC, ClickedAt: now, VisitorHash: "h1", ReferrerHost: "direct", CountryCode: "US", DeviceType: "desktop", Channel: ""},
		{LinkID: "not-a-uuid", ClickedAt: now, VisitorHash: "h2", ReferrerHost: "direct", CountryCode: "US", DeviceType: "desktop", Channel: domain.ChannelLinkClick},
		{LinkID: idDeleted, ClickedAt: now, VisitorHash: "h3", ReferrerHost: "t.co", CountryCode: "GB", DeviceType: "mobile", Channel: domain.ChannelQRScan},
		{LinkID: idA, ClickedAt: now, VisitorHash: "h4", ReferrerHost: "t.co", CountryCode: "IN", DeviceType: "mobile", Channel: domain.ChannelQRScan},
		{LinkID: idC, ClickedAt: now, VisitorHash: "h5", ReferrerHost: "direct", CountryCode: "US", DeviceType: "desktop", Channel: domain.ChannelLinkClick},
		{LinkID: idB, ClickedAt: now, VisitorHash: "h6", ReferrerHost: "direct", CountryCode: "US", DeviceType: "tablet", Channel: domain.ChannelLinkClick},
	}

	candidates := sortedValidLinkIDs(events)
	wantCandidates := []string{idA, idB, idC, idDeleted}
	if len(candidates) != len(wantCandidates) {
		t.Fatalf("expected %d candidates, got %v", len(wantCandidates), candidates)
	}
	for i := range wantCandidates {
		if candidates[i] != wantCandidates[i] {
			t.Fatalf("candidate[%d]: expected %s, got %s", i, wantCandidates[i], candidates[i])
		}
	}

	// Simulate idDeleted having been deleted before batch flush.
	existing := map[string]struct{}{
		idA: {},
		idB: {},
		idC: {},
	}
	payload := buildClickBatchPayload(events, existing)

	if len(payload.linkIDs) != 4 {
		t.Fatalf("expected 4 surviving events, got %d", len(payload.linkIDs))
	}
	if payload.channel[0] != domain.ChannelLinkClick {
		t.Fatalf("expected empty channel normalized to link_click, got %q", payload.channel[0])
	}

	wantUpdateIDs := []string{idA, idB, idC}
	wantDeltas := []int64{1, 1, 2}
	wantQRDeltas := []int64{1, 0, 0}
	if len(payload.updateIDs) != len(wantUpdateIDs) {
		t.Fatalf("expected %d update IDs, got %v", len(wantUpdateIDs), payload.updateIDs)
	}
	for i := range wantUpdateIDs {
		if payload.updateIDs[i] != wantUpdateIDs[i] ||
			payload.updateDeltas[i] != wantDeltas[i] ||
			payload.updateQRDeltas[i] != wantQRDeltas[i] {
			t.Fatalf("update[%d]: expected (%s, %d, qr=%d), got (%s, %d, qr=%d)",
				i, wantUpdateIDs[i], wantDeltas[i], wantQRDeltas[i],
				payload.updateIDs[i], payload.updateDeltas[i], payload.updateQRDeltas[i])
		}
	}

	// Verify daily rollup arrays are deterministically sorted by (link_id, date, channel)
	if len(payload.rollupLinkIDs) != 3 {
		t.Fatalf("expected 3 rollup rows, got %d", len(payload.rollupLinkIDs))
	}
	wantRollupLinks := []string{idA, idB, idC}
	wantRollupChannels := []string{domain.ChannelQRScan, domain.ChannelLinkClick, domain.ChannelLinkClick}
	wantRollupClicks := []int64{1, 1, 2}
	for i := range wantRollupLinks {
		if payload.rollupLinkIDs[i] != wantRollupLinks[i] ||
			payload.rollupDates[i] != "2026-12-29" ||
			payload.rollupChannels[i] != wantRollupChannels[i] ||
			payload.rollupClicks[i] != wantRollupClicks[i] {
			t.Fatalf("rollup[%d]: got (%s, %s, %s, %d)",
				i, payload.rollupLinkIDs[i], payload.rollupDates[i], payload.rollupChannels[i], payload.rollupClicks[i])
		}
	}
}
