import type { ReactNode } from 'react';

export type WorkspaceSection =
  | 'home'
  | 'links'
  | 'qr'
  | 'pages'
  | 'analytics'
  | 'campaigns'
  | 'domains'
  | 'integrations'
  | 'settings';

interface NavItem {
  key: WorkspaceSection;
  label: string;
  badge?: string;
  icon: ReactNode;
}

const PRIMARY_ITEMS: NavItem[] = [
  {
    key: 'home',
    label: 'Home',
    icon: (
      <svg className="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="square">
        <path d="M3 10.5L12 3l9 7.5V21H3V10.5z" />
        <path d="M9 21v-7h6v7" />
      </svg>
    ),
  },
  {
    key: 'links',
    label: 'Links',
    icon: (
      <svg className="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="square">
        <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
        <path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
      </svg>
    ),
  },
  {
    key: 'qr',
    label: 'QR Codes',
    icon: (
      <svg className="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="square">
        <rect x="3" y="3" width="7" height="7" />
        <rect x="14" y="3" width="7" height="7" />
        <rect x="3" y="14" width="7" height="7" />
        <path d="M14 14h3v3h-3zM18 18h3v3h-3z" />
      </svg>
    ),
  },
  {
    key: 'pages',
    label: 'Pages',
    icon: (
      <svg className="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="square">
        <rect x="4" y="3" width="16" height="18" />
        <path d="M8 8h8M8 12h8M8 16h5" />
      </svg>
    ),
  },
  {
    key: 'analytics',
    label: 'Analytics',
    icon: (
      <svg className="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="square">
        <path d="M4 20V10M10 20V4M16 20v-7M22 20H2" />
      </svg>
    ),
  },
  {
    key: 'campaigns',
    label: 'Campaigns',
    icon: (
      <svg className="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="square">
        <path d="M3 11l18-7v16l-18-7v-2z" />
        <path d="M7 13.5l1.5 5.5" />
      </svg>
    ),
  },
  {
    key: 'domains',
    label: 'Custom domains',
    icon: (
      <svg className="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="square">
        <circle cx="12" cy="12" r="9" />
        <path d="M3 12h18" />
        <path d="M12 3a14 14 0 0 1 0 18a14 14 0 0 1 0-18z" />
      </svg>
    ),
  },
];

const SECONDARY_ITEMS: NavItem[] = [
  {
    key: 'integrations',
    label: 'Integrations',
    badge: 'M8',
    icon: (
      <svg className="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="square">
        <rect x="3" y="3" width="7" height="7" />
        <rect x="14" y="3" width="7" height="7" />
        <rect x="3" y="14" width="7" height="7" />
        <rect x="14" y="14" width="7" height="7" />
      </svg>
    ),
  },
  {
    key: 'settings',
    label: 'Settings',
    icon: (
      <svg className="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="square">
        <circle cx="12" cy="12" r="3" />
        <path d="M12 2v3M12 19v3M4.9 4.9l2.1 2.1M17 17l2.1 2.1M2 12h3M19 12h3M4.9 19.1L7 17M17 7l2.1-2.1" />
      </svg>
    ),
  },
];

interface AppSidebarProps {
  active: WorkspaceSection;
  collapsed: boolean;
  mobileOpen: boolean;
  onSelect: (section: WorkspaceSection) => void;
  onCreateNew: () => void;
  onToggleCollapse: () => void;
  onCloseMobile: () => void;
}

export function AppSidebar({
  active,
  collapsed,
  mobileOpen,
  onSelect,
  onCreateNew,
  onToggleCollapse,
  onCloseMobile,
}: AppSidebarProps) {
  function renderItem(item: NavItem) {
    const isActive = active === item.key;
    return (
      <button
        key={item.key}
        type="button"
        title={collapsed ? item.label : undefined}
        onClick={() => {
          onSelect(item.key);
          onCloseMobile();
        }}
        className={`relative w-full flex items-center gap-3 px-3.5 h-10 text-sm transition-colors text-left ${
          isActive
            ? 'bg-[#F2F2F2] text-[#111111] font-semibold'
            : 'text-[#4A4A4A] hover:bg-[#FAFAFA] hover:text-[#111111]'
        } ${collapsed ? 'justify-center px-0' : ''}`}
      >
        {isActive && (
          <span
            aria-hidden="true"
            className="absolute left-0 top-1.5 bottom-1.5 w-[3px] bg-[#111111]"
          />
        )}
        {item.icon}
        {!collapsed && (
          <span className="flex-1 flex items-center justify-between truncate">
            <span className="truncate">{item.label}</span>
            {item.badge && (
              <span className="font-mono text-[10px] px-1.5 py-0.5 border border-[#E5E5E5] text-[#858585]">
                {item.badge}
              </span>
            )}
          </span>
        )}
      </button>
    );
  }

  const sidebarContent = (
    <div className="h-full flex flex-col bg-[#FFFFFF] border-r border-[#E5E5E5]">
      <div className={`h-16 px-4 border-b border-[#E5E5E5] flex items-center ${collapsed ? 'justify-center' : 'justify-between'}`}>
        {!collapsed && (
          <button
            type="button"
            onClick={() => onSelect('home')}
            className="text-xl font-bold tracking-[-0.05em] text-[#111111]"
          >
            relay.
          </button>
        )}
        <button
          type="button"
          onClick={onToggleCollapse}
          aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
          className="hidden lg:inline-flex items-center justify-center w-7 h-7 border border-[#E5E5E5] text-[#858585] hover:text-[#111111] hover:border-[#111111] transition-colors"
        >
          <svg className="w-3.5 h-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
            {collapsed ? <path d="M9 18l6-6-6-6" /> : <path d="M15 18l-6-6 6-6" />}
          </svg>
        </button>
        <button
          type="button"
          onClick={onCloseMobile}
          aria-label="Close navigation"
          className="lg:hidden text-xs font-mono text-[#858585] hover:text-[#111111]"
        >
          Close
        </button>
      </div>

      <div className="p-3">
        <button
          type="button"
          onClick={() => {
            onCreateNew();
            onCloseMobile();
          }}
          className={`editorial-btn-primary w-full h-10 text-xs font-medium tracking-[0.01em] flex items-center justify-center gap-2 ${
            collapsed ? 'px-0' : 'px-4'
          }`}
        >
          <span className="font-mono text-sm leading-none">+</span>
          {!collapsed && <span>Create new</span>}
        </button>
      </div>

      <nav aria-label="Workspace navigation" className="flex-1 overflow-y-auto px-3 pb-4 space-y-1">
        {PRIMARY_ITEMS.map(renderItem)}
        <div className="my-3 border-t border-[#E5E5E5]" />
        {SECONDARY_ITEMS.map(renderItem)}
      </nav>
    </div>
  );

  return (
    <>
      {/* Desktop rail */}
      <aside className={`hidden lg:block shrink-0 transition-all duration-150 ${collapsed ? 'w-16' : 'w-60'}`}>
        <div className="sticky top-0 h-screen">{sidebarContent}</div>
      </aside>

      {/* Mobile overlay drawer */}
      {mobileOpen && (
        <div className="fixed inset-0 z-50 lg:hidden flex">
          <div className="fixed inset-0 bg-black/30" onClick={onCloseMobile} aria-hidden="true" />
          <aside className="relative z-10 w-64 max-w-[82vw] h-full">{sidebarContent}</aside>
        </div>
      )}
    </>
  );
}
