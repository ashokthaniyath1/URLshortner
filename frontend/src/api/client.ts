import type {
  AddCampaignLinkInput,
  APIErrorEnvelope,
  APIKey,
  APIKeyScope,
  AuthTokenResponse,
  BulkUploadJob,
  Campaign,
  CreateCampaignInput,
  CreatedAPIKeyResponse,
  CreateLinkInput,
  CreatePageInput,
  CreateQRCodeInput,
  CustomDomain,
  LandingPage,
  Link,
  LinkAnalytics,
  LinkListResult,
  QRCode,
  Tag,
  UpdateLinkInput,
  UpdatePageInput,
  UpdateQRCodeInput,
  User,
  Workspace,
  WorkspaceAnalytics,
  WorkspaceSummary,
} from '../types/api';

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly field?: string;
  readonly requestId?: string;

  constructor(status: number, code: string, message: string, field?: string, requestId?: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.field = field;
    this.requestId = requestId;
  }
}

const API_BASE = (import.meta.env.VITE_API_BASE_URL ?? '').replace(/\/+$/, '');

let accessToken: string | null = null;
let inflightRefresh: Promise<AuthTokenResponse | null> | null = null;
let onSessionExpired: (() => void) | null = null;

export function setAccessToken(token: string | null): void {
  accessToken = token;
}

export function getAccessToken(): string | null {
  return accessToken;
}

export function setSessionExpiredHandler(cb: (() => void) | null): void {
  onSessionExpired = cb;
}

async function parseError(res: Response): Promise<ApiError> {
  try {
    const data = (await res.json()) as Partial<APIErrorEnvelope>;
    if (data?.error) {
      return new ApiError(
        res.status,
        data.error.code || 'API_ERROR',
        data.error.message || res.statusText,
        data.error.field,
        data.error.request_id,
      );
    }
  } catch {
    // ignore non-JSON body
  }
  return new ApiError(
    res.status,
    `HTTP_${res.status}`,
    res.statusText || `Request failed with status ${res.status}`,
  );
}

export async function refreshSession(): Promise<AuthTokenResponse | null> {
  if (!inflightRefresh) {
    inflightRefresh = (async () => {
      try {
        const res = await fetch(`${API_BASE}/api/v1/auth/refresh`, {
          method: 'POST',
          credentials: 'include',
        });
        if (!res.ok) {
          accessToken = null;
          return null;
        }
        const data = (await res.json()) as AuthTokenResponse;
        accessToken = data.access_token;
        return data;
      } catch {
        return null;
      } finally {
        inflightRefresh = null;
      }
    })();
  }
  return inflightRefresh;
}

