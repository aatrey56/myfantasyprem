/**
 * Typed names (display names, team names). The server saves them the same
 * way (server/internal/auth: CleanName): surrounding spaces trimmed and
 * trailing separators dropped, which a name cut at the limit or left
 * mid-edit tends to end with. A full stop stays ("Sam P.").
 */

/** The longest display or team name, in characters. */
export const NAME_MAX = 32;

// One whitespace set, the server's (auth.isNameSpace): Unicode White_Space
// plus U+FEFF. JS `\s` and trim() lack U+0085 (Go's unicode.IsSpace has it).
const SPACE =
  '\\t-\\r \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000\\ufeff';
const TRAILING = new RegExp(`[${SPACE}\\-‐‑‒–—―_,;:/|·•]+$`, 'u');
const EDGE = new RegExp(`^[${SPACE}]+|[${SPACE}]+$`, 'gu');

/** The name as it is saved. */
export function cleanName(name: string): string {
  return name.replace(TRAILING, '').replace(EDGE, '');
}

/** Characters, as the server counts them (code points, not UTF-16 units). */
export function nameLength(name: string): number {
  return [...name].length;
}

/** "28/32" once a value is within 8 of the limit, else null. */
export function charCounter(value: string, max: number): string | null {
  const n = nameLength(value);
  return n >= max - 8 ? `${n}/${max}` : null;
}
