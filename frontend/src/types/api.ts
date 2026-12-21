export interface UTMParams {
  utm_source: string;
  utm_medium: string;
  utm_campaign: string;
  utm_term: string;
}

export interface Link {
  id: string;
  short_code: string;
  short_url: string;
  destination_url: string;
  owner_id?: string | null;
  workspace_id?: string | null;
  domain_id?: string | null;
  domain_host?: string;
  title: string;
  tags?: string[];
  utm: UTMParams;
  is_active: boolean;
  is_archived?: boolean;
  archived_at?: string | null;
  expires_at: string | null;
  click_count: number;
  created_at: string;
  updated_at: string;
}

export interface CreateLinkInput {
  destination_url: string;
  custom_slug?: string;
  workspace_id?: string;
  domain_id?: string;
  title?: string;
  tags?: string[];
  expires_in?: 'never' | '24h' | '7d' | '30d' | '90d';
  utm?: UTMParams;
  bot_token?: string;
}

export interface UpdateLinkInput {
  destination_url?: string;
  title?: string;
  tags?: string[];
  is_active?: boolean;
  is_archived?: boolean;
  expires_in?: 'never' | '24h' | '7d' | '30d' | '90d';
  clear_expiry?: boolean;
  utm?: UTMParams;
}

export interface LinkListResult {
  items: Link[];
  total: number;
  limit: number;
  offset: number;
}

export interface DailyClickStat {
  date: string;
  clicks: number;
  unique_visitors: number;
}

export interface BreakdownItem {
  name: string;
  count: number;
}

export interface LinkAnalytics {
  link_id: string;
  short_code: string;
  days: number;
  total_clicks: number;
  unique_visitors: number;
  daily: DailyClickStat[];
  top_referrers: BreakdownItem[];
  top_countries: BreakdownItem[];
  devices: BreakdownItem[];
}

export interface RecentClickEvent {
  clicked_at: string;
  link_id: string;
  short_code: string;
  channel: 'link_click' | 'qr_scan';
  device_type: string;
  referrer_host: string;
  country_code: string;
}

export interface WorkspaceAnalytics {
  days: number;
  channel: 'all' | 'link_click' | 'qr_scan';
  total_clicks: number;
  prev_total_clicks: number;
  delta_pct: number;
  unique_visitors: number;
  link_clicks: number;
  qr_scans: number;
  top_day: string;
  top_day_clicks: number;
  top_location: string;
  top_location_clicks: number;
  daily: DailyClickStat[];
  prev_daily: DailyClickStat[];
  top_referrers: BreakdownItem[];
  top_countries: BreakdownItem[];
  devices: BreakdownItem[];
  recent_events: RecentClickEvent[];
}

export interface User {
  id: string;
  email: string;
  role: string;
  created_at: string;
  updated_at: string;
}

export interface AuthTokenResponse {
  access_token: string;
  token_type: string;
  expires_in: number;
  user: User;
}

export type APIKeyScope =
  | 'links:read'
  | 'links:write'
  | 'analytics:read'
  | 'domains:read'
  | 'domains:write';

export interface Organization {
  id: string;
  slug: string;
  name: string;
  plan_tier: string;
  created_at: string;
  updated_at: string;
}

export interface Workspace {
  id: string;
  org_id: string;
  slug: string;
  name: string;
  created_at: string;
  updated_at: string;
}

export interface PlanEntitlements {
  plan_tier: string;
  status: string;
  monthly_links_limit: number;
  monthly_custom_backhalves_limit: number;
  monthly_qr_codes_limit: number;
  max_custom_domains: number;
  analytics_retention_days: number;
}

export interface UsageCounter {
  org_id: string;
  period_ym: string;
  links_created: number;
  custom_backhalves_used: number;
  qr_codes_created: number;
}

export interface WorkspaceSummary {
  workspace: Workspace;
  organization: Organization;
  role: string;
  entitlements: PlanEntitlements;
  usage: UsageCounter;
}

export interface DNSRecord {
  type: string;
  name: string;
  value: string;
}