async function request<T>(
  path: string,
  options: RequestInit = {},
  retryOnUnauthorized = true,
): Promise<T> {
  const headers = new Headers(options.headers);
  if (options.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  if (accessToken && !headers.has('Authorization')) {
    headers.set('Authorization', `Bearer ${accessToken}`);
  }

  const res = await fetch(`${API_BASE}${path}`, {
    ...options,
    headers,
    credentials: 'include',
  });

  if (res.status === 401 && retryOnUnauthorized && accessToken) {
    const refreshed = await refreshSession();
    if (refreshed?.access_token) {
      return request<T>(path, options, false);
    }
    onSessionExpired?.();
  }

  if (!res.ok) {
    throw await parseError(res);
  }
  if (res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}

export const api = {
  // Auth
  async register(email: string, password: string): Promise<AuthTokenResponse> {
    const res = await request<AuthTokenResponse>(
      '/api/v1/auth/register',
      { method: 'POST', body: JSON.stringify({ email, password }) },
      false,
    );
    setAccessToken(res.access_token);
    return res;
  },

  async login(email: string, password: string): Promise<AuthTokenResponse> {
    const res = await request<AuthTokenResponse>(
      '/api/v1/auth/login',
      { method: 'POST', body: JSON.stringify({ email, password }) },
      false,
    );
    setAccessToken(res.access_token);
    return res;
  },

  async logout(): Promise<void> {
    try {
      await request<void>('/api/v1/auth/logout', { method: 'POST' }, false);
    } finally {
      setAccessToken(null);
    }
  },

  me(): Promise<User> {
    return request<User>('/api/v1/auth/me');
  },

  // Links
  createLink(input: CreateLinkInput): Promise<Link> {
    return request<Link>('/api/v1/links', {
      method: 'POST',
      body: JSON.stringify(input),
    });
  },

  listLinks(params: {
    q?: string;
    workspace_id?: string;
    domain_id?: string;
    tag?: string;
    status?: 'all' | 'active' | 'paused' | 'archived';
    include_archived?: boolean;
    has_utm?: boolean;
    limit?: number;
    offset?: number;
  } = {}): Promise<LinkListResult> {
    const qs = new URLSearchParams();
    if (params.q) qs.set('q', params.q);
    if (params.workspace_id) qs.set('workspace_id', params.workspace_id);
    if (params.domain_id) qs.set('domain_id', params.domain_id);
    if (params.tag) qs.set('tag', params.tag);
    if (params.status && params.status !== 'all') qs.set('status', params.status);
    if (typeof params.include_archived === 'boolean') qs.set('include_archived', String(params.include_archived));
    if (typeof params.has_utm === 'boolean') qs.set('has_utm', String(params.has_utm));
    if (params.limit) qs.set('limit', String(params.limit));
    if (params.offset) qs.set('offset', String(params.offset));
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return request<LinkListResult>(`/api/v1/links${suffix}`);
  },

  updateLink(id: string, input: UpdateLinkInput): Promise<Link> {
    return request<Link>(`/api/v1/links/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(input),
    });
  },

  deleteLink(id: string): Promise<void> {
    return request<void>(`/api/v1/links/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  // Analytics
  getLinkAnalytics(id: string, days = 14): Promise<LinkAnalytics> {
    return request<LinkAnalytics>(`/api/v1/links/${encodeURIComponent(id)}/analytics?days=${days}`);
  },

  getLiveLinkAnalytics(
    id: string,
    days = 14,
    channel: 'all' | 'link_click' | 'qr_scan' = 'all',
  ): Promise<WorkspaceAnalytics> {
    const qs = new URLSearchParams({ days: String(days), channel });
    return request<WorkspaceAnalytics>(
      `/api/v1/links/${encodeURIComponent(id)}/analytics/live?${qs.toString()}`,
    );
  },

  getWorkspaceAnalytics(
    workspaceId: string,
    params: { days?: number; link_id?: string; channel?: 'all' | 'link_click' | 'qr_scan' } = {},
  ): Promise<WorkspaceAnalytics> {
    const qs = new URLSearchParams();
    if (params.days) qs.set('days', String(params.days));
    if (params.link_id) qs.set('link_id', params.link_id);
    if (params.channel && params.channel !== 'all') qs.set('channel', params.channel);
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return request<WorkspaceAnalytics>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/analytics/overview${suffix}`,
    );
  },

  // API Keys
  createApiKey(label: string, scopes: APIKeyScope[]): Promise<CreatedAPIKeyResponse> {
    return request<CreatedAPIKeyResponse>('/api/v1/api-keys', {
      method: 'POST',
      body: JSON.stringify({ label, scopes }),
    });
  },

  async listApiKeys(): Promise<APIKey[]> {
    const res = await request<{ items: APIKey[] }>('/api/v1/api-keys');
    return res.items ?? [];
  },

  revokeApiKey(id: string): Promise<void> {
    return request<void>(`/api/v1/api-keys/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  // Workspaces (Milestone 4)
  async listWorkspaces(): Promise<WorkspaceSummary[]> {
    const res = await request<{ items: WorkspaceSummary[] }>('/api/v1/workspaces');
    return res.items ?? [];
  },

  createWorkspace(orgId: string, name: string): Promise<Workspace> {
    return request<Workspace>('/api/v1/workspaces', {
      method: 'POST',
      body: JSON.stringify({ org_id: orgId, name }),
    });
  },

  // Custom Domains (Milestone 4)
  async listCustomDomains(workspaceId: string): Promise<CustomDomain[]> {
    const res = await request<{ items: CustomDomain[] }>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/domains`,
    );
    return res.items ?? [];
  },

  addCustomDomain(
    workspaceId: string,
    hostname: string,
    rootRedirectUrl = '',
    notFoundRedirectUrl = '',
  ): Promise<CustomDomain> {
    return request<CustomDomain>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/domains`,
      {
        method: 'POST',
        body: JSON.stringify({
          hostname,
          root_redirect_url: rootRedirectUrl,
          not_found_redirect_url: notFoundRedirectUrl,
        }),
      },
    );
  },

  verifyCustomDomain(workspaceId: string, domainId: string): Promise<CustomDomain> {
    return request<CustomDomain>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/domains/${encodeURIComponent(domainId)}/verify`,
      { method: 'POST' },
    );
  },

  deleteCustomDomain(workspaceId: string, domainId: string): Promise<void> {
    return request<void>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/domains/${encodeURIComponent(domainId)}`,
      { method: 'DELETE' },
    );
  },

  // Workspace Tags (Milestone 4)
  async listTags(workspaceId: string): Promise<Tag[]> {
    const res = await request<{ items: Tag[] }>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/tags`,
    );
    return res.items ?? [];
  },

  createTag(workspaceId: string, name: string, color = '#111111'): Promise<Tag> {
    return request<Tag>(`/api/v1/workspaces/${encodeURIComponent(workspaceId)}/tags`, {
      method: 'POST',
      body: JSON.stringify({ name, color }),
    });
  },

  deleteTag(workspaceId: string, tagId: string): Promise<void> {
    return request<void>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/tags/${encodeURIComponent(tagId)}`,
      { method: 'DELETE' },
    );
  },

  // Dynamic QR Codes (Milestone 5)
  async listQRCodes(workspaceId: string): Promise<QRCode[]> {
    const res = await request<{ items: QRCode[] }>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/qrcodes`,
    );
    return res.items ?? [];
  },

  createQRCode(workspaceId: string, input: CreateQRCodeInput): Promise<QRCode> {
    return request<QRCode>(`/api/v1/workspaces/${encodeURIComponent(workspaceId)}/qrcodes`, {
      method: 'POST',
      body: JSON.stringify(input),
    });
  },

  updateQRCode(workspaceId: string, qrId: string, input: UpdateQRCodeInput): Promise<QRCode> {
    return request<QRCode>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/qrcodes/${encodeURIComponent(qrId)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(input),
      },
    );
  },

  deleteQRCode(workspaceId: string, qrId: string): Promise<void> {
    return request<void>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/qrcodes/${encodeURIComponent(qrId)}`,
      { method: 'DELETE' },
    );
  },

  // Bulk CSV Upload (Milestone 5)
  uploadBulkCSV(workspaceId: string, filename: string, csvContent: string): Promise<BulkUploadJob> {
    return request<BulkUploadJob>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/links/bulk`,
      {
        method: 'POST',
        body: JSON.stringify({ filename, csv_content: csvContent }),
      },
    );
  },

  async listBulkJobs(workspaceId: string): Promise<BulkUploadJob[]> {
    const res = await request<{ items: BulkUploadJob[] }>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/links/bulk`,
    );
    return res.items ?? [];
  },

  // Link-in-Bio Pages (Milestone 6)
  async listPages(workspaceId: string): Promise<LandingPage[]> {
    const res = await request<{ items: LandingPage[] }>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/pages`,
    );
    return res.items ?? [];
  },

  createPage(workspaceId: string, input: CreatePageInput): Promise<LandingPage> {
    return request<LandingPage>(`/api/v1/workspaces/${encodeURIComponent(workspaceId)}/pages`, {
      method: 'POST',
      body: JSON.stringify(input),
    });
  },

  updatePage(workspaceId: string, pageId: string, input: UpdatePageInput): Promise<LandingPage> {
    return request<LandingPage>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/pages/${encodeURIComponent(pageId)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(input),
      },
    );
  },

  deletePage(workspaceId: string, pageId: string): Promise<void> {
    return request<void>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/pages/${encodeURIComponent(pageId)}`,
      { method: 'DELETE' },
    );
  },

  // UTM Campaigns (Milestone 6)
  async listCampaigns(workspaceId: string): Promise<Campaign[]> {
    const res = await request<{ items: Campaign[] }>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/campaigns`,
    );
    return res.items ?? [];
  },

  createCampaign(workspaceId: string, input: CreateCampaignInput): Promise<Campaign> {
    return request<Campaign>(`/api/v1/workspaces/${encodeURIComponent(workspaceId)}/campaigns`, {
      method: 'POST',
      body: JSON.stringify(input),
    });
  },

  addCampaignLink(workspaceId: string, campaignId: string, input: AddCampaignLinkInput): Promise<Campaign> {
    return request<Campaign>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/campaigns/${encodeURIComponent(campaignId)}/links`,
      {
        method: 'POST',
        body: JSON.stringify(input),
      },
    );
  },

  deleteCampaign(workspaceId: string, campaignId: string): Promise<void> {
    return request<void>(
      `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/campaigns/${encodeURIComponent(campaignId)}`,
      { method: 'DELETE' },
    );
  },
};
