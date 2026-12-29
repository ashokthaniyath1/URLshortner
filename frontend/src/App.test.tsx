import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import App from './App';
import { api } from './api/client';

describe('App (internal workspace UI)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('loads the internal workspace automatically and renders no Sign in or unlock controls across sections', async () => {
    vi.spyOn(api, 'me').mockResolvedValue({
      id: 'usr_internal',
      email: 'internal@relay.local',
      role: 'admin',
      created_at: '2026-12-21T00:00:00Z',
      updated_at: '2026-12-21T00:00:00Z',
    });
    vi.spyOn(api, 'listWorkspaces').mockResolvedValue([
      {
        workspace: {
          id: 'ws_internal',
          org_id: 'org_internal',
          slug: 'ws_internal',
          name: 'Internal Workspace',
          created_at: '2026-12-21T00:00:00Z',
          updated_at: '2026-12-21T00:00:00Z',
        },
        organization: {
          id: 'org_internal',
          slug: 'org_internal',
          name: 'Internal',
          plan_tier: 'enterprise',
          created_at: '2026-12-21T00:00:00Z',
          updated_at: '2026-12-21T00:00:00Z',
        },
        role: 'admin',
        entitlements: {
          plan_tier: 'enterprise',
          status: 'active',
          monthly_links_limit: 1000000,
          monthly_custom_backhalves_limit: 100000,
          monthly_qr_codes_limit: 100000,
          max_custom_domains: 100,
          analytics_retention_days: 365,
        },
        usage: {
          org_id: 'org_internal',
          period_ym: '2026-12',
          links_created: 0,
          custom_backhalves_used: 0,
          qr_codes_created: 0,
        },
      },
    ]);
    vi.spyOn(api, 'listLinks').mockResolvedValue({ items: [], total: 0, limit: 50, offset: 0 });
    vi.spyOn(api, 'listPages').mockResolvedValue([]);
    vi.spyOn(api, 'listCustomDomains').mockResolvedValue([]);
    vi.spyOn(api, 'getWorkspaceAnalytics').mockResolvedValue({
      days: 14,
      channel: 'all',
      total_clicks: 0,
      prev_total_clicks: 0,
      delta_pct: 0,
      unique_visitors: 0,
      link_clicks: 0,
      qr_scans: 0,
      top_day: '',
      top_day_clicks: 0,
      top_location: '',
      top_location_clicks: 0,
      daily: [],
      prev_daily: [],
      top_referrers: [],
      top_countries: [],
      devices: [],
      // Defensively verify null array payloads never crash AnalyticsPanel.
      recent_events: null as unknown as [],
    });

    const user = userEvent.setup();
    render(<App />);

    await waitFor(() => expect(screen.getAllByText('Internal Workspace').length).toBeGreaterThan(0));
    expect(screen.getByText('Permanent link')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /sign in/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /sign out/i })).not.toBeInTheDocument();
    expect(screen.queryByText(/sign in to unlock/i)).not.toBeInTheDocument();

    expect(screen.queryByRole('button', { name: /integrations/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /campaigns/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /connect your tools/i })).not.toBeInTheDocument();

    for (const navLabel of [/^Links$/i, /^Pages$/i, /^Analytics$/i, /^Custom domains$/i, /^Settings$/i]) {
      await user.click(screen.getByRole('button', { name: navLabel }));
      expect(screen.queryByRole('button', { name: /sign in/i })).not.toBeInTheDocument();
      expect(screen.queryByText(/sign in to unlock/i)).not.toBeInTheDocument();
    }
    await user.click(screen.getByRole('button', { name: /^Analytics$/i }));
    await waitFor(() => expect(screen.getByText(/Real-Time Analytics/i)).toBeInTheDocument());
    expect(screen.getByText(/Waiting for clicks/i)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /create new/i }));
    expect(screen.queryByRole('button', { name: /utm campaign/i })).not.toBeInTheDocument();
  });

  it('never renders Sign in or Sign in to unlock gates even before a workspace session is loaded', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(null, { status: 401 }));
    const user = userEvent.setup();

    render(<App />);
    await waitFor(() => expect(screen.getByText('Internal')).toBeInTheDocument());

    for (const navLabel of ['Links', 'Pages', 'Custom domains', 'Settings']) {
      await user.click(screen.getByRole('button', { name: navLabel }));
      expect(screen.queryByRole('button', { name: /sign in/i })).not.toBeInTheDocument();
      expect(screen.queryByText(/sign in to unlock/i)).not.toBeInTheDocument();
      expect(screen.queryByText(/sign in for permanent links/i)).not.toBeInTheDocument();
    }
  });
});