export interface CustomDomain {
  id: string;
  org_id: string;
  workspace_id: string;
  hostname: string;
  verification_token: string;
  dns_status: 'pending' | 'verified' | 'failed';
  tls_status: 'pending' | 'issuing' | 'active' | 'error';
  root_redirect_url: string;
  not_found_redirect_url: string;
  required_records?: DNSRecord[];
  verified_at?: string | null;
  created_at: string;
}

export interface Tag {
  id: string;
  workspace_id: string;
  name: string;
  color: string;
  created_at: string;
}

export interface APIKey {
  id: string;
  label: string;
  key_prefix: string;
  scopes: APIKeyScope[];
  revoked_at?: string | null;
  last_used_at?: string | null;
  created_at: string;
}

export interface CreatedAPIKeyResponse extends APIKey {
  token: string;
}

export interface APIErrorPayload {
  code: string;
  message: string;
  field?: string;
  request_id?: string;
  timestamp?: string;
}

export interface APIErrorEnvelope {
  error: APIErrorPayload;
}

// Milestone 5: Dynamic QR Codes & Bulk CSV Upload
export interface QRCode {
  id: string;
  workspace_id: string;
  link_id: string;
  short_code: string;
  short_url: string;
  destination_url: string;
  title: string;
  fg_color: string;
  bg_color: string;
  module_style: 'sharp' | 'rounded';
  scan_count: number;
  is_archived: boolean;
  created_at: string;
  updated_at: string;
}

export interface CreateQRCodeInput {
  link_id?: string;
  destination_url?: string;
  custom_slug?: string;
  domain_id?: string;
  title?: string;
  fg_color?: string;
  bg_color?: string;
  module_style?: 'sharp' | 'rounded';
}

export interface UpdateQRCodeInput {
  destination_url?: string;
  title?: string;
  fg_color?: string;
  bg_color?: string;
  module_style?: 'sharp' | 'rounded';
  is_archived?: boolean;
}

export interface BulkRowError {
  row: number;
  code: string;
  message: string;
}

export interface BulkUploadJob {
  id: string;
  workspace_id: string;
  user_id: string;
  filename: string;
  status: 'completed' | 'partial' | 'failed';
  total_rows: number;
  succeeded_rows: number;
  failed_rows: number;
  errors: BulkRowError[];
  created_at: string;
  completed_at?: string | null;
}

// Milestone 6: Link-in-Bio Pages & UTM Campaigns
export interface PageBlock {
  id: string;
  page_id?: string;
  position: number;
  block_type: 'link' | 'heading' | 'text' | 'divider';
  label: string;
  url: string;
  body: string;
  is_visible: boolean;
}

export interface LandingPage {
  id: string;
  workspace_id: string;
  slug: string;
  public_url: string;
  title: string;
  bio: string;
  theme: 'monochrome' | 'dark' | 'paper';
  is_published: boolean;
  view_count: number;
  blocks: PageBlock[];
  created_at: string;
  updated_at: string;
}

export interface CreatePageInput {
  slug: string;
  title: string;
  bio?: string;
  theme?: 'monochrome' | 'dark' | 'paper';
  is_published?: boolean;
  blocks?: PageBlock[];
}

export interface UpdatePageInput {
  title?: string;
  bio?: string;
  theme?: 'monochrome' | 'dark' | 'paper';
  is_published?: boolean;
  blocks?: PageBlock[];
}

export interface CampaignLink {
  link_id: string;
  short_code: string;
  short_url: string;
  destination_url: string;
  channel_label: string;
  click_count: number;
}

export interface Campaign {
  id: string;
  workspace_id: string;
  name: string;
  description: string;
  default_utm_source: string;
  default_utm_medium: string;
  default_utm_campaign: string;
  total_clicks: number;
  links: CampaignLink[];
  created_at: string;
  updated_at: string;
}

export interface CreateCampaignInput {
  name: string;
  description?: string;
  default_utm_source?: string;
  default_utm_medium?: string;
  default_utm_campaign?: string;
}

export interface AddCampaignLinkInput {
  destination_url: string;
  channel_label: string;
  utm_source?: string;
  utm_medium?: string;
  custom_slug?: string;
}
