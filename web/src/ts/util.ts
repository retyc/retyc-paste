import { ApiError } from "./api";
import { fmtNumber, t } from "./i18n";

export const msgGeneric = () => t("js.generic");
export const msgNotFound = () => t("js.not_found");
export const msgNoCrypto = () => t("js.no_crypto");

/** Site name set by the server (config site_name) in <meta name="application-name">. */
export function siteName(): string {
  return document.querySelector<HTMLMetaElement>('meta[name="application-name"]')?.content || "retyc-paste";
}

export async function copyText(s: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(s);
    return true;
  } catch {
    const ta = document.createElement("textarea");
    ta.value = s;
    ta.setAttribute("readonly", "");
    ta.className = "fixed -top-96 opacity-0";
    document.body.append(ta);
    ta.select();
    const ok = document.execCommand("copy");
    ta.remove();
    return ok;
  }
}

export function fmtBytes(n: number): string {
  if (n < 1024) return t("js.size_b", { n: fmtNumber(n) });
  if (n < 1048576) return t("js.size_kb", { n: fmtNumber(n / 1024, n < 10240 ? 1 : 0) });
  return t("js.size_mb", { n: fmtNumber(n / 1048576, 1) });
}

export function fmtRemaining(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d) return t("js.remaining_dh", { d, h });
  if (h) return t("js.remaining_hm", { h, m });
  if (m) return t("js.remaining_ms", { m, s: String(s % 60).padStart(2, "0") });
  return t("js.remaining_s", { s });
}

export function errorMessage(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 429) return e.retryAfter ? t("js.too_many_retry", { seconds: e.retryAfter }) : t("js.too_many");
    if (e.status === 404) return msgNotFound();
    if (e.status === 0) return t("js.network");
    return e.message || msgGeneric();
  }
  return e instanceof Error && e.message ? e.message : msgGeneric();
}

export const hasCrypto = () =>
  typeof crypto !== "undefined" && !!crypto.subtle && typeof CompressionStream !== "undefined";
