import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError } from '../../api/client';
import { buildTrackedPreview, CreateLinkForm } from './CreateLinkForm';

describe('CreateLinkForm', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('builds UTM-merged URL previews accurately', () => {
    expect(
      buildTrackedPreview('https://example.com/blog', {
        utm_source: 'twitter',
        utm_medium: 'social',
        utm_campaign: 'launch',
        utm_term: '',
      }),
    ).toBe('https://example.com/blog?utm_source=twitter&utm_medium=social&utm_campaign=launch');
  });

  it('submits link with UTM params via Advanced Options and displays created short URL', async () => {
    const user = userEvent.setup();
    const onCreated = vi.fn();
    vi.spyOn(api, 'createLink').mockResolvedValueOnce({
      id: 'lnk_1',
      short_code: 'launch27',
      short_url: 'http://localhost:8080/launch27',
      destination_url: 'https://example.com/release?utm_source=newsletter',
      title: '',
      utm: { utm_source: 'newsletter', utm_medium: '', utm_campaign: '', utm_term: '' },
      is_active: true,
      expires_at: null,
      click_count: 0,
      created_at: '2026-12-21T00:00:00Z',
      updated_at: '2026-12-21T00:00:00Z',
    });

    render(<CreateLinkForm isAuthenticated={true} onCreated={onCreated} />);
    await user.type(screen.getByLabelText(/Destination URL/i), 'https://example.com/release');
    await user.click(screen.getByRole('button', { name: /Advanced Options/i }));
    await user.type(screen.getByLabelText('utm_source'), 'newsletter');
    expect(screen.getByTestId('utm-preview')).toHaveTextContent(
      'https://example.com/release?utm_source=newsletter',
    );

    await user.click(screen.getByRole('button', { name: /^Shorten$/i }));
    await waitFor(() => expect(onCreated).toHaveBeenCalledTimes(1));
    const linkEl = screen.getByRole('link', { name: 'relay.link/launch27' });
    expect(linkEl).toBeInTheDocument();
    expect(linkEl).toHaveAttribute('href', 'http://localhost:8080/launch27');
  });

  it('displays structured backend error codes when validation fails', async () => {
    const user = userEvent.setup();
    vi.spyOn(api, 'createLink').mockRejectedValueOnce(
      new ApiError(400, 'ALREADY_SHORT_LINK', 'Recursive shortening is blocked.', 'destination_url'),
    );

    render(<CreateLinkForm isAuthenticated={false} onCreated={() => {}} />);
    await user.type(screen.getByLabelText(/Destination URL/i), 'https://ltl.sh/loop');
    await user.click(screen.getByRole('button', { name: /^Shorten$/i }));

    expect(await screen.findByRole('alert')).toHaveTextContent('ALREADY_SHORT_LINK');
  });
});
