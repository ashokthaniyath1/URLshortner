import { useState } from 'react';
import { CreateLinkForm } from '../links/CreateLinkForm';
import { QRCodePanel } from '../qr/QRCodePanel';
import type { Link, WorkspaceSummary } from '../../types/api';

interface HomePanelProps {
  workspace: WorkspaceSummary | null;
  links: Link[];
  isAuthenticated?: boolean;
  onLinkCreated: (link: Link) => void;
  onQRCreated: () => void;
  onNavigate: (section: 'links' | 'qr' | 'analytics' | 'domains' | 'integrations' | 'settings') => void;
  onEditLink: (link: Link) => void;
}

export function HomePanel({
  workspace,
  links,
  isAuthenticated = true,
  onLinkCreated,
  onQRCreated,
  onNavigate,
  onEditLink,
}: HomePanelProps) {
  const [mode, setMode] = useState<'link' | 'qr'>('link');

  const totalClicks = links.reduce((sum, l) => sum + l.click_count, 0);
  const linksLeft = workspace
    ? Math.max(0, workspace.entitlements.monthly_links_limit - workspace.usage.links_created)
    : null;
  const qrLeft = workspace
    ? Math.max(0, workspace.entitlements.monthly_qr_codes_limit - workspace.usage.qr_codes_created)
    : null;

  return (
    <div className="space-y-8">
      {/* Header + Quick-Create Switcher */}
      <div className="text-center space-y-4 pt-2">
        <h1 className="text-2xl sm:text-3xl font-bold tracking-[-0.03em] text-[#111111]">
          What do you want to create?
        </h1>
        <div className="inline-flex border border-[#E5E5E5] bg-[#FFFFFF]">
          <button
            type="button"
            onClick={() => setMode('link')}
            className={`h-9 px-5 text-xs font-medium transition-colors ${
              mode === 'link' ? 'bg-[#111111] text-[#FFFFFF]' : 'text-[#858585] hover:text-[#111111]'
            }`}
          >
            Short link
          </button>
          <button
            type="button"
            onClick={() => setMode('qr')}
            className={`h-9 px-5 text-xs font-medium border-l border-[#E5E5E5] transition-colors ${
              mode === 'qr' ? 'bg-[#111111] text-[#FFFFFF]' : 'text-[#858585] hover:text-[#111111]'
            }`}
          >
            QR Code
          </button>
        </div>
      </div>

      {/* Main Create Card */}
      <div className="space-y-2.5">
        {mode === 'link' ? (
          <CreateLinkForm
            isAuthenticated={isAuthenticated}
            onCreated={onLinkCreated}
            onViewDetails={() => onNavigate('links')}
          />
        ) : (
          <QRCodePanel
            workspaceId={workspace?.workspace.id ?? null}
            links={links}
            onSaved={onQRCreated}
          />
        )}
        {workspace && (
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs font-mono text-[#858585] px-1">
            <span>
              Plan: <strong className="text-[#111111] uppercase">{workspace.organization.plan_tier}</strong>
            </span>
            <span>
              {mode === 'link'
                ? `${linksLeft} of ${workspace.entitlements.monthly_links_limit} links left this month`
                : `${qrLeft} of ${workspace.entitlements.monthly_qr_codes_limit} QR codes left this month`}
            </span>
          </div>
        )}
      </div>

      {/* Connect your tools bar */}
      <div className="flex justify-center">
        <button
          type="button"
          onClick={() => onNavigate('integrations')}
          className="editorial-btn-secondary h-10 px-6 text-xs font-medium inline-flex items-center gap-2"
        >
          <span>Connect your tools</span>
          <span aria-hidden="true">→</span>
        </button>
      </div>

      {/* 2-Column Command Summary Cards */}
      <div className="grid grid-cols-1 md:grid-cols-2 gap-6">
        {/* Card 1: Engagements Summary */}
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 space-y-5 flex flex-col justify-between">
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="font-mono text-xs uppercase tracking-[0.08em] text-[#858585]">
                Engagements
              </span>
              <span className="font-mono text-xs text-[#858585]">Last 30 days</span>
            </div>
            <div className="text-4xl font-bold font-mono tracking-[-0.03em] text-[#111111]">
              {totalClicks.toLocaleString()}
            </div>
            <p className="text-xs text-[#858585]">
              Across {links.length} active {links.length === 1 ? 'link' : 'links'} in{' '}
              <span className="text-[#111111] font-medium">
                {workspace?.workspace.name ?? 'your workspace'}
              </span>
              .
            </p>
          </div>
          <div className="pt-2 flex items-center justify-between border-t border-[#E5E5E5]">
            <button
              type="button"
              onClick={() => onNavigate('analytics')}
              className="editorial-btn-secondary h-9 px-4 text-xs font-medium"
            >
              View Analytics →
            </button>
            <button
              type="button"
              onClick={() => onNavigate('domains')}
              className="text-xs font-mono text-[#858585] hover:text-[#111111] underline underline-offset-4"
            >
              Manage domains
            </button>
          </div>
        </div>

        {/* Card 2: Dynamic Redirect Spotlight */}
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 space-y-5 flex flex-col justify-between">
          <div className="space-y-2">
            <span className="font-mono text-[10px] uppercase tracking-[0.08em] px-2 py-0.5 border border-[#111111] text-[#111111] inline-block">
              Dynamic Redirects
            </span>
            <h3 className="text-lg font-semibold tracking-[-0.02em] text-[#111111]">
              New destination. Same short link.
            </h3>
            <p className="text-xs text-[#858585] leading-relaxed">
              Update where any short link or printed QR code redirects without changing the URL. Redis edge cache invalidates immediately.
            </p>
          </div>
          <div className="pt-2 flex items-center justify-between border-t border-[#E5E5E5]">
            {links[0] ? (
              <button
                type="button"
                onClick={() => onEditLink(links[0])}
                className="editorial-btn-primary h-9 px-4 text-xs font-medium"
              >
                Edit /{links[0].short_code}
              </button>
            ) : (
              <button
                type="button"
                onClick={() => setMode('link')}
                className="editorial-btn-primary h-9 px-4 text-xs font-medium"
              >
                Create first link
              </button>
            )}
            <button
              type="button"
              onClick={() => onNavigate('links')}
              className="text-xs font-mono text-[#858585] hover:text-[#111111] underline underline-offset-4"
            >
              All links
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
