import { useCallback, useEffect, useState } from 'react';
import { api } from './api/client';
import { AppSidebar, type WorkspaceSection } from './components/layout/AppSidebar';
import { AuthProvider, useAuth } from './features/auth/AuthContext';
import { CreateLinkForm } from './features/links/CreateLinkForm';
import { LinkInventory } from './features/links/LinkInventory';
import { EditLinkModal } from './features/links/EditLinkModal';
import { BulkUploadModal } from './features/links/BulkUploadModal';
import { AnalyticsPanel } from './features/analytics/AnalyticsPanel';
import { DomainsPanel } from './features/domains/DomainsPanel';
import { QRCodePanel } from './features/qr/QRCodePanel';
import { HomePanel } from './features/home/HomePanel';
import { SettingsPanel } from './features/settings/SettingsPanel';
import { PagesBuilder } from './features/pages/PagesBuilder';
import type { Link, WorkspaceSummary } from './types/api';

function DashboardShell() {
  const { user, loading } = useAuth();
  const [section, setSection] = useState<WorkspaceSection>('home');
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

  const [editingLink, setEditingLink] = useState<Link | null>(null);
  const [bulkModalOpen, setBulkModalOpen] = useState(false);
  const [createMenuOpen, setCreateMenuOpen] = useState(false);

  const [links, setLinks] = useState<Link[]>([]);
  const [totalLinks, setTotalLinks] = useState(0);
  const [linksLoading, setLinksLoading] = useState(false);
  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'active' | 'paused' | 'archived'>('all');
  const [selectedAnalyticsLinkId, setSelectedAnalyticsLinkId] = useState<string | null>(null);
  const [workspaces, setWorkspaces] = useState<WorkspaceSummary[]>([]);
  const [activeWorkspaceId, setActiveWorkspaceId] = useState<string | null>(null);

  const activeWorkspace = workspaces.find((w) => w.workspace.id === activeWorkspaceId) ?? workspaces[0] ?? null;

  const fetchWorkspaces = useCallback(async () => {
    if (!user) {
      setWorkspaces([]);
      setActiveWorkspaceId(null);
      return;
    }
    try {
      const list = await api.listWorkspaces();
      setWorkspaces(list);
      if (list.length > 0 && !activeWorkspaceId) {
        setActiveWorkspaceId(list[0].workspace.id);
      }
    } catch {
      // Keep UI functional even if workspace endpoint is unavailable
    }
  }, [user, activeWorkspaceId]);

  useEffect(() => {
    void fetchWorkspaces();
  }, [fetchWorkspaces]);

  const fetchLinks = useCallback(async () => {
    if (!user) {
      setLinks([]);
      setTotalLinks(0);
      return;
    }
    setLinksLoading(true);
    try {
      const res = await api.listLinks({ q: search, status: statusFilter, limit: 50 });
      setLinks(res.items);
      setTotalLinks(res.total);
    } finally {
      setLinksLoading(false);
    }
  }, [user, search, statusFilter]);

  useEffect(() => {
    void fetchLinks();
  }, [fetchLinks]);

  async function handleToggleActive(link: Link) {
    await api.updateLink(link.id, { is_active: !link.is_active });
    await fetchLinks();
  }

  async function handleToggleArchive(link: Link) {
    await api.updateLink(link.id, { is_archived: !link.is_archived });
    await fetchLinks();
  }

  async function handleDelete(link: Link) {
    await api.deleteLink(link.id);
    if (selectedAnalyticsLinkId === link.id) setSelectedAnalyticsLinkId(null);
    await fetchLinks();
  }

  return (
    <div className="min-h-screen bg-[#FAFAFA] text-[#111111] flex">
      {/* Persistent Left Navigation Rail (Always Visible) */}
      <AppSidebar
        active={section}
        collapsed={sidebarCollapsed}
        mobileOpen={mobileMenuOpen}
        onSelect={setSection}
        onCreateNew={() => setCreateMenuOpen(true)}
        onToggleCollapse={() => setSidebarCollapsed((v) => !v)}
        onCloseMobile={() => setMobileMenuOpen(false)}
      />

      <div className="flex-1 min-w-0 flex flex-col">
        {/* Top Bar */}
        <header className="h-16 border-b border-[#E5E5E5] bg-[#FFFFFF] sticky top-0 z-30 px-4 sm:px-8 flex items-center justify-between gap-4">
          <div className="flex items-center gap-3 flex-1 max-w-md min-w-0">
            <button
              type="button"
              onClick={() => setMobileMenuOpen(true)}
              aria-label="Open navigation menu"
              className="lg:hidden inline-flex items-center justify-center w-9 h-9 border border-[#E5E5E5] text-[#111111] shrink-0"
            >
              <svg className="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
                <path d="M4 7h16M4 12h16M4 17h16" />
              </svg>
            </button>
            <input
              type="search"
              value={search}
              onChange={(e) => {
                setSearch(e.target.value);
                if (section === 'home') setSection('links');
              }}
              placeholder="Search links, aliases, URLs…"
              aria-label="Global workspace search"
              className="editorial-input h-9 px-3 text-xs w-full"
            />
          </div>

          <div className="flex items-center gap-3 shrink-0">
            {activeWorkspace && (
              <div className="hidden md:flex items-center gap-2 text-xs font-mono text-[#858585]">
                {workspaces.length > 1 ? (
                  <select
                    aria-label="Active workspace"
                    value={activeWorkspace.workspace.id}
                    onChange={(e) => setActiveWorkspaceId(e.target.value)}
                    className="editorial-input h-8 px-2 text-xs"
                  >
                    {workspaces.map((w) => (
                      <option key={w.workspace.id} value={w.workspace.id}>
                        {w.workspace.name}
                      </option>
                    ))}
                  </select>
                ) : (
                  <span className="text-[#111111] font-medium">{activeWorkspace.workspace.name}</span>
                )}
                <span className="uppercase px-2 py-0.5 border border-[#E5E5E5] text-[10px]">
                  {activeWorkspace.organization.plan_tier}
                </span>
              </div>
            )}

            {loading ? (
              <span className="font-mono text-xs text-[#858585]">…</span>
            ) : user ? (
              <span className="hidden xl:inline font-mono text-xs text-[#858585]">{user.email}</span>
            ) : (
              <span className="font-mono text-[11px] uppercase px-2 py-0.5 border border-[#E5E5E5] text-[#858585]">
                Internal
              </span>
            )}
          </div>
        </header>

        {/* Main Workspace Canvas */}
        <main className="flex-1 w-full max-w-5xl mx-auto px-4 sm:px-8 py-8 sm:py-10">
          {section === 'home' ? (
            <HomePanel
              workspace={activeWorkspace}
              links={links}
              isAuthenticated={true}
              onLinkCreated={(created) => {
                if (user) {
                  void fetchLinks();
                  void fetchWorkspaces();
                } else {
                  setLinks((prev) => [created, ...prev]);
                  setTotalLinks((n) => n + 1);
                }
              }}
              onQRCreated={() => {
                void fetchLinks();
                void fetchWorkspaces();
              }}
              onNavigate={setSection}
              onEditLink={(link) => setEditingLink(link)}
            />
          ) : section === 'links' ? (
            <div className="space-y-8">
              <CreateLinkForm
                isAuthenticated={true}
                onCreated={(created) => {
                  if (user) {
                    void fetchLinks();
                    void fetchWorkspaces();
                  } else {
                    setLinks((prev) => [created, ...prev]);
                    setTotalLinks((n) => n + 1);
                  }
                }}
                onViewDetails={(created) => {
                  setSelectedAnalyticsLinkId(created.id);
                  setSection('analytics');
                }}
              />
              <LinkInventory
                links={links}
                total={totalLinks}
                loading={linksLoading}
                search={search}
                statusFilter={statusFilter}
                onSearchChange={setSearch}
                onStatusFilterChange={setStatusFilter}
                onToggleActive={handleToggleActive}
                onToggleArchive={handleToggleArchive}
                onEdit={setEditingLink}
                onOpenBulkUpload={() => setBulkModalOpen(true)}
                onDelete={handleDelete}
                onInspectAnalytics={(link) => {
                  setSelectedAnalyticsLinkId(link.id);
                  setSection('analytics');
                }}
              />
            </div>
          ) : section === 'qr' ? (
            <QRCodePanel
              workspaceId={activeWorkspace?.workspace.id ?? null}
              links={links}
              onSaved={() => {
                void fetchLinks();
                void fetchWorkspaces();
              }}
            />
          ) : section === 'pages' ? (
            <PagesBuilder workspaceId={activeWorkspace?.workspace.id ?? null} />
          ) : section === 'analytics' ? (
            <AnalyticsPanel
              workspaceId={activeWorkspace?.workspace.id ?? null}
              links={links}
              selectedLinkId={selectedAnalyticsLinkId}
              onSelectLink={setSelectedAnalyticsLinkId}
            />
          ) : section === 'domains' ? (
            <DomainsPanel
              workspaceId={activeWorkspace?.workspace.id ?? null}
              maxDomains={activeWorkspace?.entitlements.max_custom_domains ?? 1}
            />
          ) : (
            <SettingsPanel
              user={user}
              workspace={activeWorkspace}
              onOpenBulkUpload={() => setBulkModalOpen(true)}
            />
          )}
        </main>
      </div>

      {/* Create New Quick Modal */}
      {createMenuOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/40" role="dialog" aria-modal="true" aria-label="Create new">
          <div className="bg-[#FFFFFF] border border-[#111111] w-full max-w-md p-6 space-y-4">
            <div className="flex items-center justify-between pb-3 border-b border-[#E5E5E5]">
              <h2 className="text-base font-semibold text-[#111111]">Create new</h2>
              <button type="button" onClick={() => setCreateMenuOpen(false)} className="text-xs font-mono text-[#858585] hover:text-[#111111]">
                Close
              </button>
            </div>
            <div className="grid grid-cols-1 gap-2.5">
              {(
                [
                  ['Short Link', () => setSection('links')],
                  ['QR Code', () => setSection('qr')],
                  ['Link-in-Bio Page', () => setSection('pages')],
                  ['Bulk CSV Upload', () => setBulkModalOpen(true)],
                  ['Custom Domain', () => setSection('domains')],
                ] as const
              ).map(([label, action]) => (
                <button
                  key={label}
                  type="button"
                  onClick={() => {
                    setCreateMenuOpen(false);
                    action();
                  }}
                  className="editorial-btn-secondary h-11 px-4 text-left text-sm font-medium flex items-center justify-between"
                >
                  <span>{label}</span>
                  <span className="font-mono text-xs text-[#858585]">→</span>
                </button>
              ))}
            </div>
          </div>
        </div>
      )}

      {editingLink && (
        <EditLinkModal
          link={editingLink}
          onClose={() => setEditingLink(null)}
          onSaved={() => {
            void fetchLinks();
          }}
        />
      )}

      {bulkModalOpen && (
        <BulkUploadModal
          workspaceId={activeWorkspace?.workspace.id ?? null}
          onClose={() => setBulkModalOpen(false)}
          onComplete={() => {
            void fetchLinks();
            void fetchWorkspaces();
          }}
        />
      )}
    </div>
  );
}

export default function App() {
  return (
    <AuthProvider>
      <DashboardShell />
    </AuthProvider>
  );
}
