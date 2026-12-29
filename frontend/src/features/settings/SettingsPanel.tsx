import { useState } from 'react';
import { ApiKeysPanel } from '../apikeys/ApiKeysPanel';
import type { User, WorkspaceSummary } from '../../types/api';

type SettingsTab = 'billing' | 'profile' | 'apikeys' | 'bulk';

interface SettingsPanelProps {
  user: User | null;
  workspace: WorkspaceSummary | null;
  onOpenBulkUpload: () => void;
}

function UsageBar({ label, used, limit }: { label: string; used: number; limit: number }) {
  const safeLimit = Math.max(1, limit);
  const pct = Math.min(100, Math.round((used / safeLimit) * 100));
  return (
    <div className="space-y-1.5">
      <div className="flex items-center justify-between text-xs font-mono">
        <span className="text-[#111111] font-medium font-sans">{label}</span>
        <span className="text-[#858585]">
          <strong className="text-[#111111]">{used}</strong> of {limit} used
        </span>
      </div>
      <div className="h-2 bg-[#FAFAFA] border border-[#E5E5E5] overflow-hidden">
        <div className="h-full bg-[#111111]" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

export function SettingsPanel({ user, workspace, onOpenBulkUpload }: SettingsPanelProps) {
  const [subTab, setSubTab] = useState<SettingsTab>('billing');

  return (
    <div className="space-y-6">
      <div className="border-b border-[#E5E5E5] flex flex-wrap items-center gap-6 text-sm">
        {(
          [
            ['billing', 'Billing & usage'],
            ['profile', 'Profile'],
            ['apikeys', 'API keys'],
            ['bulk', 'Bulk upload'],
          ] as const
        ).map(([key, label]) => (
          <button
            key={key}
            type="button"
            onClick={() => setSubTab(key)}
            className={`pb-3 transition-colors ${
              subTab === key
                ? 'text-[#111111] font-semibold border-b-2 border-[#111111]'
                : 'text-[#858585] hover:text-[#111111]'
            }`}
          >
            {label}
          </button>
        ))}
      </div>

      {subTab === 'billing' ? (
        <div className="space-y-6">
          <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 sm:p-8 space-y-6">
            <div className="flex flex-wrap items-baseline justify-between gap-2 pb-4 border-b border-[#E5E5E5]">
              <div>
                <h2 className="text-lg font-semibold tracking-[-0.02em] text-[#111111]">
                  Plan &amp; Monthly Usage
                </h2>
                <p className="text-xs text-[#858585] mt-0.5">
                  Organization: <span className="font-medium text-[#111111]">{workspace?.organization.name ?? 'Personal'}</span> · Period {workspace?.usage.period_ym ?? 'current'}
                </p>
              </div>
              <span className="font-mono text-xs uppercase px-2.5 py-1 border border-[#111111] text-[#111111]">
                {workspace?.organization.plan_tier ?? 'free'} plan
              </span>
            </div>

            {workspace ? (
              <div className="space-y-5">
                <UsageBar
                  label="Short Links"
                  used={workspace.usage.links_created}
                  limit={workspace.entitlements.monthly_links_limit}
                />
                <UsageBar
                  label="Custom Back-halves"
                  used={workspace.usage.custom_backhalves_used}
                  limit={workspace.entitlements.monthly_custom_backhalves_limit}
                />
                <UsageBar
                  label="Dynamic QR Codes"
                  used={workspace.usage.qr_codes_created}
                  limit={workspace.entitlements.monthly_qr_codes_limit}
                />
              </div>
            ) : (
              <p className="text-xs text-[#858585]">Workspace usage metrics will appear once loaded.</p>
            )}

            <div className="grid grid-cols-1 sm:grid-cols-3 gap-4 pt-4 border-t border-[#E5E5E5] text-xs">
              <div>
                <div className="font-mono uppercase tracking-[0.06em] text-[#858585]">Custom Domains</div>
                <div className="font-mono text-base font-semibold text-[#111111] mt-1">
                  {workspace?.entitlements.max_custom_domains ?? 1} included
                </div>
              </div>
              <div>
                <div className="font-mono uppercase tracking-[0.06em] text-[#858585]">Analytics Retention</div>
                <div className="font-mono text-base font-semibold text-[#111111] mt-1">
                  {workspace?.entitlements.analytics_retention_days ?? 30} days
                </div>
              </div>
              <div>
                <div className="font-mono uppercase tracking-[0.06em] text-[#858585]">Payment Method</div>
                <div className="text-sm font-medium text-[#111111] mt-1">No card on file</div>
              </div>
            </div>
          </div>
        </div>
      ) : subTab === 'profile' ? (
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 sm:p-8 space-y-5">
          <h2 className="text-lg font-semibold tracking-[-0.02em] text-[#111111]">Profile</h2>
          {user ? (
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-5 text-xs">
              <div className="space-y-1">
                <span className="font-mono uppercase tracking-[0.06em] text-[#858585]">Email Address</span>
                <div className="font-mono text-sm text-[#111111]">{user.email}</div>
              </div>
              <div className="space-y-1">
                <span className="font-mono uppercase tracking-[0.06em] text-[#858585]">Account Role</span>
                <div className="font-mono text-sm uppercase text-[#111111]">{user.role}</div>
              </div>
              <div className="space-y-1">
                <span className="font-mono uppercase tracking-[0.06em] text-[#858585]">User ID</span>
                <div className="font-mono text-xs text-[#858585] break-all">{user.id}</div>
              </div>
              <div className="space-y-1">
                <span className="font-mono uppercase tracking-[0.06em] text-[#858585]">Member Since</span>
                <div className="font-mono text-sm text-[#111111]">{user.created_at.slice(0, 10)}</div>
              </div>
            </div>
          ) : (
            <p className="text-xs text-[#858585]">Internal workspace profile details will appear once loaded.</p>
          )}
        </div>
      ) : subTab === 'apikeys' ? (
        <ApiKeysPanel />
      ) : (
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 sm:p-8 space-y-4">
          <h2 className="text-lg font-semibold tracking-[-0.02em] text-[#111111]">Bulk CSV Upload</h2>
          <p className="text-xs text-[#858585] max-w-xl leading-relaxed">
            Import up to 500 short links at once with optional custom aliases, titles, UTM parameters, and semicolon-separated tags.
          </p>
          <button
            type="button"
            onClick={onOpenBulkUpload}
            className="editorial-btn-primary h-10 px-5 text-xs font-medium"
          >
            Open Bulk CSV Upload
          </button>
        </div>
      )}
    </div>
  );
}
