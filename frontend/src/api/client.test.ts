import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError, setAccessToken } from './client';

describe('api client', () => {
  afterEach(() => {
    setAccessToken(null);
    vi.restoreAllMocks();
  });

  it('parses canonical API_SPEC error envelopes into ApiError', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          error: {
            code: 'ALREADY_SHORT_LINK',
            message: 'Recursive shortening is blocked.',
            field: 'destination_url',
            request_id: 'req_123',
          },
        }),
        { status: 400, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    await expect(api.createLink({ destination_url: 'https://ltl.sh/abc' })).rejects.toMatchObject({
      name: 'ApiError',
      status: 400,
      code: 'ALREADY_SHORT_LINK',
      field: 'destination_url',
      requestId: 'req_123',
    });
  });

  it('automatically refreshes expired JWT on 401 and retries original request', async () => {
    setAccessToken('expired-jwt');
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: { code: 'UNAUTHORIZED', message: 'Expired' } }), { status: 401 }))
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            access_token: 'fresh-jwt',
            token_type: 'Bearer',
            expires_in: 900,
            user: { id: 'u1', email: 'a@b.com', role: 'user', created_at: '', updated_at: '' },
          }),
          { status: 200 },
        ),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ items: [], total: 0, limit: 25, offset: 0 }), { status: 200 }),
      );

    const res = await api.listLinks();
    expect(res.total).toBe(0);
    expect(fetchSpy).toHaveBeenCalledTimes(3);
    const retryHeaders = fetchSpy.mock.calls[2][1]?.headers as Headers;
    expect(retryHeaders.get('Authorization')).toBe('Bearer fresh-jwt');
  });

  it('constructs ApiError instance cleanly', () => {
    const err = new ApiError(409, 'KEYWORD_ALREADY_EXISTS', 'Slug taken', 'custom_slug');
    expect(err instanceof Error).toBe(true);
    expect(err.code).toBe('KEYWORD_ALREADY_EXISTS');
  });
});
