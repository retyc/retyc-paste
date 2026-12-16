// Page language and UI strings. The server picks the language and the build renders it into the page:
// `<html lang>` names it, and `<script type="application/json" id="i18n">` carries the "js." strings of the
// catalog (web/src/i18n/<lang>.json), English filling the gaps. JSON is data, so a strict CSP allows it.

export type Params = Record<string, string | number>;

let catalog: Record<string, string> | undefined;

/** Language of the page (a lowercase code such as "en" or "fr"). */
export function locale(): string {
  return (typeof document !== "undefined" && document.documentElement.lang) || "en";
}

/** Replaces the strings in use (unit tests; pages read theirs from the document). */
export function setCatalog(c: Record<string, string> | undefined): void {
  catalog = c;
}

function strings(): Record<string, string> {
  if (catalog) return catalog;
  try {
    const raw = document.getElementById("i18n")?.textContent;
    catalog = raw ? (JSON.parse(raw) as Record<string, string>) : {};
  } catch {
    catalog = {};
  }
  return catalog;
}

/** The string of `key` with its `{name}` placeholders filled; the key itself when it is unknown. */
export function t(key: string, params?: Params): string {
  const s = strings()[key] ?? key;
  return params ? s.replace(/\{(\w+)\}/g, (m, n: string) => (n in params ? String(params[n]) : m)) : s;
}

/** Plural form of `key` for n: looks up `key.one`, `key.other`... by the page language's rules. */
export function tn(key: string, n: number, params?: Params): string {
  let rule = "other";
  try {
    rule = new Intl.PluralRules(locale()).select(n);
  } catch {}
  const all = strings();
  return t(`${key}.${all[`${key}.${rule}`] === undefined ? "other" : rule}`, { n, ...params });
}

/** Number with the page language's separators. */
export function fmtNumber(n: number, digits = 0): string {
  try {
    return new Intl.NumberFormat(locale(), { minimumFractionDigits: digits, maximumFractionDigits: digits }).format(n);
  } catch {
    return n.toFixed(digits);
  }
}

/** Date and time in the page language. */
export function fmtDateTime(d: Date): string {
  try {
    return new Intl.DateTimeFormat(locale(), { dateStyle: "medium", timeStyle: "short" }).format(d);
  } catch {
    return d.toISOString();
  }
}

/** Case-insensitive, language-aware comparison for labels. */
export const compare = (a: string, b: string): number => a.localeCompare(b, locale());

/** The `lang` cookie the language picker sets: a year, same-site, Secure over https. */
export const languageCookie = (lang: string, secure: boolean): string =>
  `lang=${lang}; Path=/; Max-Age=31536000; SameSite=Lax${secure ? "; Secure" : ""}`;

/**
 * Remembers the visitor's choice in a cookie and reloads the page in that language. A `lang` query
 * parameter would win over the cookie, so it is dropped; the fragment (a paste's key) is kept.
 */
export function setLanguage(lang: string): void {
  if (!/^[a-z]{2,3}$/.test(lang)) return;
  document.cookie = languageCookie(lang, location.protocol === "https:");
  const url = new URL(location.href);
  if (url.searchParams.has("lang")) {
    url.searchParams.delete("lang");
    location.replace(url.href);
  } else {
    location.reload();
  }
}
