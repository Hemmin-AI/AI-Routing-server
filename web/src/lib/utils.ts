import { clsx, type ClassValue } from 'clsx';
import { twMerge } from 'tailwind-merge';

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

export function formatTokens(n: number | undefined | null): string {
  const val = Number(n ?? 0);
  return val.toLocaleString();
}

const TIMEZONE_KEY = 'air_timezone';

export function getPreferredTimeZone(): string {
  if (typeof window === 'undefined') return '';
  try {
    return localStorage.getItem(TIMEZONE_KEY) || '';
  } catch {
    return '';
  }
}

export function setPreferredTimeZone(tz: string) {
  if (typeof window === 'undefined') return;
  try {
    if (tz) localStorage.setItem(TIMEZONE_KEY, tz);
    else localStorage.removeItem(TIMEZONE_KEY);
  } catch {
    // ignore storage failures
  }
  window.dispatchEvent(new Event('air-timezone-change'));
}

export function formatDateTime(iso?: string | null): string {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const timeZone = getPreferredTimeZone();
  if (timeZone) {
    try {
      return d.toLocaleString(undefined, { timeZone });
    } catch {
      // fall back to the browser timezone when the stored zone is invalid
    }
  }
  return d.toLocaleString();
}

function parseLocalDateParts(dateStr: string): [number, number, number] | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(dateStr.trim());
  if (!m) return null;
  const year = Number(m[1]);
  const month = Number(m[2]);
  const day = Number(m[3]);
  const probe = new Date(year, month - 1, day);
  if (
    Number.isNaN(probe.getTime()) ||
    probe.getFullYear() !== year ||
    probe.getMonth() !== month - 1 ||
    probe.getDate() !== day
  ) {
    return null;
  }
  return [year, month, day];
}

/** Converts a local YYYY-MM-DD date to the inclusive start instant in ISO UTC. */
export function localDayStartISO(dateStr: string): string | undefined {
  const parts = parseLocalDateParts(dateStr);
  if (!parts) return undefined;
  const [y, m, d] = parts;
  return new Date(y, m - 1, d, 0, 0, 0, 0).toISOString();
}

/** Converts a local YYYY-MM-DD date to the inclusive end instant (23:59:59.999 local) in ISO UTC. */
export function localDayEndISO(dateStr: string): string | undefined {
  const parts = parseLocalDateParts(dateStr);
  if (!parts) return undefined;
  const [y, m, d] = parts;
  return new Date(y, m - 1, d, 23, 59, 59, 999).toISOString();
}
