import { useEffect, useState, type FormEvent } from 'react';
import { api, ApiError } from '../../api/client';
import type { APIKey, APIKeyScope, CreatedAPIKeyResponse } from '../../types/api';

const ALL_SCOPES: APIKeyScope[] = [
  'links:read',
  'links:write',
  'analytics:read',
  'domains:read',
  'domains:write',
];

export function ApiKeysPanel() {
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [loading, setLoading] = useState(true);
  const [label, setLabel] = useState('');
  const [scopes, setScopes] = useState<APIKeyScope[]>(['links:read', 'links:write']);
  const [newlyCreated, setNewlyCreated] = useState<CreatedAPIKeyResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  async function refresh() {
    setLoading(true);
    try {
      const list = await api.listApiKeys();
      setKeys(list);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Failed to load API keys.');
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void refresh();
  }, []);

  function toggleScope(sc: APIKeyScope) {
    setScopes((prev) => (prev.includes(sc) ? prev.filter((x) => x !== sc) : [...prev, sc]));
  }

  async function handleCreate(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (!label.trim()) {
      setError('Key label is required.');
      return;
    }
    if (scopes.length === 0) {
      setError('Select at least one scope.');
      return;
    }
    try {
      const created = await api.createApiKey(label.trim(), scopes);
      setNewlyCreated(created);
      setLabel('');
      await refresh();
    } catch (err) {
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : 'Failed to create API key.');
    }
  }

  async function handleRevoke(id: string) {
    try {
      await api.revokeApiKey(id);
      await refresh();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Failed to revoke API key.');
    }
  }

  async function copyToken(tok: string) {
    try {
      await navigator.clipboard.writeText(tok);
      setCopied(true);
      setTimeout(() => setCopied(false), 1400);
    } catch {
      // ignore
    }
  }

  return (
    <div className="bg-[#FFFFFF] border border-[#E5E5E5] shadow-[0_1px_2px_rgba(17,17,17,0.03)] p-6 sm:p-8 space-y-6">
      <div className="pb-4 border-b border-[#E5E5E5]">
        <h2 className="text-base font-semibold tracking-[-0.02em] text-[#111111]">Scoped API Keys</h2>
        <p className="text-xs text-[#858585] mt-1">
          Plaintext API tokens are shown once at creation; only SHA-256 hashes are stored.
        </p>
      </div>

      <form onSubmit={handleCreate} className="bg-[#FAFAFA] border border-[#E5E5E5] p-5 space-y-4">
        <div className="grid grid-cols-1 md:grid-cols-12 gap-4 items-end">
          <div className="md:col-span-5 space-y-1.5">
            <label
              htmlFor="api-key-label"
              className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]"
            >
              Key label
            </label>
            <input
              id="api-key-label"
              type="text"
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              placeholder="CI Publisher / Marketing CMS"
              className="editorial-input h-10 px-3 text-xs"
            />
          </div>
          <div className="md:col-span-4 space-y-1.5">
            <span className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              Scopes
            </span>
            <div className="flex flex-wrap items-center gap-3 h-10">
              {ALL_SCOPES.map((sc) => (
                <label key={sc} className="inline-flex items-center gap-1.5 text-xs font-mono text-[#111111] cursor-pointer">
                  <input
                    type="checkbox"
                    checked={scopes.includes(sc)}
                    onChange={() => toggleScope(sc)}
                    className="accent-[#111111]"
                  />
                  {sc}
                </label>
              ))}
            </div>
          </div>
          <div className="md:col-span-3">
            <button type="submit" className="editorial-btn-primary w-full h-10 text-xs font-medium">
              Generate Key
            </button>
          </div>
        </div>
      </form>

      {error && (
        <div role="alert" className="border border-[#B91C1C] bg-[#FEF2F2] p-3 text-xs text-[#991B1B]">
          {error}
        </div>
      )}

      {newlyCreated && (
        <div className="border border-[#111111] bg-[#FAFAFA] p-4 space-y-2.5">
          <div className="flex items-center justify-between text-xs">
            <span className="font-semibold text-[#111111]">
              Copy your API key now — it will never be displayed again.
            </span>
            <button type="button" onClick={() => setNewlyCreated(null)} className="underline text-[#858585] hover:text-[#111111]">
              Dismiss
            </button>
          </div>
          <div className="flex flex-col sm:flex-row gap-2">
            <code className="flex-1 px-3 py-2 bg-[#FFFFFF] border border-[#E5E5E5] font-mono text-xs text-[#111111] break-all">
              {newlyCreated.token}
            </code>
            <button
              type="button"
              onClick={() => copyToken(newlyCreated.token)}
              className="editorial-btn-primary h-9 px-4 text-xs font-medium shrink-0"
            >
              {copied ? 'Copied' : 'Copy Token'}
            </button>
          </div>
        </div>
      )}

      <div className="overflow-x-auto border border-[#E5E5E5]">
        <table className="w-full text-left border-collapse text-xs">
          <thead>
            <tr className="bg-[#FAFAFA] border-b border-[#E5E5E5] text-[#858585] uppercase tracking-[0.06em]">
              <th className="py-3 px-4 font-medium">Label</th>
              <th className="py-3 px-4 font-medium">Prefix</th>
              <th className="py-3 px-4 font-medium">Scopes</th>
              <th className="py-3 px-4 font-medium">Status</th>
              <th className="py-3 px-4 font-medium text-right">Action</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-[#E5E5E5]">
            {loading ? (
              <tr>
                <td colSpan={5} className="py-8 text-center text-[#858585]">
                  Loading keys…
                </td>
              </tr>
            ) : keys.length === 0 ? (
              <tr>
                <td colSpan={5} className="py-8 text-center text-[#858585]">
                  No API keys created yet.
                </td>
              </tr>
            ) : (
              keys.map((k) => (
                <tr key={k.id}>
                  <td className="py-3 px-4 font-medium text-[#111111]">{k.label}</td>
                  <td className="py-3 px-4 font-mono text-[#111111]">{k.key_prefix}…</td>
                  <td className="py-3 px-4">
                    <div className="flex flex-wrap gap-1.5">
                      {k.scopes.map((sc) => (
                        <span key={sc} className="px-1.5 py-0.5 border border-[#E5E5E5] bg-[#FAFAFA] font-mono text-[#4A4A4A]">
                          {sc}
                        </span>
                      ))}
                    </div>
                  </td>
                  <td className="py-3 px-4">
                    {k.revoked_at ? (
                      <span className="font-mono uppercase text-[11px] text-[#B91C1C]">Revoked</span>
                    ) : (
                      <span className="font-mono uppercase text-[11px] text-[#111111]">Active</span>
                    )}
                  </td>
                  <td className="py-3 px-4 text-right">
                    {!k.revoked_at ? (
                      <button
                        type="button"
                        onClick={() => handleRevoke(k.id)}
                        className="px-3 py-1 border border-[#E5E5E5] text-[#B91C1C] hover:border-[#B91C1C] transition-colors"
                      >
                        Revoke
                      </button>
                    ) : (
                      <span className="text-[#858585]">—</span>
                    )}
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
