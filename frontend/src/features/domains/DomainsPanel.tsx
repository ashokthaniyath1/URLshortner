import { useCallback, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { CustomDomain } from '../../types/api';

interface DomainsPanelProps {
  workspaceId: string | null;
  maxDomains: number;
}

export function DomainsPanel({ workspaceId, maxDomains }: DomainsPanelProps) {
  const [domains, setDomains] = useState<CustomDomain[]>([]);
  const [loading, setLoading] = useState(false);
  const [hostname, setHostname] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [verifyingId, setVerifyingId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadDomains = useCallback(async () => {
    if (!workspaceId) {
      setDomains([]);
      return;
    }
    setLoading(true);
    try {
      setDomains(await api.listCustomDomains(workspaceId));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Failed to load custom domains.');
    } finally {
      setLoading(false);
    }
  }, [workspaceId]);

  useEffect(() => {
    void loadDomains();
  }, [loadDomains]);

  async function handleAdd(e: React.FormEvent) {
    e.preventDefault();
    if (!workspaceId || !hostname.trim()) return;
    setError(null);
    setSubmitting(true);
    try {
      await api.addCustomDomain(workspaceId, hostname.trim());
      setHostname('');
      await loadDomains();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not add custom domain.');
    } finally {
      setSubmitting(false);
    }
  }

  async function handleVerify(domainId: string) {
    if (!workspaceId) return;
    setError(null);
    setVerifyingId(domainId);
    try {
      const updated = await api.verifyCustomDomain(workspaceId, domainId);
      setDomains((prev) => prev.map((d) => (d.id === updated.id ? updated : d)));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'DNS verification failed.');
    } finally {
      setVerifyingId(null);
    }
  }

  async function handleDelete(domainId: string) {
    if (!workspaceId) return;
    setError(null);
    try {
      await api.deleteCustomDomain(workspaceId, domainId);
      await loadDomains();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Failed to delete domain.');
    }
  }

  return (
    <div className="space-y-8">
      <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 sm:p-8 space-y-6">
        <div className="flex flex-col sm:flex-row sm:items-baseline justify-between gap-2">
          <div>
            <h2 className="text-lg font-semibold tracking-[-0.02em] text-[#111111]">Custom domains</h2>
            <p className="text-xs text-[#858585] mt-1">
              Connect your own branded domain (e.g. <span className="font-mono text-[#111111]">go.brand.com</span>) via DNS TXT &amp; CNAME verification.
            </p>
          </div>
          <span className="font-mono text-xs text-[#858585]">
            {domains.length} / {maxDomains} used
          </span>
        </div>

        <form onSubmit={handleAdd} className="flex flex-col sm:flex-row gap-3">
          <input
            type="text"
            value={hostname}
            onChange={(e) => setHostname(e.target.value)}
            placeholder="go.yourdomain.com"
            aria-label="Custom domain hostname"
            className="editorial-input flex-1 h-11 px-3.5 text-sm font-mono"
            required
          />
          <button
            type="submit"
            disabled={submitting || !workspaceId}
            className="editorial-btn-primary h-11 px-6 text-xs font-medium tracking-[0.01em] disabled:opacity-50"
          >
            {submitting ? 'Adding…' : 'Add domain'}
          </button>
        </form>

        {error && (
          <div role="alert" className="border border-[#111111] bg-[#FAFAFA] px-4 py-3 text-xs text-[#111111]">
            {error}
          </div>
        )}
      </div>

      <div className="bg-[#FFFFFF] border border-[#E5E5E5]">
        <div className="px-6 py-4 border-b border-[#E5E5E5] flex items-center justify-between">
          <span className="text-xs font-mono uppercase tracking-[0.08em] text-[#858585]">
            Configured domains
          </span>
          {loading && <span className="text-xs font-mono text-[#858585]">Loading…</span>}
        </div>

        {domains.length === 0 ? (
          <div className="p-8 text-center text-xs text-[#858585]">
            No custom domains configured yet. Links default to <span className="font-mono text-[#111111]">relay.link/</span>.
          </div>
        ) : (
          <div className="divide-y divide-[#E5E5E5]">
            {domains.map((dom) => (
              <div key={dom.id} className="p-6 space-y-4">
                <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
                  <div className="flex items-center gap-3 flex-wrap">
                    <span className="font-mono text-sm font-semibold text-[#111111]">{dom.hostname}</span>
                    <span className="font-mono text-[11px] uppercase px-2 py-0.5 border border-[#E5E5E5] text-[#111111]">
                      DNS: {dom.dns_status}
                    </span>
                    <span className="font-mono text-[11px] uppercase px-2 py-0.5 border border-[#E5E5E5] text-[#858585]">
                      TLS: {dom.tls_status}
                    </span>
                  </div>
                  <div className="flex items-center gap-2">
                    {dom.dns_status !== 'verified' && (
                      <button
                        type="button"
                        onClick={() => void handleVerify(dom.id)}
                        disabled={verifyingId === dom.id}
                        className="editorial-btn-primary h-8 px-3.5 text-xs font-medium disabled:opacity-50"
                      >
                        {verifyingId === dom.id ? 'Checking DNS…' : 'Verify DNS'}
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => void handleDelete(dom.id)}
                      className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                    >
                      Remove
                    </button>
                  </div>
                </div>

                {dom.required_records && dom.required_records.length > 0 && dom.dns_status !== 'verified' && (
                  <div className="bg-[#FAFAFA] border border-[#E5E5E5] p-4 space-y-2">
                    <div className="text-[11px] font-mono uppercase tracking-[0.06em] text-[#858585]">
                      Add these DNS records at your registrar
                    </div>
                    <div className="overflow-x-auto">
                      <table className="w-full text-left font-mono text-xs">
                        <thead>
                          <tr className="text-[#858585] border-b border-[#E5E5E5]">
                            <th className="py-1.5 pr-4 font-normal">Type</th>
                            <th className="py-1.5 pr-4 font-normal">Host / Name</th>
                            <th className="py-1.5 font-normal">Value</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-[#E5E5E5] text-[#111111]">
                          {dom.required_records.map((rec) => (
                            <tr key={`${rec.type}-${rec.name}`}>
                              <td className="py-2 pr-4 font-semibold">{rec.type}</td>
                              <td className="py-2 pr-4 break-all">{rec.name}</td>
                              <td className="py-2 break-all">{rec.value}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
