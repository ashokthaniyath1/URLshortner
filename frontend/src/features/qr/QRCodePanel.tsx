import { useCallback, useEffect, useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { resolveQRTargetUrl } from '../../lib/format';
import {
  downloadQRAsPNG,
  downloadQRAsSVG,
  generateQRMatrix,
} from '../../lib/qrcode';
import type { Link, QRCode } from '../../types/api';

const COLOR_PRESETS = [
  { name: 'Onyx', hex: '#111111' },
  { name: 'Cobalt', hex: '#1D4ED8' },
  { name: 'Forest', hex: '#065F46' },
  { name: 'Crimson', hex: '#991B1B' },
  { name: 'Slate', hex: '#334155' },
] as const;

interface QRCodePreviewProps {
  value: string;
  fgColor?: string;
  bgColor?: string;
  rounded?: boolean;
  size?: number;
}

export function QRCodePreview({
  value,
  fgColor = '#111111',
  bgColor = '#FFFFFF',
  rounded = false,
  size = 200,
}: QRCodePreviewProps) {
  const matrix = useMemo(() => generateQRMatrix(value), [value]);
  const n = matrix.length;
  const margin = 4;
  const total = n + margin * 2;

  return (
    <svg
      width={size}
      height={size}
      viewBox={`0 0 ${total} ${total}`}
      role="img"
      aria-label={`QR code for ${value}`}
      shapeRendering={rounded ? 'geometricPrecision' : 'crispEdges'}
      className="block border border-[#E5E5E5]"
    >
      <rect width="100%" height="100%" fill={bgColor} />
      <g fill={fgColor}>
        {matrix.map((row, r) =>
          row.map((dark, c) =>
            dark ? (
              <rect
                key={`${r}-${c}`}
                x={c + margin}
                y={r + margin}
                width={1}
                height={1}
                rx={rounded ? 0.32 : 0}
              />
            ) : null,
          ),
        )}
      </g>
    </svg>
  );
}

interface QRCodePanelProps {
  workspaceId?: string | null;
  links?: Link[];
  initialUrl?: string;
  onSaved?: () => void;
}

export function QRCodePanel({
  workspaceId = null,
  links = [],
  initialUrl = '',
  onSaved,
}: QRCodePanelProps) {
  const [selectedLinkId, setSelectedLinkId] = useState<string>('');
  const [url, setUrl] = useState(initialUrl || links[0]?.destination_url || 'https://example.com');
  const [title, setTitle] = useState('');
  const [fgColor, setFgColor] = useState('#111111');
  const [rounded, setRounded] = useState(false);
  const [trackScans, setTrackScans] = useState(true);

  const [savedQRs, setSavedQRs] = useState<QRCode[]>([]);
  const [loadingSaved, setLoadingSaved] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [editingQRId, setEditingQRId] = useState<string | null>(null);
  const [editingDest, setEditingDest] = useState('');

  const loadSaved = useCallback(async () => {
    if (!workspaceId) {
      setSavedQRs([]);
      return;
    }
    setLoadingSaved(true);
    try {
      setSavedQRs(await api.listQRCodes(workspaceId));
    } catch {
      // ignore if backend does not yet expose /qrcodes
    } finally {
      setLoadingSaved(false);
    }
  }, [workspaceId]);

  useEffect(() => {
    void loadSaved();
  }, [loadSaved]);

  const safeHex = /^#[0-9A-Fa-f]{6}$/.test(fgColor) ? fgColor : '#111111';

  const encodedValue = useMemo(() => {
    let trimmed = url.trim() || 'https://example.com';
    if (!/^https?:\/\//i.test(trimmed)) {
      trimmed = `https://${trimmed}`;
    }
    if (!trackScans) return trimmed;
    try {
      const parsed = new URL(trimmed);
      if (!parsed.searchParams.has('r')) {
        parsed.searchParams.set('r', 'qr');
      }
      return parsed.toString();
    } catch {
      return trimmed;
    }
  }, [url, trackScans]);

  const fileSlug = useMemo(() => {
    try {
      const parsed = new URL(url.trim());
      const seg = parsed.pathname.replace(/^\/+|\/+$/g, '').replace(/[^a-zA-Z0-9-_]/g, '-');
      return seg ? `relay-qr-${seg}` : `relay-qr-${parsed.hostname}`;
    } catch {
      return 'relay-qr';
    }
  }, [url]);

  async function handleSaveDynamicQR() {
    if (!workspaceId) return;
    setError(null);
    setSaving(true);
    try {
      await api.createQRCode(workspaceId, {
        link_id: selectedLinkId || undefined,
        destination_url: selectedLinkId ? undefined : url.trim(),
        title: title.trim() || undefined,
        fg_color: safeHex,
        bg_color: '#FFFFFF',
        module_style: rounded ? 'rounded' : 'sharp',
      });
      setTitle('');
      setSelectedLinkId('');
      await loadSaved();
      onSaved?.();
    } catch (err) {
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : 'Failed to save QR code.');
    } finally {
      setSaving(false);
    }
  }

  async function handleUpdateDestination(qr: QRCode) {
    if (!workspaceId || !editingDest.trim()) return;
    setError(null);
    try {
      const updated = await api.updateQRCode(workspaceId, qr.id, {
        destination_url: editingDest.trim(),
      });
      setSavedQRs((prev) => prev.map((q) => (q.id === updated.id ? updated : q)));
      setEditingQRId(null);
    } catch (err) {
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : 'Failed to update QR destination.');
    }
  }

  async function handleDeleteQR(qrId: string) {
    if (!workspaceId) return;
    setError(null);
    try {
      await api.deleteQRCode(workspaceId, qrId);
      setSavedQRs((prev) => prev.filter((q) => q.id !== qrId));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Failed to delete QR code.');
    }
  }

  return (
    <div className="space-y-8">
      <div className="bg-[#FFFFFF] border border-[#E5E5E5] shadow-[0_1px_2px_rgba(17,17,17,0.03)] p-6 sm:p-10 space-y-6">
        <div className="flex flex-wrap items-baseline justify-between gap-2 pb-4 border-b border-[#E5E5E5]">
          <div>
            <h2 className="text-base sm:text-lg font-semibold tracking-[-0.02em] text-[#111111]">
              {workspaceId ? 'Dynamic QR Code Studio' : 'Generate a QR Code'}
            </h2>
            <p className="text-xs text-[#858585] mt-0.5">
              High-contrast ISO/IEC 18004 vector QR codes with instant SVG &amp; 1024px PNG export.
            </p>
          </div>
          <span className="font-mono text-xs text-[#858585]">EC Level M · Scannable</span>
        </div>

        <div className="grid grid-cols-1 lg:grid-cols-12 gap-8 items-start">
          {/* Controls */}
          <div className="lg:col-span-7 space-y-5">
            {links.length > 0 && (
              <div className="space-y-2">
                <label
                  htmlFor="qr-link-select"
                  className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
                >
                  Bind to an existing short link
                </label>
                <select
                  id="qr-link-select"
                  value={selectedLinkId}
                  onChange={(e) => {
                    const id = e.target.value;
                    setSelectedLinkId(id);
                    const found = links.find((l) => l.id === id);
                    if (found) setUrl(resolveQRTargetUrl(found.short_url, found.destination_url).url);
                  }}
                  className="editorial-input h-11 px-3.5 font-mono text-xs"
                >
                  <option value="">Create new short link from target URL…</option>
                  {links.map((l) => (
                    <option key={l.id} value={l.id}>
                      {l.short_url} — {l.title || l.destination_url}
                    </option>
                  ))}
                </select>
              </div>
            )}

            <div className="space-y-2">
              <label
                htmlFor="qr-target-url"
                className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
              >
                {selectedLinkId ? 'Bound Short URL' : 'Target URL'}
              </label>
              <input
                id="qr-target-url"
                type="url"
                value={url}
                disabled={Boolean(selectedLinkId)}
                onChange={(e) => setUrl(e.target.value)}
                placeholder="https://example.com/your-campaign"
                className="editorial-input h-12 px-4 text-sm font-mono disabled:bg-[#FAFAFA] disabled:text-[#858585]"
              />
            </div>

            {workspaceId && (
              <div className="space-y-2">
                <label
                  htmlFor="qr-title"
                  className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
                >
                  QR Label <span className="normal-case tracking-normal">(optional)</span>
                </label>
                <input
                  id="qr-title"
                  type="text"
                  maxLength={200}
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  placeholder="e.g. Packaging Insert — Fall 2026"
                  className="editorial-input h-11 px-3.5 text-sm"
                />
              </div>
            )}

            {/* Foreground Color & Module Style */}
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-5 pt-1">
              <div className="space-y-2">
                <span className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
                  Foreground Color
                </span>
                <div className="flex items-center gap-2 flex-wrap">
                  {COLOR_PRESETS.map((c) => (
                    <button
                      key={c.hex}
                      type="button"
                      title={c.name}
                      aria-label={`Color ${c.name}`}
                      onClick={() => setFgColor(c.hex)}
                      className={`w-8 h-8 border transition-transform ${
                        fgColor.toLowerCase() === c.hex.toLowerCase()
                          ? 'border-[#111111] ring-1 ring-[#111111] scale-105'
                          : 'border-[#E5E5E5]'
                      }`}
                      style={{ backgroundColor: c.hex }}
                    />
                  ))}
                  <input
                    type="text"
                    aria-label="Custom hex color"
                    value={fgColor}
                    onChange={(e) => setFgColor(e.target.value)}
                    maxLength={7}
                    className="editorial-input w-22 h-8 px-2 font-mono text-xs"
                  />
                </div>
              </div>

              <div className="space-y-2">
                <span className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
                  Module Style
                </span>
                <div className="inline-flex border border-[#E5E5E5] bg-[#FAFAFA] w-full">
                  <button
                    type="button"
                    onClick={() => setRounded(false)}
                    className={`flex-1 h-9 text-xs font-medium transition-colors ${
                      !rounded ? 'bg-[#111111] text-[#FFFFFF]' : 'text-[#858585] hover:text-[#111111]'
                    }`}
                  >
                    Sharp
                  </button>
                  <button
                    type="button"
                    onClick={() => setRounded(true)}
                    className={`flex-1 h-9 text-xs font-medium transition-colors ${
                      rounded ? 'bg-[#111111] text-[#FFFFFF]' : 'text-[#858585] hover:text-[#111111]'
                    }`}
                  >
                    Rounded
                  </button>
                </div>
              </div>
            </div>

            <label className="inline-flex items-center gap-2 text-xs text-[#4A4A4A] cursor-pointer pt-1">
              <input
                type="checkbox"
                checked={trackScans}
                onChange={(e) => setTrackScans(e.target.checked)}
                className="accent-[#111111]"
              />
              <span>
                Append <code className="font-mono text-[#111111]">?r=qr</code> scan attribution parameter
              </span>
            </label>

            <div className="bg-[#FAFAFA] border border-[#E5E5E5] px-3.5 py-2.5 text-xs">
              <span className="uppercase tracking-[0.08em] text-[#858585] mr-2">Encoded</span>
              <span className="font-mono text-[#111111] break-all">{encodedValue}</span>
            </div>

            {error && (
              <div role="alert" className="border border-[#B91C1C] bg-[#FEF2F2] px-4 py-3 text-xs text-[#991B1B]">
                {error}
              </div>
            )}
          </div>

          {/* Live QR Preview + Export / Save */}
          <div className="lg:col-span-5 flex flex-col items-center justify-center bg-[#FAFAFA] border border-[#E5E5E5] p-6 space-y-4">
            <QRCodePreview
              value={encodedValue}
              fgColor={safeHex}
              bgColor="#FFFFFF"
              rounded={rounded}
              size={216}
            />
            {workspaceId && (
              <button
                type="button"
                disabled={saving}
                onClick={() => void handleSaveDynamicQR()}
                className="editorial-btn-primary w-full h-10 text-xs font-medium disabled:opacity-50"
              >
                {saving ? 'Saving…' : 'Save Dynamic QR Code'}
              </button>
            )}
            <div className="flex items-center gap-2.5 w-full">
              <button
                type="button"
                onClick={() =>
                  downloadQRAsSVG(encodedValue, fileSlug, { fgColor: safeHex, rounded })
                }
                className={`${workspaceId ? 'editorial-btn-secondary' : 'editorial-btn-primary'} flex-1 h-10 text-xs font-medium`}
              >
                Download SVG
              </button>
              <button
                type="button"
                onClick={() =>
                  downloadQRAsPNG(encodedValue, fileSlug, { fgColor: safeHex, rounded })
                }
                className="editorial-btn-secondary flex-1 h-10 text-xs font-medium"
              >
                Download PNG
              </button>
            </div>
          </div>
        </div>
      </div>

      {/* Saved Dynamic QR Codes Inventory (Authenticated Workspace) */}
      {workspaceId && (
        <div className="bg-[#FFFFFF] border border-[#E5E5E5]">
          <div className="px-6 py-4 border-b border-[#E5E5E5] flex items-center justify-between">
            <span className="font-mono text-xs uppercase tracking-[0.08em] text-[#858585]">
              Saved Dynamic QR Codes ({savedQRs.length})
            </span>
            {loadingSaved && <span className="font-mono text-xs text-[#858585]">Loading…</span>}
          </div>

          {savedQRs.length === 0 ? (
            <div className="p-8 text-center text-xs text-[#858585]">
              No dynamic QR codes saved yet. Create one above to track scans and swap destinations anytime.
            </div>
          ) : (
            <div className="divide-y divide-[#E5E5E5]">
              {savedQRs.map((qr) => (
                <div key={qr.id} className="p-5 sm:p-6 flex flex-col sm:flex-row sm:items-center gap-5">
                  <QRCodePreview
                    value={resolveQRTargetUrl(qr.short_url, qr.destination_url).url}
                    fgColor={qr.fg_color}
                    bgColor={qr.bg_color}
                    rounded={qr.module_style === 'rounded'}
                    size={84}
                  />
                  <div className="flex-1 min-w-0 space-y-1.5">
                    <div className="flex flex-wrap items-center gap-2.5">
                      <span className="font-semibold text-sm text-[#111111]">
                        {qr.title || `/${qr.short_code}`}
                      </span>
                      <span className="font-mono text-xs text-[#858585]">{qr.short_url}?r=qr</span>
                      <span className="font-mono text-[11px] px-2 py-0.5 border border-[#E5E5E5] text-[#111111]">
                        {qr.scan_count.toLocaleString()} scans
                      </span>
                    </div>
                    {editingQRId === qr.id ? (
                      <div className="flex flex-col sm:flex-row gap-2 pt-1">
                        <input
                          type="url"
                          value={editingDest}
                          onChange={(e) => setEditingDest(e.target.value)}
                          className="editorial-input flex-1 h-9 px-3 text-xs font-mono"
                        />
                        <button
                          type="button"
                          onClick={() => void handleUpdateDestination(qr)}
                          className="editorial-btn-primary h-9 px-3.5 text-xs font-medium"
                        >
                          Save
                        </button>
                        <button
                          type="button"
                          onClick={() => setEditingQRId(null)}
                          className="editorial-btn-secondary h-9 px-3 text-xs font-medium"
                        >
                          Cancel
                        </button>
                      </div>
                    ) : (
                      <p className="text-xs text-[#858585] truncate">{qr.destination_url}</p>
                    )}
                  </div>
                  <div className="flex flex-wrap items-center gap-2 shrink-0">
                    <button
                      type="button"
                      onClick={() => {
                        setEditingQRId(qr.id);
                        setEditingDest(qr.destination_url);
                      }}
                      className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                    >
                      Edit URL
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        downloadQRAsSVG(`${qr.short_url}?r=qr`, `relay-qr-${qr.short_code}`, {
                          fgColor: qr.fg_color,
                          bgColor: qr.bg_color,
                          rounded: qr.module_style === 'rounded',
                        })
                      }
                      className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                    >
                      SVG
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        downloadQRAsPNG(`${qr.short_url}?r=qr`, `relay-qr-${qr.short_code}`, {
                          fgColor: qr.fg_color,
                          bgColor: qr.bg_color,
                          rounded: qr.module_style === 'rounded',
                        })
                      }
                      className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                    >
                      PNG
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleDeleteQR(qr.id)}
                      className="h-8 px-3 border border-[#E5E5E5] bg-[#FFFFFF] text-xs font-medium text-[#B91C1C] hover:border-[#B91C1C] transition-colors"
                    >
                      Delete
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
