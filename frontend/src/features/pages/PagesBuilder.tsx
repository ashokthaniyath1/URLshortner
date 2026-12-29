import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, ApiError } from '../../api/client';
import type { LandingPage, PageBlock } from '../../types/api';

interface PagesBuilderProps {
  workspaceId: string | null;
}

const DEFAULT_BLOCKS: PageBlock[] = [
  {
    id: 'blk_1',
    position: 0,
    block_type: 'link',
    label: 'Visit Website',
    url: 'https://example.com',
    body: '',
    is_visible: true,
  },
];

export function PagesBuilder({ workspaceId }: PagesBuilderProps) {
  const [pages, setPages] = useState<LandingPage[]>([]);
  const [loading, setLoading] = useState(false);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);

  // New page form
  const [newTitle, setNewTitle] = useState('');
  const [newSlug, setNewSlug] = useState('');
  const [newBio, setNewBio] = useState('');
  const [creating, setCreating] = useState(false);

  // Active editor draft
  const [draftTitle, setDraftTitle] = useState('');
  const [draftBio, setDraftBio] = useState('');
  const [draftTheme, setDraftTheme] = useState<'monochrome' | 'dark' | 'paper'>('monochrome');
  const [draftPublished, setDraftPublished] = useState(true);
  const [draftBlocks, setDraftBlocks] = useState<PageBlock[]>(DEFAULT_BLOCKS);
  const [saving, setSaving] = useState(false);

  const loadPages = useCallback(async () => {
    if (!workspaceId) return;
    setLoading(true);
    try {
      const list = await api.listPages(workspaceId);
      setPages(list);
      if (list.length > 0 && !selectedId) {
        selectPage(list[0]);
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Failed to load pages.');
    } finally {
      setLoading(false);
    }
  }, [workspaceId, selectedId]);

  useEffect(() => {
    void loadPages();
  }, [loadPages]);

  function selectPage(p: LandingPage) {
    setSelectedId(p.id);
    setDraftTitle(p.title);
    setDraftBio(p.bio);
    setDraftTheme(p.theme);
    setDraftPublished(p.is_published);
    setDraftBlocks(p.blocks.length > 0 ? p.blocks : []);
  }

  async function handleCreate(e: FormEvent) {
    e.preventDefault();
    if (!workspaceId || !newTitle.trim() || !newSlug.trim()) return;
    setError(null);
    setCreating(true);
    try {
      const created = await api.createPage(workspaceId, {
        title: newTitle.trim(),
        slug: newSlug.trim().toLowerCase(),
        bio: newBio.trim(),
        theme: 'monochrome',
        is_published: true,
        blocks: DEFAULT_BLOCKS,
      });
      setNewTitle('');
      setNewSlug('');
      setNewBio('');
      setPages((prev) => [created, ...prev]);
      selectPage(created);
    } catch (err) {
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : 'Failed to create page.');
    } finally {
      setCreating(false);
    }
  }

  async function handleSaveDraft() {
    if (!workspaceId || !selectedId) return;
    setError(null);
    setSaving(true);
    try {
      const updated = await api.updatePage(workspaceId, selectedId, {
        title: draftTitle.trim(),
        bio: draftBio.trim(),
        theme: draftTheme,
        is_published: draftPublished,
        blocks: draftBlocks.map((b, idx) => ({ ...b, position: idx })),
      });
      setPages((prev) => prev.map((p) => (p.id === updated.id ? updated : p)));
    } catch (err) {
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : 'Failed to save page.');
    } finally {
      setSaving(false);
    }
  }

  async function handleDelete(pageId: string) {
    if (!workspaceId) return;
    setError(null);
    try {
      await api.deletePage(workspaceId, pageId);
      const remaining = pages.filter((p) => p.id !== pageId);
      setPages(remaining);
      if (selectedId === pageId) {
        if (remaining[0]) selectPage(remaining[0]);
        else setSelectedId(null);
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Failed to delete page.');
    }
  }

  function addBlock(type: PageBlock['block_type']) {
    setDraftBlocks((prev) => [
      ...prev,
      {
        id: `blk_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
        position: prev.length,
        block_type: type,
        label: type === 'link' ? 'New Link' : type === 'heading' ? 'Section' : '',
        url: type === 'link' ? 'https://example.com' : '',
        body: type === 'text' ? 'Short description text.' : '',
        is_visible: true,
      },
    ]);
  }

  function moveBlock(idx: number, dir: -1 | 1) {
    const target = idx + dir;
    if (target < 0 || target >= draftBlocks.length) return;
    const next = [...draftBlocks];
    [next[idx], next[target]] = [next[target], next[idx]];
    setDraftBlocks(next);
  }

  const activePage = pages.find((p) => p.id === selectedId) ?? null;

  return (
    <div className="space-y-8">
      {/* Create New Page Card */}
      <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-6 sm:p-8 space-y-5">
        <div className="flex flex-wrap items-baseline justify-between gap-2 pb-4 border-b border-[#E5E5E5]">
          <div>
            <h2 className="text-lg font-semibold tracking-[-0.02em] text-[#111111]">Link-in-Bio Pages</h2>
            <p className="text-xs text-[#858585] mt-0.5">
              Publish fast mobile landing pages hosted at <span className="font-mono text-[#111111]">/p/your-slug</span>.
            </p>
          </div>
          <span className="font-mono text-xs text-[#858585]">
            {pages.length} {pages.length === 1 ? 'page' : 'pages'}
          </span>
        </div>

        <form onSubmit={handleCreate} className="grid grid-cols-1 md:grid-cols-12 gap-3 items-end">
          <div className="md:col-span-4 space-y-1.5">
            <label htmlFor="page-title" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              Page Title
            </label>
            <input
              id="page-title"
              type="text"
              required
              value={newTitle}
              onChange={(e) => setNewTitle(e.target.value)}
              placeholder="Acme Launch Hub"
              className="editorial-input h-11 px-3.5 text-sm"
            />
          </div>
          <div className="md:col-span-4 space-y-1.5">
            <label htmlFor="page-slug" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              Public Slug
            </label>
            <div className="flex items-stretch h-11 border border-[#E5E5E5] bg-[#FFFFFF]">
              <span className="px-3 bg-[#FAFAFA] border-r border-[#E5E5E5] font-mono text-xs text-[#858585] flex items-center">
                /p/
              </span>
              <input
                id="page-slug"
                type="text"
                required
                value={newSlug}
                onChange={(e) => setNewSlug(e.target.value)}
                placeholder="acme-links"
                className="w-full px-3 font-mono text-sm focus:outline-none"
              />
            </div>
          </div>
          <div className="md:col-span-2 space-y-1.5">
            <label htmlFor="page-bio" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              Bio
            </label>
            <input
              id="page-bio"
              type="text"
              value={newBio}
              onChange={(e) => setNewBio(e.target.value)}
              placeholder="Short tagline"
              className="editorial-input h-11 px-3 text-sm"
            />
          </div>
          <div className="md:col-span-2">
            <button
              type="submit"
              disabled={creating || !workspaceId}
              className="editorial-btn-primary w-full h-11 text-xs font-medium disabled:opacity-50"
            >
              {creating ? 'Creating…' : 'Create Page'}
            </button>
          </div>
        </form>

        {error && (
          <div role="alert" className="border border-[#B91C1C] bg-[#FEF2F2] px-4 py-3 text-xs text-[#991B1B]">
            {error}
          </div>
        )}
      </div>

      {/* Existing Pages Selector Strip */}
      {loading ? (
        <div className="bg-[#FFFFFF] border border-[#E5E5E5] p-8 text-center text-xs text-[#858585]">Loading pages…</div>
      ) : pages.length > 0 && (
        <div className="flex flex-wrap items-center gap-2.5">
          {pages.map((p) => (
            <button
              key={p.id}
              type="button"
              onClick={() => selectPage(p)}
              className={`h-10 px-4 text-xs font-medium border transition-colors flex items-center gap-2.5 ${
                selectedId === p.id
                  ? 'bg-[#111111] text-[#FFFFFF] border-[#111111]'
                  : 'bg-[#FFFFFF] text-[#111111] border-[#E5E5E5] hover:border-[#111111]'
              }`}
            >
              <span>{p.title}</span>
              <span className="font-mono text-[11px] opacity-70">/p/{p.slug}</span>
              <span className="font-mono text-[10px] opacity-70">({p.view_count} views)</span>
            </button>
          ))}
        </div>
      )}

      {/* Split-Pane Block Editor + Mobile Preview */}
      {activePage && (
        <div className="grid grid-cols-1 lg:grid-cols-12 gap-6 items-start">
          {/* Left: Block Editor */}
          <div className="lg:col-span-7 bg-[#FFFFFF] border border-[#E5E5E5] p-6 space-y-5">
            <div className="flex flex-wrap items-center justify-between gap-3 pb-4 border-b border-[#E5E5E5]">
              <div className="font-mono text-xs text-[#111111] break-all">{activePage.public_url}</div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => {
                    void navigator.clipboard?.writeText(activePage.public_url);
                    setCopiedId(activePage.id);
                    setTimeout(() => setCopiedId(null), 1400);
                  }}
                  className="editorial-btn-secondary h-8 px-3 text-xs font-medium"
                >
                  {copiedId === activePage.id ? 'Copied' : 'Copy URL'}
                </button>
                <button
                  type="button"
                  onClick={() => void handleDelete(activePage.id)}
                  className="h-8 px-3 border border-[#E5E5E5] text-xs font-medium text-[#B91C1C] hover:border-[#B91C1C]"
                >
                  Delete
                </button>
              </div>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
              <div className="space-y-1.5">
                <label className="block text-xs font-mono uppercase text-[#858585]">Title</label>
                <input
                  type="text"
                  value={draftTitle}
                  onChange={(e) => setDraftTitle(e.target.value)}
                  className="editorial-input h-10 px-3 text-sm"
                />
              </div>
              <div className="space-y-1.5">
                <label className="block text-xs font-mono uppercase text-[#858585]">Theme</label>
                <select
                  value={draftTheme}
                  onChange={(e) => setDraftTheme(e.target.value as 'monochrome' | 'dark' | 'paper')}
                  className="editorial-input h-10 px-3 text-sm"
                >
                  <option value="monochrome">Monochrome Light</option>
                  <option value="dark">Obsidian Dark</option>
                  <option value="paper">Warm Paper</option>
                </select>
              </div>
            </div>

            <div className="space-y-1.5">
              <label className="block text-xs font-mono uppercase text-[#858585]">Bio</label>
              <input
                type="text"
                value={draftBio}
                onChange={(e) => setDraftBio(e.target.value)}
                className="editorial-input h-10 px-3 text-sm"
              />
            </div>

            <label className="inline-flex items-center gap-2 text-xs text-[#111111] cursor-pointer">
              <input
                type="checkbox"
                checked={draftPublished}
                onChange={(e) => setDraftPublished(e.target.checked)}
                className="accent-[#111111]"
              />
              <span>Published (publicly accessible at /p/{activePage.slug})</span>
            </label>

            {/* Blocks */}
            <div className="space-y-3 pt-2 border-t border-[#E5E5E5]">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-mono text-xs uppercase tracking-[0.08em] text-[#858585]">
                  Blocks ({draftBlocks.length})
                </span>
                <div className="flex flex-wrap gap-1.5">
                  {(['link', 'heading', 'text', 'divider'] as const).map((t) => (
                    <button
                      key={t}
                      type="button"
                      onClick={() => addBlock(t)}
                      className="editorial-btn-secondary h-7 px-2.5 text-[11px] font-mono"
                    >
                      + {t}
                    </button>
                  ))}
                </div>
              </div>

              {draftBlocks.map((blk, idx) => (
                <div key={blk.id} className="border border-[#E5E5E5] bg-[#FAFAFA] p-3.5 space-y-2.5">
                  <div className="flex items-center justify-between">
                    <span className="font-mono text-[11px] uppercase text-[#858585]">{blk.block_type}</span>
                    <div className="flex items-center gap-1.5 text-xs font-mono">
                      <button type="button" onClick={() => moveBlock(idx, -1)} className="px-1.5 hover:text-[#111111] text-[#858585]">↑</button>
                      <button type="button" onClick={() => moveBlock(idx, 1)} className="px-1.5 hover:text-[#111111] text-[#858585]">↓</button>
                      <button
                        type="button"
                        onClick={() => setDraftBlocks((prev) => prev.filter((_, i) => i !== idx))}
                        className="px-1.5 text-[#B91C1C]"
                      >
                        ×
                      </button>
                    </div>
                  </div>
                  {(blk.block_type === 'link' || blk.block_type === 'heading') && (
                    <input
                      type="text"
                      value={blk.label}
                      onChange={(e) =>
                        setDraftBlocks((prev) =>
                          prev.map((item, i) => (i === idx ? { ...item, label: e.target.value } : item)),
                        )
                      }
                      placeholder="Label"
                      className="editorial-input h-9 px-3 text-xs bg-[#FFFFFF]"
                    />
                  )}
                  {blk.block_type === 'link' && (
                    <input
                      type="url"
                      value={blk.url}
                      onChange={(e) =>
                        setDraftBlocks((prev) =>
                          prev.map((item, i) => (i === idx ? { ...item, url: e.target.value } : item)),
                        )
                      }
                      placeholder="https://example.com"
                      className="editorial-input h-9 px-3 text-xs font-mono bg-[#FFFFFF]"
                    />
                  )}
                  {blk.block_type === 'text' && (
                    <textarea
                      rows={2}
                      value={blk.body}
                      onChange={(e) =>
                        setDraftBlocks((prev) =>
                          prev.map((item, i) => (i === idx ? { ...item, body: e.target.value } : item)),
                        )
                      }
                      className="editorial-input p-2.5 text-xs bg-[#FFFFFF]"
                    />
                  )}
                </div>
              ))}
            </div>

            <button
              type="button"
              disabled={saving}
              onClick={() => void handleSaveDraft()}
              className="editorial-btn-primary w-full h-10 text-xs font-medium disabled:opacity-50"
            >
              {saving ? 'Saving…' : 'Save & Publish Changes'}
            </button>
          </div>

          {/* Right: Live Mobile Frame Preview */}
          <div className="lg:col-span-5 flex justify-center">
            <div
              className={`w-full max-w-xs border-2 border-[#111111] p-6 min-h-[460px] flex flex-col justify-between ${
                draftTheme === 'dark'
                  ? 'bg-[#111111] text-[#FAFAFA]'
                  : draftTheme === 'paper'
                    ? 'bg-[#F5F3EE] text-[#111111]'
                    : 'bg-[#FAFAFA] text-[#111111]'
              }`}
            >
              <div className="space-y-4">
                <div>
                  <h3 className="text-xl font-bold tracking-[-0.03em]">{draftTitle || 'Untitled Page'}</h3>
                  {draftBio && <p className="text-xs opacity-70 mt-1">{draftBio}</p>}
                </div>
                <div className="space-y-2.5 pt-2">
                  {draftBlocks.map((b) =>
                    b.block_type === 'link' ? (
                      <div
                        key={b.id}
                        className={`px-4 py-3 text-xs font-semibold border ${
                          draftTheme === 'dark'
                            ? 'border-[#333333] bg-[#1A1A1A]'
                            : 'border-[#111111] bg-[#FFFFFF]'
                        }`}
                      >
                        {b.label || b.url || 'Link'}
                      </div>
                    ) : b.block_type === 'heading' ? (
                      <div key={b.id} className="font-mono text-[10px] uppercase tracking-[0.08em] opacity-60 pt-2">
                        {b.label}
                      </div>
                    ) : b.block_type === 'text' ? (
                      <p key={b.id} className="text-xs opacity-80 leading-relaxed">
                        {b.body}
                      </p>
                    ) : (
                      <hr key={b.id} className="border-t border-current opacity-15 my-2" />
                    ),
                  )}
                </div>
              </div>
              <div className="pt-8 font-mono text-[10px] opacity-50">powered by relay.</div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
