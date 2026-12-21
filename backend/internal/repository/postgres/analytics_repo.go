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

	var baseConds []string
	var baseArgs []any
	idx := 1
	if ownerID != "" {
		baseConds = append(baseConds, fmt.Sprintf("l.owner_id = $%d", idx))
		baseArgs = append(baseArgs, ownerID)
		idx++
	}
	if workspaceID != "" {
		baseConds = append(baseConds, fmt.Sprintf("(l.workspace_id = $%d OR l.workspace_id IS NULL)", idx))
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

	// Channel totals for current period
	argsCh := append(append([]any(nil), baseArgs...), since)
	chSQL := fmt.Sprintf(`
		SELECT
			COALESCE(SUM(CASE WHEN ce.channel = 'qr_scan' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN ce.channel <> 'qr_scan' THEN 1 ELSE 0 END), 0)
		FROM click_events ce
		JOIN links l ON l.id = ce.link_id
		WHERE %s AND ce.clicked_at >= $%d`, baseWhere, idx)
	if err := r.pool.QueryRow(ctx, chSQL, argsCh...).Scan(&res.QRScans, &res.LinkClicks); err != nil {
		return nil, apperror.Internal(fmt.Errorf("query channel totals: %w", err))
	}

	channelClause := ""
	if chFilter != "all" {
		channelClause = fmt.Sprintf(" AND ce.channel = '%s'", chFilter)
	}

	// Current totals + uniques
	totSQL := fmt.Sprintf(`
		SELECT COUNT(*), COUNT(DISTINCT ce.visitor_hash)
		FROM click_events ce
		JOIN links l ON l.id = ce.link_id
		WHERE %s AND ce.clicked_at >= $%d%s`, baseWhere, idx, channelClause)
	if err := r.pool.QueryRow(ctx, totSQL, argsCh...).Scan(&res.TotalClicks, &res.UniqueVisitors); err != nil {
		return nil, apperror.Internal(fmt.Errorf("query workspace totals: %w", err))
	}

	// Previous period total + daily
	argsPrev := append(append([]any(nil), baseArgs...), prevSince, since)
	prevDailyMap := make(map[string]int64)
	prevRows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT TO_CHAR(ce.clicked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day, COUNT(*)
		FROM click_events ce
		JOIN links l ON l.id = ce.link_id
		WHERE %s AND ce.clicked_at >= $%d AND ce.clicked_at < $%d%s
		GROUP BY day`, baseWhere, idx, idx+1, channelClause), argsPrev...)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query prev period daily: %w", err))
	}
	for prevRows.Next() {
		var day string
		var cnt int64
		if err := prevRows.Scan(&day, &cnt); err != nil {
			prevRows.Close()
			return nil, apperror.Internal(fmt.Errorf("scan prev daily: %w", err))
		}
		prevDailyMap[day] = cnt
		res.PrevTotalClicks += cnt
	}
	prevRows.Close()

	if res.PrevTotalClicks > 0 {
		res.DeltaPct = math.Round((float64(res.TotalClicks-res.PrevTotalClicks)/float64(res.PrevTotalClicks))*1000) / 10
	} else if res.TotalClicks > 0 {
		res.DeltaPct = 100
	}

	// Current daily
	dailyMap := make(map[string]domain.DailyClickStat)
	curRows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT TO_CHAR(ce.clicked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day,
		       COUNT(*), COUNT(DISTINCT ce.visitor_hash)
		FROM click_events ce
		JOIN links l ON l.id = ce.link_id
		WHERE %s AND ce.clicked_at >= $%d%s
		GROUP BY day ORDER BY day ASC`, baseWhere, idx, channelClause), argsCh...)
	if err != nil {
		return nil, apperror.Internal(fmt.Errorf("query workspace daily: %w", err))
	}
	for curRows.Next() {
		var d domain.DailyClickStat
		if err := curRows.Scan(&d.Date, &d.Clicks, &d.UniqueVisitors); err != nil {
			curRows.Close()
			return nil, apperror.Internal(fmt.Errorf("scan workspace daily: %w", err))
		}
		dailyMap[d.Date] = d
	}
	curRows.Close()

	for i := 0; i < days; i++ {
		dayKey := since.AddDate(0, 0, i).Format("2006-01-02")
		stat := dailyMap[dayKey]
		stat.Date = dayKey
		if stat.Clicks > res.TopDayClicks {
			res.TopDayClicks = stat.Clicks
			res.TopDay = dayKey
		}
		res.Daily = append(res.Daily, stat)

		prevKey := prevSince.AddDate(0, 0, i).Format("2006-01-02")
		res.PrevDaily = append(res.PrevDaily, domain.DailyClickStat{
			Date:   prevKey,
			Clicks: prevDailyMap[prevKey],
		})
	}

	queryDim := func(col string, limit int) ([]domain.BreakdownItem, error) {
		rows, qErr := r.pool.Query(ctx, fmt.Sprintf(`
			SELECT ce.%s, COUNT(*) AS c
			FROM click_events ce
			JOIN links l ON l.id = ce.link_id
			WHERE %s AND ce.clicked_at >= $%d%s
			GROUP BY ce.%s ORDER BY c DESC LIMIT %d`, col, baseWhere, idx, channelClause, col, limit), argsCh...)
		if qErr != nil {
			return nil, apperror.Internal(fmt.Errorf("query workspace %s: %w", col, qErr))
		}
		defer rows.Close()
		items := make([]domain.BreakdownItem, 0)
		for rows.Next() {
			var it domain.BreakdownItem
			if sErr := rows.Scan(&it.Name, &it.Count); sErr != nil {
				return nil, apperror.Internal(fmt.Errorf("scan workspace %s: %w", col, sErr))
			}
			items = append(items, it)
		}
		return items, nil
	}

	var dimErr error
	if res.TopReferrers, dimErr = queryDim("referrer_host", 10); dimErr != nil {
		return nil, dimErr
	}
	if res.TopCountries, dimErr = queryDim("country_code", 20); dimErr != nil {
		return nil, dimErr
	}
	if res.Devices, dimErr = queryDim("device_type", 10); dimErr != nil {
		return nil, dimErr
	}
	if len(res.TopCountries) > 0 {
		res.TopLocation = res.TopCountries[0].Name
		res.TopLocationClicks = res.TopCountries[0].Count
	}

	// Recent 15 live events
	recRows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT ce.clicked_at, ce.link_id, l.short_code, ce.channel, ce.device_type, ce.referrer_host, ce.country_code
		FROM click_events ce
		JOIN links l ON l.id = ce.link_id
		WHERE %s AND ce.clicked_at >= $%d%s
		ORDER BY ce.clicked_at DESC
		LIMIT 15`, baseWhere, idx, channelClause), argsCh...)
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
	return res, nil
}
