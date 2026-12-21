import { useState, type FormEvent } from 'react';
import { api, ApiError } from '../../api/client';
import type { Link } from '../../types/api';

interface EditLinkModalProps {
  link: Link;
  onClose: () => void;
  onSaved: (updated: Link) => void;
}

export function EditLinkModal({ link, onClose, onSaved }: EditLinkModalProps) {
  const [destinationUrl, setDestinationUrl] = useState(link.destination_url);
  const [title, setTitle] = useState(link.title || '');
  const [tagsText, setTagsText] = useState((link.tags ?? []).join(', '));
  const [isActive, setIsActive] = useState(link.is_active);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setSaving(true);
    try {
      const tags = tagsText
        .split(',')
        .map((t) => t.trim())
        .filter(Boolean);
      const updated = await api.updateLink(link.id, {
        destination_url: destinationUrl.trim(),
        title: title.trim(),
        tags,
        is_active: isActive,
      });
      onSaved(updated);
      onClose();
    } catch (err) {
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : 'Failed to update link.');
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/40" role="dialog" aria-modal="true" aria-label="Edit short link">
      <div className="bg-[#FFFFFF] border border-[#111111] w-full max-w-lg p-6 sm:p-8 space-y-6">
        <div className="flex items-start justify-between gap-4 pb-4 border-b border-[#E5E5E5]">
          <div>
            <h2 className="text-lg font-semibold tracking-[-0.02em] text-[#111111]">Edit link</h2>
            <p className="font-mono text-xs text-[#858585] mt-0.5">{link.short_url}</p>
          </div>
          <button type="button" onClick={onClose} className="text-xs font-mono text-[#858585] hover:text-[#111111]">
            Close
          </button>
        </div>

        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="space-y-1.5">
            <label htmlFor="edit-dest-url" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              Destination URL
            </label>
            <input
              id="edit-dest-url"
              type="url"
              required
              value={destinationUrl}
              onChange={(e) => setDestinationUrl(e.target.value)}
              className="editorial-input h-11 px-3.5 text-sm font-mono"
            />
          </div>

          <div className="space-y-1.5">
            <label htmlFor="edit-title" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              Title (optional)
            </label>
            <input
              id="edit-title"
              type="text"
              maxLength={200}
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="e.g. Summer Launch Landing Page"
              className="editorial-input h-11 px-3.5 text-sm"
            />
          </div>

          <div className="space-y-1.5">
            <label htmlFor="edit-tags" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
              Tags <span className="normal-case tracking-normal">(comma-separated)</span>
            </label>
            <input
              id="edit-tags"
              type="text"
              value={tagsText}
              onChange={(e) => setTagsText(e.target.value)}
              placeholder="launch, newsletter, q4"
              className="editorial-input h-11 px-3.5 text-sm font-mono"
            />
          </div>

          <label className="inline-flex items-center gap-2 text-xs text-[#111111] cursor-pointer">
            <input
              type="checkbox"
              checked={isActive}
              onChange={(e) => setIsActive(e.target.checked)}
              className="accent-[#111111]"
            />
            <span>Active (redirects immediately when enabled)</span>
          </label>

          {error && (
            <div role="alert" className="border border-[#B91C1C] bg-[#FEF2F2] px-3.5 py-2.5 text-xs text-[#991B1B]">
              {error}
            </div>
          )}

          <div className="pt-2 flex items-center justify-end gap-2.5">
            <button type="button" onClick={onClose} className="editorial-btn-secondary h-10 px-5 text-xs font-medium">
              Cancel
            </button>
            <button type="submit" disabled={saving} className="editorial-btn-primary h-10 px-5 text-xs font-medium disabled:opacity-50">
              {saving ? 'Saving…' : 'Save changes'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
