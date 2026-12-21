import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import App from './App';

describe('App', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders editorial hero, 7-day expiry indicator, footer features, and Sign in flow', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(new Response(null, { status: 401 }));
    const user = userEvent.setup();

    render(<App />);
    await waitFor(() => expect(screen.getByText(/7-day expiry/i)).toBeInTheDocument());
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(/Make the link/i);
    expect(screen.getByText('Custom Links')).toBeInTheDocument();
    expect(screen.getByText('Analytics')).toBeInTheDocument();
    expect(screen.getByText('API Access')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /^Sign in$/i }));
    expect(screen.getByText(/Sign in to little\./i)).toBeInTheDocument();
  });
});
