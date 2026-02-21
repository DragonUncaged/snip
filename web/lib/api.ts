// Thin client for the Go API. Same origin in production (the frontend is
// embedded in the server binary); proxied via Next rewrites in dev.

export type LinkInfo = {
  code: string;
  is_custom: boolean;
  target_url: string;
  created_at: string;
  expires_at?: string;
  max_clicks?: number;
  click_count: number;
  disabled: boolean;
  short_url: string;
  qr_url: string;
  stats_url: string;
  admin_token?: string;
};

export type NameCount = { name: string; count: number };

export type LinkStats = {
  total_clicks: number;
  unique_visitors: number;
  series: { date: string; clicks: number }[];
  referrers: NameCount[];
  devices: NameCount[];
  browsers: NameCount[];
  countries: NameCount[];
};

export type CreateLinkRequest = {
  url: string;
  alias?: string;
  expires_in_minutes?: number;
  max_clicks?: number;
};

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, init);
  if (res.status === 204) return undefined as T;
  const body = await res.json().catch(() => null);
  if (!res.ok) {
    throw new Error(body?.error ?? `Request failed (${res.status})`);
  }
  return body as T;
}

export function createLink(req: CreateLinkRequest): Promise<LinkInfo> {
  return request("/api/links", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
}

export function fetchStats(
  code: string
): Promise<{ link: LinkInfo; stats: LinkStats }> {
  return request(`/api/links/${encodeURIComponent(code)}/stats`);
}

export function updateLink(
  code: string,
  adminToken: string,
  patch: { url?: string; disabled?: boolean }
): Promise<LinkInfo> {
  return request(`/api/links/${encodeURIComponent(code)}`, {
    method: "PATCH",
    headers: {
      "Content-Type": "application/json",
      "X-Admin-Token": adminToken,
    },
    body: JSON.stringify(patch),
  });
}

export function deleteLink(code: string, adminToken: string): Promise<void> {
  return request(`/api/links/${encodeURIComponent(code)}`, {
    method: "DELETE",
    headers: { "X-Admin-Token": adminToken },
  });
}

// Accepts a bare code, a full short URL, or a stats URL and returns the code.
export function extractCode(input: string): string {
  const trimmed = input.trim();
  try {
    const u = new URL(trimmed);
    const fromQuery = u.searchParams.get("c");
    if (fromQuery) return fromQuery;
    return u.pathname.replace(/^\/+|\/+$/g, "");
  } catch {
    return trimmed;
  }
}
