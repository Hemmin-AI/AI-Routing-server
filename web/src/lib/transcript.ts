import type { ConversationMessage } from './api';

function fingerprint(m: ConversationMessage): string {
  try {
    return JSON.stringify(m);
  } catch {
    return String(m.role);
  }
}

/** Largest k such that the suffix of a of length k equals the prefix of b of length k (KMP). */
function longestOverlap(a: string[], b: string[]): number {
  const n = b.length;
  if (n === 0 || a.length === 0) return 0;
  const pi = new Array<number>(n).fill(0);
  for (let i = 1; i < n; i++) {
    let j = pi[i - 1];
    while (j > 0 && b[i] !== b[j]) j = pi[j - 1];
    if (b[i] === b[j]) j++;
    pi[i] = j;
  }
  let j = 0;
  for (let i = 0; i < a.length; i++) {
    while (j > 0 && a[i] !== b[j]) j = pi[j - 1];
    if (a[i] === b[j]) j++;
    if (j === n && i < a.length - 1) j = pi[j - 1];
  }
  return j;
}

/**
 * Prepends an older page's transcript to the currently displayed transcript,
 * removing overlap so stateless clients that resend the full history are not
 * duplicated while stateful clients that send only new turns are stitched in
 * order.
 */
export function mergeOlderTranscript(
  older: ConversationMessage[],
  newer: ConversationMessage[],
): ConversationMessage[] {
  if (older.length === 0) return newer;
  if (newer.length === 0) return older;
  const olderFP = older.map(fingerprint);
  const newerFP = newer.map(fingerprint);
  // Stateless clients resend the entire history, so the newer page can already
  // begin with (and fully contain) the older page's transcript.
  if (
    newerFP.length >= olderFP.length &&
    olderFP.every((fp, i) => fp === newerFP[i])
  ) {
    return newer;
  }
  const k = longestOverlap(olderFP, newerFP);
  if (k > 0) {
    return [...older, ...newer.slice(k)];
  }
  return [...older, ...newer];
}
