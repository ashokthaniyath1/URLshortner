package memory

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

func (r *Repository) GetWorkspaceAnalytics(
	_ context.Context,
	ownerID, workspaceID, linkID, channel string,
	days int,
	now time.Time,
) (*domain.WorkspaceAnalytics, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if days < 1 || days > 90 {
		days = 14
	}
	chFilter := strings.ToLower(strings.TrimSpace(channel))
	if chFilter != domain.ChannelLinkClick && chFilter != domain.ChannelQRScan {
		chFilter = "all"
	}

	since := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -(days - 1))
	prevSince := since.AddDate(0, 0, -days)

	res := &domain.WorkspaceAnalytics{
		Days:         days,
		Channel:      chFilter,
		Daily:        make([]domain.DailyClickStat, 0, days),
		PrevDaily:    make([]domain.DailyClickStat, 0, days),
		TopReferrers: make([]domain.BreakdownItem, 0),
		TopCountries: make([]domain.BreakdownItem, 0),
		Devices:      make([]domain.BreakdownItem, 0),
		RecentEvents: make([]domain.RecentClickEvent, 0, 15),
	}

	uniqueAll := make(map[string]struct{})
	dailyClicks := make(map[string]int64)
	dailyUniques := make(map[string]map[string]struct{})
	prevDailyClicks := make(map[string]int64)
	refCounts := make(map[string]int64)
	countryCounts := make(map[string]int64)
	deviceCounts := make(map[string]int64)

	recent := make([]domain.RecentClickEvent, 0, 15)

	for id, l := range r.byID {
		if linkID != "" && id != linkID {
			continue
		}
		if ownerID != "" && (l.OwnerID == nil || *l.OwnerID != ownerID) {
			continue
		}
		if workspaceID != "" && (l.WorkspaceID == nil || *l.WorkspaceID != workspaceID) {
			continue
		}

		for _, ev := range r.events[id] {
			evCh := ev.Channel
			if evCh == "" {
				evCh = domain.ChannelLinkClick
			}
			ts := ev.ClickedAt.UTC()
			if ts.Before(prevSince) {
				continue
			}

			if ts.Before(since) {
				if chFilter == "all" || evCh == chFilter {
					res.PrevTotalClicks++
					dayKey := ts.Format("2006-01-02")
					prevDailyClicks[dayKey]++
				}
				continue
			}

			if evCh == domain.ChannelQRScan {
				res.QRScans++
			} else {
				res.LinkClicks++
			}
			if chFilter != "all" && evCh != chFilter {
				continue
			}

			res.TotalClicks++
			uniqueAll[ev.VisitorHash] = struct{}{}
			dayKey := ts.Format("2006-01-02")
			dailyClicks[dayKey]++
			if dailyUniques[dayKey] == nil {
				dailyUniques[dayKey] = make(map[string]struct{})
			}
			dailyUniques[dayKey][ev.VisitorHash] = struct{}{}
			refCounts[ev.ReferrerHost]++
			countryCounts[ev.CountryCode]++
			deviceCounts[ev.DeviceType]++

			recent = append(recent, domain.RecentClickEvent{
				ClickedAt:    ts,
				LinkID:       id,
				ShortCode:    l.ShortCode,
				Channel:      evCh,
				DeviceType:   ev.DeviceType,
				ReferrerHost: ev.ReferrerHost,
				CountryCode:  ev.CountryCode,
			})
		}
	}

	res.UniqueVisitors = int64(len(uniqueAll))
	if res.PrevTotalClicks > 0 {
		res.DeltaPct = math.Round((float64(res.TotalClicks-res.PrevTotalClicks)/float64(res.PrevTotalClicks))*1000) / 10
	} else if res.TotalClicks > 0 {
		res.DeltaPct = 100
	}

	for i := 0; i < days; i++ {
		dayKey := since.AddDate(0, 0, i).Format("2006-01-02")
		c := dailyClicks[dayKey]
		if c > res.TopDayClicks {
			res.TopDayClicks = c
			res.TopDay = dayKey
		}
		res.Daily = append(res.Daily, domain.DailyClickStat{
			Date:           dayKey,
			Clicks:         c,
			UniqueVisitors: int64(len(dailyUniques[dayKey])),
		})

		prevKey := prevSince.AddDate(0, 0, i).Format("2006-01-02")
		res.PrevDaily = append(res.PrevDaily, domain.DailyClickStat{
			Date:   prevKey,
			Clicks: prevDailyClicks[prevKey],
		})
	}

	res.TopReferrers = mapToTopBreakdown(refCounts, 10)
	res.TopCountries = mapToTopBreakdown(countryCounts, 20)
	res.Devices = mapToTopBreakdown(deviceCounts, 10)
	if len(res.TopCountries) > 0 {
		res.TopLocation = res.TopCountries[0].Name
		res.TopLocationClicks = res.TopCountries[0].Count
	}

	sort.Slice(recent, func(i, j int) bool {
		return recent[i].ClickedAt.After(recent[j].ClickedAt)
	})
	if len(recent) > 15 {
		recent = recent[:15]
	}
	res.RecentEvents = recent
	return res, nil
}
