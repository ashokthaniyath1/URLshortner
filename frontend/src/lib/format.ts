const DISPLAY_DOMAIN = (import.meta.env.VITE_DISPLAY_SHORT_DOMAIN ?? 'relay.link')
  .replace(/^https?:\/\//i, '')
  .replace(/\/+$/, '');

/**
 * Formats a short link cleanly as `relay.link/f0c448P` (or `<custom-domain>/slug`)
 * matching Bitly's `bit.ly/4kpCwmn` display style, while keeping `href` pointing
 * to the working backend redirect URL during local development.
 */
export function formatDisplayShortUrl(shortUrl: string, shortCode?: string): string {
  try {
    const parsed = new URL(shortUrl);
    const host = parsed.hostname.toLowerCase();
    if (host === 'localhost' || host === '127.0.0.1' || host.endsWith('.vercel.app')) {
      const code = shortCode || parsed.pathname.replace(/^\/r\//, '').replace(/^\/+/, '');
      return `${DISPLAY_DOMAIN}/${code}`;
    }
    return `${parsed.host}${parsed.pathname}`;
  } catch {
    return shortCode
      ? `${DISPLAY_DOMAIN}/${shortCode}`
      : shortUrl.replace(/^https?:\/\//i, '');
  }
}

/** Reports whether a URL points to local-only localhost/127.0.0.1 (unreachable from phones). */
export function isLocalhostUrl(url: string): boolean {
  try {
    const { hostname } = new URL(url);
    return hostname === 'localhost' || hostname === '127.0.0.1';
  } catch {
    return false;
  }
}

/**
 * Returns the scannable URL to encode in a QR code.
 * In local dev (`localhost:8080`), phones cannot reach `localhost`, so we encode the real
 * destination URL directly; once deployed to a public domain, we encode `${shortUrl}?r=qr`.
 */
export function resolveQRTargetUrl(shortUrl: string, destinationUrl?: string): {
  url: string;
  isLocalFallback: boolean;
} {
  if (destinationUrl && isLocalhostUrl(shortUrl)) {
    return { url: destinationUrl, isLocalFallback: true };
  }
  try {
    const parsed = new URL(shortUrl);
    if (!parsed.searchParams.has('r')) {
      parsed.searchParams.set('r', 'qr');
    }
    return { url: parsed.toString(), isLocalFallback: false };
  } catch {
    return { url: destinationUrl || shortUrl, isLocalFallback: false };
  }
}
