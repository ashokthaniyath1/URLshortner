import { useState, type ChangeEvent } from 'react';
import { api, ApiError } from '../../api/client';
import type { BulkUploadJob } from '../../types/api';

const CSV_TEMPLATE = [
  'destination_url,custom_slug,title,utm_source,utm_medium,utm_campaign,tags',
  'https://example.com/product,prod-launch,Product Launch,newsletter,email,q4_launch,release;email',
  'https://example.com/docs,,Developer Docs,github,readme,onboarding,docs',
].join('\n');

interface BulkUploadModalProps {
  workspaceId: string | null;
  onClose: () => void;
  onComplete: () => void;
}

export function BulkUploadModal({ workspaceId, onClose, onComplete }: BulkUploadModalProps) {
  const [filename, setFilename] = useState('bulk-links.csv');
  const [csvContent, setCsvContent] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<BulkUploadJob | null>(null);

  function handleDownloadTemplate() {
    const blob = new Blob([CSV_TEMPLATE], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'relay-bulk-template.csv';
    a.click();
    URL.revokeObjectURL(url);
  }

  async function handleFileChange(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    setFilename(file.name);
    setCsvContent(await file.text());
  }

  async function handleUpload() {
    if (!workspaceId || !csvContent.trim()) return;
    setError(null);
    setSubmitting(true);
    try {
      const job = await api.uploadBulkCSV(workspaceId, filename, csvContent);
      setResult(job);
      if (job.succeeded_rows > 0) {
        onComplete();
      }
    } catch (err) {
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : 'Bulk upload failed.');
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/40" role="dialog" aria-modal="true" aria-label="Bulk CSV upload">
      <div className="bg-[#FFFFFF] border border-[#111111] w-full max-w-2xl p-6 sm:p-8 space-y-6 max-h-[90vh] overflow-y-auto">
        <div className="flex items-start justify-between gap-4 pb-4 border-b border-[#E5E5E5]">
          <div>
            <h2 className="text-lg font-semibold tracking-[-0.02em] text-[#111111]">Bulk CSV Upload</h2>
            <p className="text-xs text-[#858585] mt-0.5">
              Create up to 500 links at once. Every row is validated for SSRF, loops, and monthly quota.
            </p>
          </div>
          <button type="button" onClick={onClose} className="text-xs font-mono text-[#858585] hover:text-[#111111]">
            Close
          </button>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3">
          <label className="editorial-btn-secondary h-9 px-4 text-xs font-medium inline-flex items-center cursor-pointer">
            <span>Choose CSV file</span>
            <input type="file" accept=".csv,text/csv" onChange={(e) => void handleFileChange(e)} className="sr-only" />
          </label>
          <button
            type="button"
            onClick={handleDownloadTemplate}
            className="text-xs font-mono text-[#111111] underline underline-offset-4"
          >
            Download template.csv
          </button>
        </div>

        <div className="space-y-1.5">
          <label htmlFor="bulk-csv-text" className="block text-xs font-medium uppercase tracking-[0.08em] text-[#858585]">
            CSV Content ({filename})
          </label>
          <textarea
            id="bulk-csv-text"
            rows={7}
            value={csvContent}
            onChange={(e) => setCsvContent(e.target.value)}
            placeholder={CSV_TEMPLATE}
            className="editorial-input p-3 text-xs font-mono resize-y"
          />
        </div>

        {error && (
          <div role="alert" className="border border-[#B91C1C] bg-[#FEF2F2] px-3.5 py-2.5 text-xs text-[#991B1B]">
            {error}
          </div>
        )}

        {result && (
          <div className="border border-[#E5E5E5] bg-[#FAFAFA] p-4 space-y-3">
            <div className="flex flex-wrap items-center gap-4 text-xs font-mono">
              <span className="uppercase font-semibold text-[#111111]">Status: {result.status}</span>
              <span>Total: {result.total_rows}</span>
              <span className="text-[#065F46]">Succeeded: {result.succeeded_rows}</span>
              <span className={result.failed_rows > 0 ? 'text-[#B91C1C]' : 'text-[#858585]'}>
                Failed: {result.failed_rows}
              </span>
            </div>
            {result.errors.length > 0 && (
              <div className="max-h-40 overflow-y-auto border border-[#E5E5E5] bg-[#FFFFFF]">
                <table className="w-full text-left text-xs font-mono">
                  <thead className="bg-[#FAFAFA] border-b border-[#E5E5E5] text-[#858585]">
                    <tr>
                      <th className="py-1.5 px-3 font-normal">Row</th>
                      <th className="py-1.5 px-3 font-normal">Code</th>
                      <th className="py-1.5 px-3 font-normal">Message</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[#E5E5E5]">
                    {result.errors.map((err, i) => (
                      <tr key={`${err.row}-${i}`}>
                        <td className="py-1.5 px-3">{err.row}</td>
                        <td className="py-1.5 px-3 text-[#B91C1C]">{err.code}</td>
                        <td className="py-1.5 px-3 font-sans">{err.message}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}

        <div className="flex items-center justify-end gap-2.5 pt-2">
          <button type="button" onClick={onClose} className="editorial-btn-secondary h-10 px-5 text-xs font-medium">
            Close
          </button>
          <button
            type="button"
            disabled={submitting || !csvContent.trim() || !workspaceId}
            onClick={() => void handleUpload()}
            className="editorial-btn-primary h-10 px-5 text-xs font-medium disabled:opacity-50"
          >
            {submitting ? 'Processing…' : 'Upload & Create Links'}
          </button>
        </div>
      </div>
    </div>
  );
}
