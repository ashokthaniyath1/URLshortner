import { useCallback, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { formatDisplayShortUrl } from '../../lib/format';
import type { BreakdownItem, Link, WorkspaceAnalytics } from '../../types/api';

const DEVICE_COLORS = ['#111111', '#4A4A4A', '#737373', '#A3A3A3', '#D4D4D4'];

interface AnalyticsPanelProps {
  workspaceId?: string | null;
  links: Link[];
  selectedLinkId: string | null;
  onSelectLink: (id: string | null) => void;
}

function BreakdownCard({ title, items }: { title: string; items: BreakdownItem[] }) {
  const total = Math.max(1, items.reduce((s, i) => s + i.count, 0));
  const max = Math.max(1, ...items.map((i) => i.count));
  return (
    <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-5 space-y-4">
      <h3 className="text-xs font-semibold uppercase tracking-[0.08em] text-[#858585]">{title}</h3>
      {items.length === 0 ? (
        <p className="text-xs text-[#858585]">No engagements recorded in this window.</p>
      ) : (
        <div className="space-y-3">
          {items.map((item) => (
            <div key={item.name} className="space-y-1.5">
              <div className="flex items-center justify-between text-xs gap-2">
                <span className="truncate text-[#111111] font-medium capitalize">{item.name}</span>
                <span className="font-mono text-[#858585] shrink-0">
                  {item.count.toLocaleString()} ({Math.round((item.count / total) * 100)}%)
                </span>
              </div>
              <div className="h-1.5 bg-[#FAFAFA] border border-[#E5E5E5] overflow-hidden">
                <div
                  className="h-full bg-[#111111]"
                  style={{ width: `${Math.round((item.count / max) * 100)}%` }}
                />
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function DeviceDonutCard({ items }: { items: BreakdownItem[] }) {
  const total = items.reduce((s, i) => s + i.count, 0);
  const radius = 52;
  const circumference = 2 * Math.PI * radius;
  let offset = 0;

  return (
    <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-5 space-y-4">
      <h3 className="text-xs font-semibold uppercase tracking-[0.08em] text-[#858585]">
        Engagements by device
      </h3>
      {total === 0 ? (
        <p className="text-xs text-[#858585]">No device data yet. Click a short link to see live telemetry.</p>
      ) : (
        <div className="flex flex-col sm:flex-row items-center gap-6">
          <div className="relative w-36 h-36 shrink-0">
            <svg viewBox="0 0 140 140" className="w-full h-full -rotate-90" role="img" aria-label="Device breakdown donut chart">
              <circle cx="70" cy="70" r={radius} fill="none" stroke="#F2F2F2" strokeWidth="18" />
              {items.map((item, idx) => {
                const frac = item.count / total;
                const dash = frac * circumference;
                const seg = (
                  <circle
                    key={item.name}
                    cx="70"
                    cy="70"
                    r={radius}
                    fill="none"
                    stroke={DEVICE_COLORS[idx % DEVICE_COLORS.length]}
                    strokeWidth="18"
                    strokeDasharray={`${dash} ${circumference - dash}`}
                    strokeDashoffset={-offset}
                  />
                );
                offset += dash;
                return seg;
              })}
            </svg>
            <div className="absolute inset-0 flex flex-col items-center justify-center">
              <span className="font-mono text-xl font-bold text-[#111111]">{total.toLocaleString()}</span>
              <span className="font-mono text-[10px] uppercase text-[#858585]">Total</span>
            </div>
          </div>

          <div className="flex-1 w-full space-y-2 text-xs">
            {items.map((item, idx) => (
              <div key={item.name} className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 min-w-0">
                  <span
                    className="w-2.5 h-2.5 shrink-0"
                    style={{ backgroundColor: DEVICE_COLORS[idx % DEVICE_COLORS.length] }}
                  />
                  <span className="capitalize truncate text-[#111111]">{item.name}</span>
                </div>
                <span className="font-mono text-[#858585]">
                  {item.count.toLocaleString()} ({Math.round((item.count / total) * 100)}%)
                </span>
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

export function AnalyticsPanel({
  workspaceId = null,
  links,
  selectedLinkId,
  onSelectLink,
}: AnalyticsPanelProps) {
  const [days, setDays] = useState<7 | 14 | 30>(14);
  const [channel, setChannel] = useState<'all' | 'link_click' | 'qr_scan'>('all');
  const [liveEnabled, setLiveEnabled] = useState(true);
  const [data, setData] = useState<WorkspaceAnalytics | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [lastUpdated, setLastUpdated] = useState<string | null>(null);

  // For guest users (no workspaceId), default to their first session link.
  const effectiveLinkId = workspaceId ? (selectedLinkId ?? '') : (selectedLinkId || links[0]?.id || '');

  const fetchAnalytics = useCallback(
    async (silent = false) => {
      if (!workspaceId && !effectiveLinkId) {
        setData(null);
        return;
      }
      if (!silent) setLoading(true);
      setError(null);
      try {
        const res = workspaceId
          ? await api.getWorkspaceAnalytics(workspaceId, {
              days,
              link_id: effectiveLinkId || undefined,
              channel,
            })
          : await api.getLiveLinkAnalytics(effectiveLinkId, days, channel);
        setData(res);
        setLastUpdated(new Date().toLocaleTimeString());
      } catch (err) {
        setError(err instanceof ApiError ? err.message : 'Failed to load real-time analytics.');
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [workspaceId, effectiveLinkId, days, channel],
  );

  useEffect(() => {
    void fetchAnalytics(false);
  }, [fetchAnalytics]);

  // Real-time 3-second polling while Live mode is active.
  useEffect(() => {
    if (!liveEnabled || (!workspaceId && !effectiveLinkId)) return;
    const timer = window.setInterval(() => {
      void fetchAnalytics(true);
    }, 3000);
    return () => window.clearInterval(timer);
  }, [liveEnabled, workspaceId, effectiveLinkId, fetchAnalytics]);

  function handleExportCSV() {
    if (!data) return;
    const rows = [
      'date,engagements,unique_visitors,prev_period_engagements',
      ...(data.daily ?? []).map(
        (d, i) => `${d.date},${d.clicks},${d.unique_visitors},${data.prev_daily?.[i]?.clicks ?? 0}`,
      ),
    ];
    const blob = new Blob([rows.join('\n')], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `relay-analytics-${days}d.csv`;
    a.click();
    URL.revokeObjectURL(url);
  }

  if (!workspaceId && links.length === 0) {
    return (
      <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-10 text-center space-y-2">
        <h2 className="text-base font-semibold text-[#111111]">Real-Time Analytics</h2>
        <p className="text-xs text-[#858585]">
          Shorten a link first and click it — live clicks, referrers, devices, and real-time events will stream here automatically.
        </p>
      </div>
    );
  }

  const daily = data?.daily ?? [];
  const prevDaily = data?.prev_daily ?? [];
  const topReferrers = data?.top_referrers ?? [];
  const topCountries = data?.top_countries ?? [];
  const devices = data?.devices ?? [];
  const recentEvents = data?.recent_events ?? [];

  const maxSeries = Math.max(
    1,
    ...daily.map((d) => d.clicks),
    ...prevDaily.map((d) => d.clicks),
  );
  const totalCountries = Math.max(1, topCountries.reduce((s, c) => s + c.count, 0));

  return (
    <div className="space-y-6">
      {/* Real-Time Toolbar */}
      <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-5 sm:px-7 space-y-4">
        <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
          <div className="flex items-center gap-3 flex-wrap">
            <h2 className="text-base font-semibold tracking-[-0.02em] text-[#111111]">
              Real-Time Analytics
            </h2>
            <button
              type="button"
              onClick={() => setLiveEnabled((v) => !v)}
              className={`inline-flex items-center gap-1.5 font-mono text-[11px] uppercase px-2.5 py-1 border transition-colors ${
                liveEnabled
                  ? 'border-[#065F46] bg-[#ECFDF5] text-[#065F46]'
                  : 'border-[#E5E5E5] bg-[#FAFAFA] text-[#858585]'
              }`}
            >
              <span
                className={`w-1.5 h-1.5 rounded-full ${
                  liveEnabled ? 'bg-[#059669] animate-pulse' : 'bg-[#A3A3A3]'
                }`}
              />
              {liveEnabled ? 'Live · 3s' : 'Paused'}
            </button>
            {lastUpdated && (
              <span className="font-mono text-[11px] text-[#858585]">Updated {lastUpdated}</span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => void fetchAnalytics(false)}
              className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
            >
              Refresh
            </button>
            <button
              type="button"
              onClick={handleExportCSV}
              disabled={!data}
              className="editorial-btn-secondary h-8 px-3 text-xs font-medium disabled:opacity-40"
            >
              Export CSV
            </button>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3 pt-3 border-t border-[#E5E5E5]">
          <div className="flex flex-wrap items-center gap-2.5">
            <select
              aria-label="Filter by link"
              value={effectiveLinkId}
              onChange={(e) => onSelectLink(e.target.value || null)}
              className="editorial-input w-auto h-9 px-3 font-mono text-xs"
            >
              {workspaceId && <option value="">All workspace links</option>}
              {links.map((l) => (
                <option key={l.id} value={l.id}>
                  {formatDisplayShortUrl(l.short_url, l.short_code)} ({l.click_count})
                </option>
              ))}
            </select>

            <div className="inline-flex border border-[#E5E5E5] bg-[#FAFAFA]">
              {(
                [
                  ['all', 'All'],
                  ['link_click', 'Links'],
                  ['qr_scan', 'QR Scans'],
                ] as const
              ).map(([ch, label]) => (
                <button
                  key={ch}
                  type="button"
                  onClick={() => setChannel(ch)}
                  className={`h-9 px-3 text-xs font-medium transition-colors ${
                    channel === ch
                      ? 'bg-[#111111] text-[#FFFFFF]'
                      : 'text-[#858585] hover:text-[#111111]'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>

          <div className="inline-flex border border-[#E5E5E5] bg-[#FAFAFA]">
            {([7, 14, 30] as const).map((d) => (
              <button
                key={d}
                type="button"
                onClick={() => setDays(d)}
                className={`h-9 px-3 font-mono text-xs transition-colors ${
                  days === d
                    ? 'bg-[#111111] text-[#FFFFFF]'
                    : 'text-[#858585] hover:text-[#111111]'
                }`}
              >
                {d}d
              </button>
            ))}
          </div>
        </div>
      </div>

      {error && (
        <div role="alert" className="border border-[#B91C1C] bg-[#FEF2F2] p-3 text-xs text-[#991B1B]">
          {error}
        </div>
      )}

      {loading && !data ? (
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-10 text-center text-xs text-[#858585]">
          Loading real-time analytics…
        </div>
      ) : data && (
        <>
          {/* Widget 1 & 2: KPI Strip with Period-over-Period Deltas */}
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 divide-y sm:divide-y-0 sm:divide-x divide-[#E5E5E5] bg-[#FFFFFF] border border-[#E5E5E5]">
            <div className="p-5 space-y-1">
              <p className="text-[11px] font-mono uppercase tracking-[0.08em] text-[#858585]">
                Total Engagements ({data.days}d)
              </p>
              <div className="flex items-baseline gap-2">
                <span className="text-3xl font-bold font-mono text-[#111111]">
                  {data.total_clicks.toLocaleString()}
                </span>
                <span
                  className={`font-mono text-xs ${
                    data.delta_pct >= 0 ? 'text-[#065F46]' : 'text-[#B91C1C]'
                  }`}
                >
                  {data.delta_pct >= 0 ? '+' : ''}
                  {data.delta_pct}%
                </span>
              </div>
              <p className="font-mono text-[11px] text-[#858585]">
                vs {data.prev_total_clicks.toLocaleString()} prev · {data.link_clicks} links / {data.qr_scans} QR
              </p>
            </div>

            <div className="p-5 space-y-1">
              <p className="text-[11px] font-mono uppercase tracking-[0.08em] text-[#858585]">
                Unique Visitors
              </p>
              <p className="text-3xl font-bold font-mono text-[#111111]">
                {data.unique_visitors.toLocaleString()}
              </p>
              <p className="font-mono text-[11px] text-[#858585]">Daily HMAC-IP deduplicated</p>
            </div>

            <div className="p-5 space-y-1">
              <p className="text-[11px] font-mono uppercase tracking-[0.08em] text-[#858585]">
                Top Day
              </p>
              <p className="text-xl font-bold font-mono text-[#111111] pt-1">
                {data.top_day || '—'}
              </p>
              <p className="font-mono text-[11px] text-[#858585]">
                {data.top_day_clicks.toLocaleString()} engagements
              </p>
            </div>

            <div className="p-5 space-y-1">
              <p className="text-[11px] font-mono uppercase tracking-[0.08em] text-[#858585]">
                Top Location
              </p>
              <p className="text-xl font-bold font-mono text-[#111111] pt-1">
                {data.top_location || '—'}
              </p>
              <p className="font-mono text-[11px] text-[#858585]">
                {data.top_location_clicks.toLocaleString()} engagements
              </p>
            </div>
          </div>

          {/* Widget 3: Engagements Over Time (Current vs Previous Period) */}
          <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="text-xs font-semibold uppercase tracking-[0.08em] text-[#858585]">
                Engagements over time (vs previous period)
              </h3>
              <div className="flex items-center gap-4 text-[11px] font-mono text-[#858585]">
                <span className="inline-flex items-center gap-1.5">
                  <span className="w-3 h-0.5 bg-[#111111]" /> Current ({data.days}d)
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <span className="w-3 h-0.5 bg-[#A3A3A3]" /> Previous
                </span>
              </div>
            </div>

            <div className="w-full overflow-x-auto">
              <svg viewBox="0 0 640 190" className="w-full min-w-[440px] h-auto" role="img" aria-label="Engagements over time chart">
                <line x1="36" y1="150" x2="624" y2="150" stroke="#E5E5E5" strokeWidth="1" />
                {daily.length > 1 && (
                  <>
                    <polyline
                      fill="none"
                      stroke="#A3A3A3"
                      strokeWidth="1.5"
                      strokeDasharray="4 4"
                      points={prevDaily
                        .map((d, i) => {
                          const x = 40 + (i * 580) / Math.max(1, daily.length - 1);
                          const y = 150 - (d.clicks / maxSeries) * 125;
                          return `${x},${y}`;
                        })
                        .join(' ')}
                    />
                    <polyline
                      fill="none"
                      stroke="#111111"
                      strokeWidth="2.2"
                      points={daily
                        .map((d, i) => {
                          const x = 40 + (i * 580) / Math.max(1, daily.length - 1);
                          const y = 150 - (d.clicks / maxSeries) * 125;
                          return `${x},${y}`;
                        })
                        .join(' ')}
                    />
                  </>
                )}
                {daily.map((d, idx) => {
                  const x = 40 + (idx * 580) / Math.max(1, daily.length - 1);
                  const y = 150 - (d.clicks / maxSeries) * 125;
                  return (
                    <g key={d.date}>
                      <circle cx={x} cy={y} r="3" fill="#111111" />
                      {(idx % Math.max(1, Math.ceil(daily.length / 7)) === 0 ||
                        idx === daily.length - 1) && (
                        <text x={x} y={172} textAnchor="middle" fontSize="11" fill="#858585">
                          {d.date.slice(5)}
                        </text>
                      )}
                    </g>
                  );
                })}
              </svg>
            </div>
          </div>

          {/* Widget 4 & 5: Device Donut + Referrers Bar */}
          <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
            <DeviceDonutCard items={devices} />
            <BreakdownCard title="Engagements by referrer" items={topReferrers} />
          </div>

          {/* Widget 6 & 7: Countries Table + Real-Time Live Click Stream */}
          <div className="grid grid-cols-1 lg:grid-cols-12 gap-6">
            <div className="lg:col-span-5 bg-[#FFFFFF] border border-[#E5E5E5] p-5 space-y-4">
              <h3 className="text-xs font-semibold uppercase tracking-[0.08em] text-[#858585]">
                Engagements by location
              </h3>
              {topCountries.length === 0 ? (
                <p className="text-xs text-[#858585]">No location data recorded yet.</p>
              ) : (
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-[#E5E5E5] font-mono uppercase text-[#858585]">
                    <tr>
                      <th className="py-2 font-normal">Country</th>
                      <th className="py-2 font-normal text-right">Clicks</th>
                      <th className="py-2 font-normal text-right">%</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[#E5E5E5]">
                    {topCountries.map((c) => (
                      <tr key={c.name}>
                        <td className="py-2 font-mono font-medium text-[#111111]">{c.name}</td>
                        <td className="py-2 font-mono text-right text-[#111111]">{c.count.toLocaleString()}</td>
                        <td className="py-2 font-mono text-right text-[#858585]">
                          {Math.round((c.count / totalCountries) * 100)}%
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>

            <div className="lg:col-span-7 bg-[#FFFFFF] border border-[#E5E5E5] p-5 space-y-4">
              <div className="flex items-center justify-between">
                <h3 className="text-xs font-semibold uppercase tracking-[0.08em] text-[#858585]">
                  Live Event Stream (Latest 15)
                </h3>
                <span className="font-mono text-[11px] text-[#858585]">Zero raw IPs stored</span>
              </div>
              {recentEvents.length === 0 ? (
                <p className="text-xs text-[#858585]">
                  Waiting for clicks… Open any shortened link in a new tab and watch it appear here within 3 seconds.
                </p>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-left text-xs">
                    <thead className="border-b border-[#E5E5E5] font-mono uppercase text-[#858585]">
                      <tr>
                        <th className="py-2 pr-3 font-normal">Time</th>
                        <th className="py-2 pr-3 font-normal">Link</th>
                        <th className="py-2 pr-3 font-normal">Channel</th>
                        <th className="py-2 pr-3 font-normal">Device</th>
                        <th className="py-2 font-normal">Referrer</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[#E5E5E5] font-mono">
                      {recentEvents.map((ev, i) => (
                        <tr key={`${ev.clicked_at}-${ev.link_id}-${i}`}>
                          <td className="py-2 pr-3 text-[#858585]">
                            {new Date(ev.clicked_at).toLocaleTimeString()}
                          </td>
                          <td className="py-2 pr-3 text-[#111111] font-semibold">/{ev.short_code}</td>
                          <td className="py-2 pr-3">
                            <span className="text-[10px] uppercase px-1.5 py-0.5 border border-[#E5E5E5] text-[#111111]">
                              {ev.channel === 'qr_scan' ? 'QR' : 'Link'}
                            </span>
                          </td>
                          <td className="py-2 pr-3 capitalize text-[#4A4A4A]">{ev.device_type}</td>
                          <td className="py-2 text-[#858585] truncate max-w-[140px]">{ev.referrer_host}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>
        </>
      )}
    </div>
  );
}
