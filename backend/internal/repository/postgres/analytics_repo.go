package postgres

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ashok/make-the-link-little/backend/internal/apperror"
	"github.com/ashok/make-the-link-little/backend/internal/domain"
)

// GetWorkspaceAnalytics serves workspace/link real-time analytics in 4 consolidated queries:
//  1. Pre-aggregated link_daily_stats rollup (channel totals, current & previous period clicks, delta, top day).
//  2. Single-pass GROUPING SETS unique visitor count (overall + daily) over active-window click_events.
//  3. Single-pass CTE dimension breakdown (top referrers, top countries, devices).
//  4. Index-backed recent 15 live events.
func (r *Repository) GetWorkspaceAnalytics(
	ctx context.Context,
	ownerID, workspaceID, linkID, channel string,
	days int,
	now time.Time,
) (*domain.WorkspaceAnalytics, error) {
	if days < 1 || days > 90 {
		days = 14
	}
	chFilter := strings.ToLower(strings.TrimSpace(channel))
	if chFilter != domain.ChannelLinkClick && chFilter != domain.ChannelQRScan {
		chFilter = "all"
	}

	since := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -(days - 1))
	prevSince := since.AddDate(0, 0, -days)
	sinceDate := since.Format("2006-01-02")
	prevSinceDate := prevSince.Format("2006-01-02")

	var baseConds []string
	var baseArgs []any
	idx := 1
	if ownerID != "" {
		baseConds = append(baseConds, fmt.Sprintf("l.owner_id = $%d", idx))
		baseArgs = append(baseArgs, ownerID)
		idx++
	}
	if workspaceID != "" {
		baseConds = append(baseConds, fmt.Sprintf("l.workspace_id = $%d", idx))
		baseArgs = append(baseArgs, workspaceID)
		idx++
	}
	if linkID != "" {
		baseConds = append(baseConds, fmt.Sprintf("l.id = $%d", idx))
		baseArgs = append(baseArgs, linkID)
		idx++
	}
	baseWhere := "TRUE"
	if len(baseConds) > 0 {
		baseWhere = strings.Join(baseConds, " AND ")
	}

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

	// 1. Pre-aggregated rollup query across [prevSinceDate, today] from link_daily_stats.
	rollupArgs := append(append([]any(nil), baseArgs...), prevSinceDate)
	rollupRows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT TO_CHAR(ds.stat_date, 'YYYY-MM-DD') AS day, ds.channel, COALESCE(SUM(ds.clicks), 0)
		FROM link_daily_stats ds
		JOIN links l ON l.id = ds.link_id
		WHERE %s AND ds.stat_date >= $%d::date
		GROUP BY ds.stat_date, ds.channel`, baseWhere, idx), rollupArgs...)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query daily rollup stats: %w", err))
	}

	curClicksByDay := make(map[string]int64, days)
	prevClicksByDay := make(map[string]int64, days)
	for rollupRows.Next() {
		var day, ch string
		var cnt int64
		if err := rollupRows.Scan(&day, &ch, &cnt); err != nil {
			rollupRows.Close()
			return nil, apperror.Internal(fmt.Errorf("scan daily rollup stats: %w", err))
		}
		if day < sinceDate {
			if chFilter == "all" || ch == chFilter {
				prevClicksByDay[day] += cnt
				res.PrevTotalClicks += cnt
			}
			continue
		}
		if ch == domain.ChannelQRScan {
			res.QRScans += cnt
		} else {
			res.LinkClicks += cnt
		}
		if chFilter == "all" || ch == chFilter {
			curClicksByDay[day] += cnt
			res.TotalClicks += cnt
		}
	}
	if err := rollupRows.Err(); err != nil {
		rollupRows.Close()
		return nil, apperror.Internal(fmt.Errorf("iterate daily rollup stats: %w", err))
	}
	rollupRows.Close()

	if res.PrevTotalClicks > 0 {
		res.DeltaPct = math.Round((float64(res.TotalClicks-res.PrevTotalClicks)/float64(res.PrevTotalClicks))*1000) / 10
	} else if res.TotalClicks > 0 {
		res.DeltaPct = 100
	}

	argsCh := append(append([]any(nil), baseArgs...), since)
	channelClauseCur := ""
	if chFilter != "all" {
		channelClauseCur = fmt.Sprintf(" AND ce.channel = $%d", idx+1)
		argsCh = append(argsCh, chFilter)
	}

	// 2. Single-pass GROUPING SETS query for overall + daily unique visitors on active window.
	uniquesByDay := make(map[string]int64, days)
	uniqRows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT TO_CHAR(ce.clicked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day,
		       COUNT(DISTINCT ce.visitor_hash)
		FROM click_events ce
		JOIN links l ON l.id = ce.link_id
		WHERE %s AND ce.clicked_at >= $%d%s
		GROUP BY GROUPING SETS ((), (TO_CHAR(ce.clicked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')))`,
		baseWhere, idx, channelClauseCur), argsCh...)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query workspace uniques: %w", err))
	}
	for uniqRows.Next() {
		var day *string
		var uniques int64
		if err := uniqRows.Scan(&day, &uniques); err != nil {
			uniqRows.Close()
			return nil, apperror.Internal(fmt.Errorf("scan workspace uniques: %w", err))
		}
		if day == nil {
			res.UniqueVisitors = uniques
		} else {
			uniquesByDay[*day] = uniques
		}
	}
	if err := uniqRows.Err(); err != nil {
		uniqRows.Close()
		return nil, apperror.Internal(fmt.Errorf("iterate workspace uniques: %w", err))
	}
	uniqRows.Close()

	for i := 0; i < days; i++ {
		dayKey := since.AddDate(0, 0, i).Format("2006-01-02")
		clicks := curClicksByDay[dayKey]
		if clicks > res.TopDayClicks {
			res.TopDayClicks = clicks
			res.TopDay = dayKey
		}
		res.Daily = append(res.Daily, domain.DailyClickStat{
			Date:           dayKey,
			Clicks:         clicks,
			UniqueVisitors: uniquesByDay[dayKey],
		})

		prevKey := prevSince.AddDate(0, 0, i).Format("2006-01-02")
		res.PrevDaily = append(res.PrevDaily, domain.DailyClickStat{
			Date:   prevKey,
			Clicks: prevClicksByDay[prevKey],
		})
	}

	// 3. Single-pass CTE query for referrers, countries, and devices.
	dimRows, err := r.pool.Query(ctx, fmt.Sprintf(`
		WITH filtered AS (
			SELECT ce.referrer_host, ce.country_code, ce.device_type
			FROM click_events ce
			JOIN links l ON l.id = ce.link_id
			WHERE %s AND ce.clicked_at >= $%d%s
		),
		refs AS (
			SELECT 'referrer' AS dim, referrer_host AS name, COUNT(*) AS cnt
			FROM filtered GROUP BY referrer_host ORDER BY cnt DESC, referrer_host ASC LIMIT 10
		),
		countries AS (
			SELECT 'country' AS dim, country_code AS name, COUNT(*) AS cnt
			FROM filtered GROUP BY country_code ORDER BY cnt DESC, country_code ASC LIMIT 20
		),
		devs AS (
			SELECT 'device' AS dim, device_type AS name, COUNT(*) AS cnt
			FROM filtered GROUP BY device_type ORDER BY cnt DESC, device_type ASC LIMIT 10
		)
		SELECT dim, name, cnt FROM refs
		UNION ALL SELECT dim, name, cnt FROM countries
		UNION ALL SELECT dim, name, cnt FROM devs`, baseWhere, idx, channelClauseCur), argsCh...)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query workspace breakdowns: %w", err))
	}
	for dimRows.Next() {
		var dim string
		var it domain.BreakdownItem
		if err := dimRows.Scan(&dim, &it.Name, &it.Count); err != nil {
			dimRows.Close()
			return nil, apperror.Internal(fmt.Errorf("scan workspace breakdown: %w", err))
		}
		switch dim {
		case "referrer":
			res.TopReferrers = append(res.TopReferrers, it)
		case "country":
			res.TopCountries = append(res.TopCountries, it)
		case "device":
			res.Devices = append(res.Devices, it)
		}
	}
	if err := dimRows.Err(); err != nil {
		dimRows.Close()
		return nil, apperror.Internal(fmt.Errorf("iterate workspace breakdowns: %w", err))
	}
	dimRows.Close()

	if len(res.TopCountries) > 0 {
		res.TopLocation = res.TopCountries[0].Name
		res.TopLocationClicks = res.TopCountries[0].Count
	}

	// 4. Recent 15 live events.
	recRows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT ce.clicked_at, ce.link_id, l.short_code, ce.channel, ce.device_type, ce.referrer_host, ce.country_code
		FROM click_events ce
		JOIN links l ON l.id = ce.link_id
		WHERE %s AND ce.clicked_at >= $%d%s
		ORDER BY ce.clicked_at DESC
		LIMIT 15`, baseWhere, idx, channelClauseCur), argsCh...)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query recent click events: %w", err))
	}
	defer recRows.Close()
	for recRows.Next() {
		var ev domain.RecentClickEvent
		if err := recRows.Scan(&ev.ClickedAt, &ev.LinkID, &ev.ShortCode, &ev.Channel, &ev.DeviceType, &ev.ReferrerHost, &ev.CountryCode); err != nil {
			return nil, apperror.Internal(fmt.Errorf("scan recent click event: %w", err))
		}
		res.RecentEvents = append(res.RecentEvents, ev)
	}
	if err := recRows.Err(); err != nil {
		return nil, apperror.Internal(fmt.Errorf("iterate recent click events: %w", err))
	}
	return res, nil
}
