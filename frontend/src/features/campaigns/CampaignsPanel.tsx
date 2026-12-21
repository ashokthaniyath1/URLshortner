import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, ApiError } from '../../api/client';
import { formatDisplayShortUrl } from '../../lib/format';
import type { Campaign } from '../../types/api';

const CHANNEL_PRESETS = [
  { label: 'LinkedIn', source: 'linkedin', medium: 'social' },
  { label: 'Email', source: 'newsletter', medium: 'email' },
  { label: 'X / Twitter', source: 'twitter', medium: 'social' },
  { label: 'QR Print', source: 'qr_print', medium: 'offline' },
] as const;

const UTM_BUILDER_URL = 'https://utm-builder-flame.vercel.app/';

interface CampaignsPanelProps {
  workspaceId: string | null;
  onLinksChanged?: () => void;
  onRequireSignIn?: () => void;
}

export function CampaignsPanel({ workspaceId, onLinksChanged, onRequireSignIn }: CampaignsPanelProps) {
  const [viewMode, setViewMode] = useState<'campaigns' | 'utm-builder'>('utm-builder');
  const [campaigns, setCampaigns] = useState<Campaign[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Create campaign form
  const [name, setName] = useState('');
  const [utmCampaign, setUtmCampaign] = useState('');
  const [utmMedium, setUtmMedium] = useState('');
  const [creating, setCreating] = useState(false);

  // Add channel link form per campaign
  const [activeCampId, setActiveCampId] = useState<string | null>(null);
  const [destUrl, setDestUrl] = useState('');
  const [channelLabel, setChannelLabel] = useState('LinkedIn');
  const [utmSource, setUtmSource] = useState('linkedin');
  const [addingLink, setAddingLink] = useState(false);

  const loadCampaigns = useCallback(async () => {
    if (!workspaceId) return;
    setLoading(true);
    try {
      setCampaigns(await api.listCampaigns(workspaceId));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Failed to load campaigns.');
    } finally {
      setLoading(false);
    }
  }, [workspaceId]);

  useEffect(() => {
    void loadCampaigns();
  }, [loadCampaigns]);

  async function handleCreateCampaign(e: FormEvent) {
    e.preventDefault();
    if (!workspaceId || !name.trim()) return;
    setError(null);
    setCreating(true);
    try {
      const created = await api.createCampaign(workspaceId, {
        name: name.trim(),
        default_utm_campaign: utmCampaign.trim() || undefined,
        default_utm_medium: utmMedium.trim() || undefined,
      });
      setName('');
      setUtmCampaign('');
      setUtmMedium('');
      setCampaigns((prev) => [created, ...prev]);
      setActiveCampId(created.id);
    } catch (err) {
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : 'Failed to create campaign.');
    } finally {
      setCreating(false);
    }
  }

  async function handleAddChannelLink(e: FormEvent, campaignId: string) {
    e.preventDefault();
    if (!workspaceId || !destUrl.trim()) return;
    setError(null);
    setAddingLink(true);
    try {
      const updated = await api.addCampaignLink(workspaceId, campaignId, {
        destination_url: destUrl.trim(),
        channel_label: channelLabel.trim() || 'General',
        utm_source: utmSource.trim() || undefined,
      });
      setCampaigns((prev) => prev.map((c) => (c.id === updated.id ? updated : c)));
      setDestUrl('');
      onLinksChanged?.();
    } catch (err) {
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : 'Failed to add channel link.');
    } finally {
      setAddingLink(false);
    }
  }

  async function handleDelete(campaignId: string) {
    if (!workspaceId) return;
    setError(null);
    try {
      await api.deleteCampaign(workspaceId, campaignId);
      setCampaigns((prev) => prev.filter((c) => c.id !== campaignId));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Failed to delete campaign.');
    }
  }

  return (
    <div className="space-y-8">
      {/* Mode Switcher: UTM Builder | Campaigns */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="inline-flex border border-[#E5E5E5] bg-[#FFFFFF]">
          <button
            type="button"
            onClick={() => setViewMode('utm-builder')}
            className={`h-10 px-5 text-xs font-medium transition-colors ${
              viewMode === 'utm-builder'
                ? 'bg-[#111111] text-[#FFFFFF]'
                : 'text-[#858585] hover:text-[#111111]'
            }`}
          >
            UTM Builder
          </button>
          <button
            type="button"
            onClick={() => setViewMode('campaigns')}
            className={`h-10 px-5 text-xs font-medium border-l border-[#E5E5E5] transition-colors ${
              viewMode === 'campaigns'
                ? 'bg-[#111111] text-[#FFFFFF]'
                : 'text-[#858585] hover:text-[#111111]'
            }`}
          >
            Saved Campaigns ({campaigns.length})
          </button>
        </div>

        <a
          href={UTM_BUILDER_URL}
          target="_blank"
          rel="noreferrer"
          className="editorial-btn-secondary h-9 px-4 text-xs font-medium inline-flex items-center gap-1.5"
        >
          <span>Open UTM Builder</span>
          <span aria-hidden="true">↗</span>
        </a>
      </div>

      {viewMode === 'utm-builder' ? (
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] overflow-hidden">
          <div className="px-5 py-3 border-b border-[#E5E5E5] flex items-center justify-between gap-3 bg-[#FAFAFA]">
            <span className="font-mono text-xs text-[#858585] truncate">{UTM_BUILDER_URL}</span>
            <a
              href={UTM_BUILDER_URL}
              target="_blank"
              rel="noreferrer"
              className="font-mono text-xs text-[#111111] underline underline-offset-4 shrink-0"
            >
              Open full screen ↗
            </a>
          </div>
          <iframe
            src={UTM_BUILDER_URL}
            title="UTM Builder"
            className="w-full h-[760px] border-0 bg-[#FFFFFF]"
            loading="lazy"
            sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox"
          />
        </div>
      ) : !workspaceId ? (
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 sm:p-8 flex flex-col sm:flex-row sm:items-center justify-between gap-4">
          <div className="space-y-1">
            <h3 className="text-base font-semibold tracking-[-0.02em] text-[#111111]">
              Sign in to save multi-channel campaigns
            </h3>
            <p className="text-xs text-[#858585] max-w-xl leading-relaxed">
              Group LinkedIn, Email, X, and QR Print links under named campaigns and track rolled-up clicks across channels.
            </p>
          </div>
          {onRequireSignIn && (
            <button
              type="button"
              onClick={onRequireSignIn}
              className="editorial-btn-primary h-10 px-5 text-xs font-medium shrink-0 self-start sm:self-auto"
            >
              Sign in to unlock
            </button>
          )}
        </div>
      ) : (
        <>
          <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 sm:p-8 space-y-5">
        <div className="pb-4 border-b border-[#E5E5E5]">
          <h2 className="text-lg font-semibold tracking-[-0.02em] text-[#111111]">UTM Campaigns</h2>
          <p className="text-xs text-[#858585] mt-0.5">
            Group multi-channel short links under a single campaign and compare attribution clicks side by side.
          </p>
        </div>

        <form onSubmit={handleCreateCampaign} className="grid grid-cols-1 md:grid-cols-12 gap-3 items-end">
          <div className="md:col-span-4 space-y-1.5">
            <label htmlFor="camp-name" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              Campaign Name
            </label>
            <input
              id="camp-name"
              type="text"
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Q4 Product Launch"
              className="editorial-input h-11 px-3.5 text-sm"
            />
          </div>
          <div className="md:col-span-3 space-y-1.5">
            <label htmlFor="camp-utm" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              utm_campaign
            </label>
            <input
              id="camp-utm"
              type="text"
              value={utmCampaign}
              onChange={(e) => setUtmCampaign(e.target.value)}
              placeholder="q4_launch"
              className="editorial-input h-11 px-3.5 text-sm font-mono"
            />
          </div>
          <div className="md:col-span-3 space-y-1.5">
            <label htmlFor="camp-medium" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              Default utm_medium
            </label>
            <input
              id="camp-medium"
              type="text"
              value={utmMedium}
              onChange={(e) => setUtmMedium(e.target.value)}
              placeholder="social"
              className="editorial-input h-11 px-3.5 text-sm font-mono"
            />
          </div>
          <div className="md:col-span-2">
            <button
              type="submit"
              disabled={creating || !workspaceId}
              className="editorial-btn-primary w-full h-11 text-xs font-medium disabled:opacity-50"
            >
              {creating ? 'Creating…' : 'Create'}
            </button>
          </div>
        </form>

        {error && (
          <div role="alert" className="border border-[#B91C1C] bg-[#FEF2F2] px-4 py-3 text-xs text-[#991B1B]">
            {error}
          </div>
        )}
      </div>

      {/* Campaign List */}
      {loading ? (
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-8 text-center text-xs text-[#858585]">Loading campaigns…</div>
      ) : campaigns.length === 0 ? (
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-10 text-center text-xs text-[#858585]">
          No campaigns yet. Create your first campaign above to generate tracked channel links.
        </div>
      ) : (
        <div className="space-y-4">
          {campaigns.map((camp) => (
            <div key={camp.id} className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 space-y-5">
              <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
                <div className="space-y-1">
                  <div className="flex items-center gap-2.5 flex-wrap">
                    <h3 className="text-base font-semibold text-[#111111]">{camp.name}</h3>
                    <span className="font-mono text-[11px] px-2 py-0.5 border border-[#E5E5E5] text-[#858585]">
                      utm_campaign={camp.default_utm_campaign}
                    </span>
                  </div>
                  <div className="font-mono text-xs text-[#858585]">
                    <strong className="text-[#111111]">{camp.total_clicks.toLocaleString()}</strong> total clicks · {camp.links.length} channel {camp.links.length === 1 ? 'link' : 'links'}
                  </div>
                </div>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => setActiveCampId((cur) => (cur === camp.id ? null : camp.id))}
                    className="editorial-btn-primary h-8 px-3.5 text-xs font-medium"
                  >
                    {activeCampId === camp.id ? 'Close' : '+ Add Channel Link'}
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleDelete(camp.id)}
                    className="h-8 px-3 border border-[#E5E5E5] text-xs font-medium text-[#B91C1C] hover:border-[#B91C1C]"
                  >
                    Delete
                  </button>
                </div>
              </div>

              {activeCampId === camp.id && (
                <form
                  onSubmit={(e) => void handleAddChannelLink(e, camp.id)}
                  className="bg-[#FAFAFA] border border-[#E5E5E5] p-4 space-y-3"
                >
                  <div className="flex flex-wrap gap-1.5">
                    {CHANNEL_PRESETS.map((p) => (
                      <button
                        key={p.label}
                        type="button"
                        onClick={() => {
                          setChannelLabel(p.label);
                          setUtmSource(p.source);
                        }}
                        className={`h-7 px-2.5 text-[11px] font-mono border ${
                          channelLabel === p.label
                            ? 'bg-[#111111] text-[#FFFFFF] border-[#111111]'
                            : 'bg-[#FFFFFF] text-[#4A4A4A] border-[#E5E5E5]'
                        }`}
                      >
                        {p.label}
                      </button>
                    ))}
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-12 gap-2.5">
                    <input
                      type="url"
                      required
                      value={destUrl}
                      onChange={(e) => setDestUrl(e.target.value)}
                      placeholder="https://example.com/landing"
                      className="editorial-input sm:col-span-6 h-9 px-3 text-xs font-mono bg-[#FFFFFF]"
                    />
                    <input
                      type="text"
                      value={channelLabel}
                      onChange={(e) => setChannelLabel(e.target.value)}
                      placeholder="Channel"
                      className="editorial-input sm:col-span-2 h-9 px-3 text-xs bg-[#FFFFFF]"
                    />
                    <input
                      type="text"
                      value={utmSource}
                      onChange={(e) => setUtmSource(e.target.value)}
                      placeholder="utm_source"
                      className="editorial-input sm:col-span-2 h-9 px-3 text-xs font-mono bg-[#FFFFFF]"
                    />
                    <button
                      type="submit"
                      disabled={addingLink}
                      className="editorial-btn-primary sm:col-span-2 h-9 text-xs font-medium disabled:opacity-50"
                    >
                      {addingLink ? 'Adding…' : 'Create'}
                    </button>
                  </div>
                </form>
              )}

              {camp.links.length > 0 && (
                <div className="border border-[#E5E5E5] overflow-x-auto">
                  <table className="w-full text-left text-xs">
                    <thead className="bg-[#FAFAFA] border-b border-[#E5E5E5] font-mono uppercase text-[#858585]">
                      <tr>
                        <th className="py-2 px-3 font-normal">Channel</th>
                        <th className="py-2 px-3 font-normal">Short Link</th>
                        <th className="py-2 px-3 font-normal text-right">Clicks</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[#E5E5E5]">
                      {camp.links.map((l) => (
                        <tr key={l.link_id}>
                          <td className="py-2.5 px-3 font-medium text-[#111111]">{l.channel_label}</td>
                          <td className="py-2.5 px-3 font-mono">
                            <a href={l.short_url} target="_blank" rel="noreferrer" className="underline underline-offset-4 text-[#111111]">
                              {formatDisplayShortUrl(l.short_url, l.short_code)}
                            </a>
                          </td>
                          <td className="py-2.5 px-3 font-mono text-right font-semibold text-[#111111]">
                            {l.click_count.toLocaleString()}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          ))}
        </div>
      )}
        </>
      )}
    </div>
  );
}
