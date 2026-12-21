import { useState } from 'react';
import { formatDisplayShortUrl, resolveQRTargetUrl } from '../../lib/format';
import { downloadQRAsPNG, downloadQRAsSVG } from '../../lib/qrcode';
import { QRCodePreview } from '../qr/QRCodePanel';
import type { Link } from '../../types/api';

interface LinkInventoryProps {
  links: Link[];
  total: number;
  loading: boolean;
  search: string;
  statusFilter: 'all' | 'active' | 'paused' | 'archived';
  onSearchChange: (val: string) => void;
  onStatusFilterChange: (val: 'all' | 'active' | 'paused' | 'archived') => void;
  onToggleActive: (link: Link) => Promise<void>;
  onToggleArchive?: (link: Link) => Promise<void>;
  onEdit?: (link: Link) => void;
  onOpenBulkUpload?: () => void;
  onDelete: (link: Link) => Promise<void>;
  onInspectAnalytics: (link: Link) => void;
}

export function LinkInventory({
  links,
  total,
  loading,
  search,
  statusFilter,
  onSearchChange,
  onStatusFilterChange,
  onToggleActive,
  onToggleArchive,
  onEdit,
  onOpenBulkUpload,
  onDelete,
  onInspectAnalytics,
}: LinkInventoryProps) {
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [qrLinkId, setQrLinkId] = useState<string | null>(null);

  async function handleCopy(link: Link) {
    try {
      await navigator.clipboard.writeText(link.short_url);
      setCopiedId(link.id);
      setTimeout(() => setCopiedId(null), 1400);
    } catch {
      // ignore clipboard errors
    }
  }

  return (
    <div className="bg-[#FFFFFF] border border-[#E5E5E5] shadow-[0_1px_2px_rgba(17,17,17,0.03)]">
      <div className="p-5 sm:px-8 border-b border-[#E5E5E5] flex flex-col sm:flex-row sm:items-center justify-between gap-4">
        <div className="flex items-baseline gap-3">
          <h2 className="text-base font-semibold tracking-[-0.02em] text-[#111111]">Links</h2>
          <span className="font-mono text-xs text-[#858585]">{total} total</span>
        </div>

        <div className="flex flex-col sm:flex-row sm:items-center gap-2.5">
          {onOpenBulkUpload && (
            <button
              type="button"
              onClick={onOpenBulkUpload}
              className="editorial-btn-secondary h-9 px-3.5 text-xs font-medium shrink-0"
            >
              Bulk CSV
            </button>
          )}
          <input
            type="search"
            value={search}
            onChange={(e) => onSearchChange(e.target.value)}
            placeholder="Search alias, URL, campaign…"
            className="editorial-input sm:w-60 h-9 px-3 text-xs"
          />
          <div className="inline-flex border border-[#E5E5E5] bg-[#FAFAFA]">
            {(['all', 'active', 'paused', 'archived'] as const).map((s) => (
              <button
                key={s}
                type="button"
                onClick={() => onStatusFilterChange(s)}
                className={`h-9 px-3 text-xs font-medium capitalize transition-colors ${
                  statusFilter === s
                    ? 'bg-[#111111] text-[#FFFFFF]'
                    : 'text-[#858585] hover:text-[#111111]'
                }`}
              >
                {s}
              </button>
            ))}
          </div>
        </div>
      </div>

      {loading ? (
        <div className="p-10 text-center text-xs text-[#858585]">Loading links…</div>
      ) : links.length === 0 ? (
        <div className="p-10 text-center text-xs text-[#858585]">
          No links yet. Shorten your first URL above.
        </div>
      ) : (
        <div className="divide-y divide-[#E5E5E5]">
          {links.map((link) => (
            <div
              key={link.id}
              className="p-5 sm:px-8 space-y-4 hover:bg-[#FAFAFA] transition-colors"
            >
              <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-4">
                <div className="min-w-0 space-y-1.5 flex-1">
                  <div className="flex flex-wrap items-center gap-2.5">
                    <a
                      href={link.short_url}
                      target="_blank"
                      rel="noreferrer"
                      className="font-sans font-bold text-sm tracking-[-0.01em] text-[#111111] hover:underline underline-offset-4"
                    >
                      {formatDisplayShortUrl(link.short_url, link.short_code)}
                    </a>
                    <span
                      className={`font-mono text-[11px] uppercase tracking-[0.06em] px-2 py-0.5 border ${
                        link.is_active
                          ? 'border-[#111111] text-[#111111] bg-[#FFFFFF]'
                          : 'border-[#E5E5E5] text-[#858585] bg-[#FAFAFA]'
                      }`}
                    >
                      {link.is_active ? 'Active' : 'Paused'}
                    </span>
                    {link.utm?.utm_campaign && (
                      <span className="font-mono text-[11px] px-2 py-0.5 border border-[#E5E5E5] text-[#858585]">
                        utm:{link.utm.utm_campaign}
                      </span>
                    )}
                    {link.tags?.map((tag) => (
                      <span
                        key={tag}
                        className="font-mono text-[11px] px-2 py-0.5 border border-[#E5E5E5] bg-[#FAFAFA] text-[#111111]"
                      >
                        #{tag}
                      </span>
                    ))}
                  </div>

                  <p className="text-xs text-[#858585] truncate max-w-2xl" title={link.destination_url}>
                    {link.destination_url}
                  </p>

                  <div className="flex flex-wrap items-center gap-4 text-xs text-[#858585] font-mono">
                    <span>
                      <strong className="text-[#111111]">{link.click_count.toLocaleString()}</strong> clicks
                    </span>
                    <span>created {link.created_at.slice(0, 10)}</span>
                    <span>{link.expires_at ? `expires ${link.expires_at.slice(0, 10)}` : 'no expiry'}</span>
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-2 shrink-0">
                  <button
                    type="button"
                    onClick={() => handleCopy(link)}
                    className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                  >
                    {copiedId === link.id ? 'Copied' : 'Copy'}
                  </button>
                  {onEdit && (
                    <button
                      type="button"
                      onClick={() => onEdit(link)}
                      className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                    >
                      Edit
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => setQrLinkId((cur) => (cur === link.id ? null : link.id))}
                    className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                  >
                    {qrLinkId === link.id ? 'Hide QR' : 'QR'}
                  </button>
                  <button
                    type="button"
                    onClick={() => onInspectAnalytics(link)}
                    className="editorial-btn-primary h-8 px-3 text-xs font-medium"
                  >
                    Analytics
                  </button>
                  <button
                    type="button"
                    onClick={() => onToggleActive(link)}
                    className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                  >
                    {link.is_active ? 'Pause' : 'Activate'}
                  </button>
                  {onToggleArchive && (
                    <button
                      type="button"
                      onClick={() => onToggleArchive(link)}
                      className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                    >
                      {link.is_archived ? 'Restore' : 'Archive'}
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => onDelete(link)}
                    className="h-8 px-3 border border-[#E5E5E5] bg-[#FFFFFF] text-xs font-medium text-[#B91C1C] hover:border-[#B91C1C] transition-colors"
                  >
                    Delete
                  </button>
                </div>
              </div>

              {qrLinkId === link.id && (() => {
                const qrTarget = resolveQRTargetUrl(link.short_url, link.destination_url);
                return (
                  <div className="border border-[#E5E5E5] bg-[#FFFFFF] p-4 flex flex-col sm:flex-row items-center gap-5">
                    <QRCodePreview value={qrTarget.url} size={132} />
                    <div className="space-y-1.5 text-center sm:text-left min-w-0">
                      <div className="font-mono text-xs font-semibold text-[#111111] break-all">
                        {qrTarget.url}
                      </div>
                      <p className="text-xs text-[#858585]">
                        {qrTarget.isLocalFallback
                          ? 'Local dev mode: encodes destination URL directly so your phone can scan it now.'
                          : 'Vector SVG & high-resolution 1024px PNG ready for print or packaging.'}
                      </p>
                      <div className="flex items-center justify-center sm:justify-start gap-2 pt-1">
                        <button
                          type="button"
                          onClick={() =>
                            downloadQRAsSVG(qrTarget.url, `relay-qr-${link.short_code}`)
                          }
                          className="editorial-btn-primary h-8 px-3.5 text-xs font-medium"
                        >
                          Download SVG
                        </button>
                        <button
                          type="button"
                          onClick={() =>
                            downloadQRAsPNG(qrTarget.url, `relay-qr-${link.short_code}`)
                          }
                          className="editorial-btn-secondary h-8 px-3.5 text-xs font-medium"
                        >
                          Download PNG
                        </button>
                      </div>
                    </div>
                  </div>
                );
              })()}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
