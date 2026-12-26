// Links created in this browser without an account, kept client-side only
// (localStorage) so people can find their admin tokens and stats again. Links
// of signed-in users live on the server instead; see components/my-links.tsx.

import { useSyncExternalStore } from "react";

export type RecentLink = {
  code: string;
  short_url: string;
  target_url: string;
  admin_token?: string;
  created_at: string;
};

const RECENT_KEY = "snip.recent";
const MAX_RECENT = 20;
const EMPTY: RecentLink[] = [];

const listeners = new Set<() => void>();

// useSyncExternalStore needs a referentially stable snapshot, so the parsed
// list is cached against the raw string it came from.
let cachedRaw: string | null = null;
let cached: RecentLink[] = EMPTY;

function read(): RecentLink[] {
  let raw: string | null;
  try {
    raw = localStorage.getItem(RECENT_KEY);
  } catch {
    return EMPTY;
  }
  if (raw === cachedRaw) return cached;
  cachedRaw = raw;
  try {
    const parsed: unknown = raw ? JSON.parse(raw) : EMPTY;
    cached = Array.isArray(parsed) ? parsed : EMPTY;
  } catch {
    cached = EMPTY;
  }
  return cached;
}

function write(list: RecentLink[]) {
  localStorage.setItem(RECENT_KEY, JSON.stringify(list));
  listeners.forEach((notify) => notify());
}

function subscribe(onChange: () => void) {
  listeners.add(onChange);
  // "storage" fires for changes made in other tabs.
  window.addEventListener("storage", onChange);
  return () => {
    listeners.delete(onChange);
    window.removeEventListener("storage", onChange);
  };
}

export function useRecentLinks(): RecentLink[] {
  return useSyncExternalStore(subscribe, read, () => EMPTY);
}

export function saveRecent(link: RecentLink) {
  const rest = read().filter((l) => l.code !== link.code);
  write([link, ...rest].slice(0, MAX_RECENT));
}

export function updateRecent(code: string, changes: Partial<RecentLink>) {
  const list = read();
  if (!list.some((l) => l.code === code)) return;
  write(list.map((l) => (l.code === code ? { ...l, ...changes } : l)));
}

export function removeRecent(code: string) {
  write(read().filter((l) => l.code !== code));
}
