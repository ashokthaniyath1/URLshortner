import { useMemo, useState, type FormEvent } from 'react';
import { api, ApiError } from '../../api/client';
import { formatDisplayShortUrl, resolveQRTargetUrl } from '../../lib/format';
import { downloadQRAsPNG, downloadQRAsSVG } from '../../lib/qrcode';
import { QRCodePreview } from '../qr/QRCodePanel';
import type { CreateLinkInput, Link, UTMParams } from '../../types/api';

interface CreateLinkFormProps {
  isAuthenticated: boolean;
  onCreated: (link: Link) => void;
  onViewDetails?: (link: Link) => void;
}

const EMPTY_UTM: UTMParams = {
  utm_source: '',
  utm_medium: '',
  utm_campaign: '',
  utm_term: '',
};

export function buildTrackedPreview(baseUrl: string, utm: UTMParams): string {
  const trimmed = baseUrl.trim();
  if (!trimmed) return '';
  try {
    const parsed = new URL(trimmed);
    for (const [k, v] of Object.entries(utm)) {
      if (v.trim()) parsed.searchParams.set(k, v.trim());
    }
    return parsed.toString();
  } catch {
    return trimmed;
  }
}

export function CreateLinkForm({ isAuthenticated, onCreated, onViewDetails }: CreateLinkFormProps) {
  const [destinationUrl, setDestinationUrl] = useState('');
  const [customSlug, setCustomSlug] = useState('');
  const [title, setTitle] = useState('');
  const [expiresIn, setExpiresIn] = useState<CreateLinkInput['expires_in']>(
    isAuthenticated ? 'never' : '90d',
  );
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [utm, setUtm] = useState<UTMParams>(EMPTY_UTM);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<{ code: string; message: string; field?: string } | null>(null);
  const [lastCreated, setLastCreated] = useState<Link | null>(null);
  const [copied, setCopied] = useState(false);
  const [showQr, setShowQr] = useState(false);

  const previewUrl = useMemo(() => buildTrackedPreview(destinationUrl, utm), [destinationUrl, utm]);
  const hasAnyUtm = Object.values(utm).some((v) => v.trim().length > 0);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);

    let normalizedDest = destinationUrl.trim();
    if (!normalizedDest) {
      setError({
        code: 'DESTINATION_REQUIRED',
        message: 'Paste a long destination URL (e.g. https://example.com/page) above.',
        field: 'destination_url',
      });
      return;
    }
    if (!/^https?:\/\//i.test(normalizedDest)) {
      normalizedDest = `https://${normalizedDest}`;
    }

    const trimmedSlug = customSlug.trim();
    if (trimmedSlug && (trimmedSlug.includes('://') || trimmedSlug.includes('/'))) {
      setError({
        code: 'INVALID_CUSTOM_ALIAS',
        message: 'Custom alias should only be the short back-half (e.g. bottle-bag), not a full URL.',
        field: 'custom_slug',
      });
      return;
    }

    setSubmitting(true);
    try {
      const payload: CreateLinkInput = {
        destination_url: normalizedDest,
        expires_in: isAuthenticated ? expiresIn : '90d',
      };
      if (trimmedSlug) payload.custom_slug = trimmedSlug;
      if (title.trim()) payload.title = title.trim();
      if (hasAnyUtm) payload.utm = utm;

      const created = await api.createLink(payload);
      setLastCreated(created);
      setShowQr(false);
      setDestinationUrl('');
      setCustomSlug('');
      setTitle('');
      setUtm(EMPTY_UTM);
      onCreated(created);
    } catch (err) {
      if (err instanceof ApiError) {
        setError({ code: err.code, message: err.message, field: err.field });
      } else {
        setError({ code: 'NETWORK_ERROR', message: 'Could not reach the API server.' });
      }
    } finally {
      setSubmitting(false);
    }
  }

  async function copyShortUrl(url: string) {
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    } catch {
      // ignore clipboard errors in headless environments
    }
  }

  return (
    <div className="bg-[#FFFFFF] border border-[#E5E5E5] shadow-[0_1px_2px_rgba(17,17,17,0.03)] p-6 sm:p-10 space-y-6">
      {/* Container Header */}
      <div className="flex flex-wrap items-baseline justify-between gap-2 pb-4 border-b border-[#E5E5E5]">
        <h2 className="text-base sm:text-lg font-semibold tracking-[-0.02em] text-[#111111]">
          Shorten a URL
        </h2>
        <span className="font-mono text-xs text-[#858585]">
          {isAuthenticated
            ? expiresIn === 'never'
              ? 'Permanent link'
              : `Expires in ${expiresIn}`
            : '90-day expiry · anonymous'}
        </span>
      </div>

      <form onSubmit={handleSubmit} noValidate className="space-y-5">
        {/* Destination URL Input */}
        <div className="space-y-2">
          <label
            htmlFor="dest-url"
            className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
          >
            Destination URL
          </label>
          <input
            id="dest-url"
            type="url"
            required
            maxLength={2048}
            value={destinationUrl}
            onChange={(e) => {
              setDestinationUrl(e.target.value);
              if (error) setError(null);
            }}
            placeholder="https://example.com/your-long-destination-url"
            className="editorial-input h-12 px-4 text-sm"
          />
        </div>

        {/* Custom Alias Prefix + Expiry + Black Shorten Button */}
        <div className="grid grid-cols-1 md:grid-cols-12 gap-3 items-end">
          <div className={isAuthenticated ? 'md:col-span-6 space-y-2' : 'md:col-span-8 space-y-2'}>
            <label
              htmlFor="custom-slug"
              className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
            >
              Custom Alias <span className="normal-case tracking-normal">(optional)</span>
            </label>
            <div className="flex items-stretch h-12 border border-[#E5E5E5] bg-[#FFFFFF] focus-within:border-[#111111] transition-colors">
              <span className="px-3.5 bg-[#FAFAFA] border-r border-[#E5E5E5] font-mono text-xs sm:text-sm text-[#858585] flex items-center select-none shrink-0">
                relay.link/
              </span>
              <input
                id="custom-slug"
                type="text"
                maxLength={32}
                value={customSlug}
                onChange={(e) => {
                  setCustomSlug(e.target.value);
                  if (error) setError(null);
                }}
                placeholder="custom-alias"
                className="w-full h-full px-3.5 bg-transparent font-mono text-sm text-[#111111] placeholder:text-[#858585] focus:outline-none min-w-0"
              />
            </div>
          </div>

          {isAuthenticated && (
            <div className="md:col-span-3 space-y-2">
              <label
                htmlFor="expires-in"
                className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
              >
                Expiry
              </label>
              <select
                id="expires-in"
                value={expiresIn}
                onChange={(e) => setExpiresIn(e.target.value as CreateLinkInput['expires_in'])}
                className="editorial-input h-12 px-3.5 text-sm"
              >
                <option value="never">No expiry</option>
                <option value="24h">24 hours</option>
                <option value="7d">7 days</option>
                <option value="30d">30 days</option>
                <option value="90d">90 days</option>
              </select>
            </div>
          )}

          <div className={isAuthenticated ? 'md:col-span-3' : 'md:col-span-4'}>
            <button
              type="submit"
              disabled={submitting}
              className="editorial-btn-primary w-full h-12 px-6 text-sm font-medium tracking-[-0.01em] disabled:opacity-50"
            >
              {submitting ? 'Shortening…' : 'Shorten'}
            </button>
          </div>
        </div>

        {/* Collapsible Advanced Options (UTM Builder + Optional Title) */}
        <div className="pt-4 border-t border-[#E5E5E5] space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <button
              type="button"
              onClick={() => setAdvancedOpen((v) => !v)}
              aria-expanded={advancedOpen}
              className="inline-flex items-center gap-2 text-xs font-medium text-[#111111] hover:text-[#4A4A4A] transition-colors"
            >
              <span className="font-mono text-sm leading-none">{advancedOpen ? '−' : '+'}</span>
              <span>Advanced Options</span>
              {(hasAnyUtm || title.trim()) && (
                <span className="font-mono text-[11px] px-1.5 py-0.5 bg-[#111111] text-[#FFFFFF]">
                  ACTIVE
                </span>
              )}
            </button>

            <span className="text-xs text-[#858585]">
              {isAuthenticated
                ? 'UTM parameters & custom titles'
                : 'Sign in for permanent links & analytics'}
            </span>
          </div>

          {advancedOpen && (
            <div className="bg-[#FAFAFA] border border-[#E5E5E5] p-5 space-y-4">
              {isAuthenticated && (
                <div className="space-y-1.5">
                  <label
                    htmlFor="link-title"
                    className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
                  >
                    Link Label (optional)
                  </label>
                  <input
                    id="link-title"
                    type="text"
                    maxLength={200}
                    value={title}
                    onChange={(e) => setTitle(e.target.value)}
                    placeholder="e.g. Q4 Product Launch"
                    className="editorial-input h-10 px-3 text-xs"
                  />
                </div>
              )}

              <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
                {(
                  [
                    ['utm_source', 'utm_source', 'newsletter'],
                    ['utm_medium', 'utm_medium', 'email'],
                    ['utm_campaign', 'utm_campaign', 'launch_2026'],
                    ['utm_term', 'utm_term', 'shortener'],
                  ] as const
                ).map(([key, label, placeholder]) => (
                  <div key={key} className="space-y-1.5">
                    <label
                      htmlFor={key}
                      className="block font-mono text-xs text-[#858585]"
                    >
                      {label}
                    </label>
                    <input
                      id={key}
                      type="text"
                      value={utm[key]}
                      onChange={(e) => setUtm((prev) => ({ ...prev, [key]: e.target.value }))}
                      placeholder={placeholder}
                      className="editorial-input h-10 px-3 text-xs font-mono"
                    />
                  </div>
                ))}
              </div>

              <div className="bg-[#FFFFFF] border border-[#E5E5E5] px-3.5 py-2.5 text-xs">
                <span className="uppercase tracking-[0.08em] text-[#858585] mr-2">Preview</span>
                <span data-testid="utm-preview" className="font-mono text-[#111111] break-all">
                  {previewUrl || 'Enter a destination URL above to preview tracked parameters.'}
                </span>
              </div>
            </div>
          )}
        </div>

        {/* Structured Error Feedback */}
        {error && (
          <div
            role="alert"
            className="border border-[#B91C1C] bg-[#FEF2F2] px-4 py-3 text-xs text-[#991B1B] flex flex-col sm:flex-row sm:items-center gap-1 sm:gap-3"
          >
            <span className="font-mono font-semibold shrink-0">{error.code}</span>
            <span>{error.message}</span>
          </div>
        )}

        {/* Centered "Your link is ready!" Success Modal */}
        {lastCreated && (
          <div
            className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/45"
            role="dialog"
            aria-modal="true"
            aria-label="Your link is ready"
          >
            <div className="bg-[#FFFFFF] border border-[#111111] w-full max-w-lg p-6 sm:p-8 space-y-6 shadow-[0_12px_32px_rgba(17,17,17,0.14)]">
              <div className="flex items-center justify-between gap-4">
                <h3 className="text-xl font-bold tracking-[-0.03em] text-[#111111]">
                  Your link is ready!
                </h3>
                <button
                  type="button"
                  aria-label="Close modal"
                  onClick={() => setLastCreated(null)}
                  className="w-8 h-8 inline-flex items-center justify-center text-[#858585] hover:text-[#111111] font-mono text-lg leading-none"
                >
                  ×
                </button>
              </div>

              {/* Highlighted Short URL Box */}
              <div className="bg-[#FAFAFA] border border-[#E5E5E5] p-6 text-center space-y-4">
                <a
                  href={lastCreated.short_url}
                  target="_blank"
                  rel="noreferrer"
                  className="block font-sans text-xl sm:text-2xl font-bold tracking-[-0.02em] text-[#111111] hover:underline underline-offset-4 break-all"
                >
                  {formatDisplayShortUrl(lastCreated.short_url, lastCreated.short_code)}
                </a>

                <div className="flex flex-wrap items-center justify-center gap-2.5">
                  {onViewDetails && (
                    <button
                      type="button"
                      onClick={() => {
                        const target = lastCreated;
                        setLastCreated(null);
                        onViewDetails(target);
                      }}
                      className="editorial-btn-secondary h-10 px-4 text-xs font-medium inline-flex items-center gap-2"
                    >
                      <svg className="w-3.5 h-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
                        <path d="M4 20V10M10 20V4M16 20v-7M22 20H2" />
                      </svg>
                      <span>View link details</span>
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => setShowQr((v) => !v)}
                    className="editorial-btn-secondary h-10 px-4 text-xs font-medium"
                  >
                    {showQr ? 'Hide QR' : 'QR Code'}
                  </button>
                  <button
                    type="button"
                    onClick={() => copyShortUrl(lastCreated.short_url)}
                    className="editorial-btn-primary h-10 px-5 text-xs font-medium inline-flex items-center gap-2"
                  >
                    <svg className="w-3.5 h-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
                      <rect x="9" y="9" width="13" height="13" />
                      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
                    </svg>
                    <span>{copied ? 'Copied!' : 'Copy link'}</span>
                  </button>
                </div>

                {showQr && (() => {
                  const qrTarget = resolveQRTargetUrl(lastCreated.short_url, lastCreated.destination_url);
                  return (
                    <div className="pt-4 mt-4 border-t border-[#E5E5E5] flex flex-col sm:flex-row items-center justify-center gap-5 text-left">
                      <QRCodePreview value={qrTarget.url} size={148} />
                      <div className="space-y-2 text-center sm:text-left">
                        <div className="font-mono text-xs text-[#111111] font-semibold">
                          Scannable QR for /{lastCreated.short_code}
                        </div>
                        <p className="text-xs text-[#858585] max-w-xs">
                          {qrTarget.isLocalFallback
                            ? 'Local dev mode: encodes destination URL directly so your phone can scan and open it right now.'
                            : 'Includes ?r=qr scan attribution for dynamic tracking.'}
                        </p>
                        <div className="flex items-center justify-center sm:justify-start gap-2 pt-1">
                          <button
                            type="button"
                            onClick={() =>
                              downloadQRAsSVG(qrTarget.url, `relay-qr-${lastCreated.short_code}`)
                            }
                            className="editorial-btn-primary h-8 px-3.5 text-xs font-medium"
                          >
                            Download SVG
                          </button>
                          <button
                            type="button"
                            onClick={() =>
                              downloadQRAsPNG(qrTarget.url, `relay-qr-${lastCreated.short_code}`)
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

              {/* Destination & Expiry Footer */}
              <div className="border border-[#E5E5E5] px-4 py-3 flex items-center justify-between gap-3 text-xs">
                <div className="min-w-0">
                  <div className="font-mono text-[10px] uppercase tracking-[0.08em] text-[#858585]">
                    Destination
                  </div>
                  <p className="text-[#111111] truncate">{lastCreated.destination_url}</p>
                </div>
                {lastCreated.expires_at && (
                  <span className="font-mono text-[11px] text-[#858585] shrink-0">
                    expires {lastCreated.expires_at.slice(0, 10)}
                  </span>
                )}
              </div>
            </div>
          </div>
        )}
      </form>
    </div>
  );
}
