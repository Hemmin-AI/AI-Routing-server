import { clsx, type ClassValue } from 'clsx';
import { twMerge } from 'tailwind-merge';

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

export function formatTokens(n: number | undefined | null): string {
  const val = Number(n ?? 0);
  return val.toLocaleString();
}

export function formatDateTime(iso?: string | null): string {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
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
