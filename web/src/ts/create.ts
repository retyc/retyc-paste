import { deletePaste, getConfig } from "./api";
import { MAX_TITLE_BYTES, validTitle } from "./crypto";
import { compare, t, tn } from "./i18n";
import { findLanguage, languageFromTitle, languageLabel, LANGUAGES, PLAINTEXT } from "./languages";
import { DEFAULT_CONFIG, expirationChoices, publish, tooLargeMessage, type Published } from "./publish";
import { gutterText, parsePresets } from "./pure";
import { openQRDialog } from "./qr";
import { canPreviewMarkdown, highlightInto, renderMarkdownInto } from "./render";
import { copyText, errorMessage, fmtBytes, hasCrypto, msgNoCrypto } from "./util";

export const CLONE_KEY = "retyc-paste:clone";
const encoder = new TextEncoder();

/** Label of an expiration choice: a known one is translated, any other is shown as the server names it. */
const expirationLabel = (value: string): string => {
  const key = `js.exp_${value}`;
  const label = t(key);
  return label === key ? value : label;
};

/** Bumped on each preview: a rendering that finishes after a newer one (or after Edit) is dropped. */
let previewRun = 0;

const countLines = (s: string) => (s ? s.split("\n").length : 1);

/** Language choices: plain text first, then by label. "" (auto) is a separate option. */
const LANGUAGE_CHOICES = [...LANGUAGES]
  .map((l) => ({ id: l.id, label: languageLabel(l) }))
  .sort((a, b) => (a.id === PLAINTEXT ? -1 : b.id === PLAINTEXT ? 1 : compare(a.label, b.label)));

/** What "New paste from this" hands over: JSON, or the bare text (older pages). */
function parseClone(raw: string): { text: string; title: string; language: string } {
  try {
    const v = JSON.parse(raw) as unknown;
    if (v && typeof v === "object" && typeof (v as { text?: unknown }).text === "string") {
      const o = v as { text: string; title?: unknown; language?: unknown };
      return { text: o.text, title: typeof o.title === "string" ? o.title : "", language: typeof o.language === "string" ? o.language : "" };
    }
  } catch {}
  return { text: raw, title: "", language: "" };
}

export default () => ({
  text: "",
  title: "",
  /** "" = automatic (nothing stored: the viewer guesses from the title or the text). */
  language: "",
  languages: LANGUAGE_CHOICES,
  password: "",
  showPw: false,
  burn: false,
  burnPreset: false,
  pwRequired: false,
  expiration: "1d",
  expirations: [] as { value: string; label: string }[],
  maxSize: DEFAULT_CONFIG.max_size,
  lines: 1,
  bytes: 0,
  gutter: "1",
  busy: false,
  error: "",
  warn: "",
  result: null as Published | null,
  copied: false,
  tokenCopied: false,
  deleted: false,
  /** The editor shows the paste as readers will see it (read only) instead of the textarea. */
  previewing: false,
  /** Markdown shown rendered in the preview. */
  previewMd: false,
  /** Language the preview is highlighted with, "" while plain. */
  previewLang: "",
  previewDetected: false,
  previewWrap: false,
  previewNote: "",

  async init() {
    // Plaintext handed over by "new paste from this" must not outlive this page.
    window.addEventListener("pagehide", () => {
      try {
        sessionStorage.removeItem(CLONE_KEY);
      } catch {}
    });
    try {
      const clone = sessionStorage.getItem(CLONE_KEY);
      if (clone !== null) {
        sessionStorage.removeItem(CLONE_KEY);
        const c = parseClone(clone);
        this.text = c.text;
        this.title = c.title;
        this.language = LANGUAGE_CHOICES.some((l) => l.id === c.language) ? c.language : "";
        this.count(c.text);
      }
    } catch {}
    if (!hasCrypto()) this.error = msgNoCrypto();
    let cfg = DEFAULT_CONFIG;
    try {
      cfg = await getConfig();
    } catch {
      this.warn = t("js.config_failed");
    }
    this.maxSize = cfg.max_size;
    const { list, def } = expirationChoices(cfg);
    this.expirations = list.map((value) => ({ value, label: expirationLabel(value) }));
    this.expiration = def;
    this.applyPresets(list);
    document.getElementById("editor")?.focus();
  },

  /** Options preset by the link (`?expires=1h&burn=1&password=1`); invalid values are ignored. */
  applyPresets(allowed: string[]) {
    const p = parsePresets(location.search, allowed);
    if (p.expires) this.expiration = p.expires;
    this.burnPreset = this.burn = p.burn ?? false;
    this.pwRequired = p.password ?? false;
    if (p.passwordIgnored) {
      this.warn = t("js.password_ignored");
      // At least drop it from this history entry.
      const url = new URL(location.href);
      url.searchParams.delete("password");
      history.replaceState(history.state, "", url);
    }
  },

  count(v: string) {
    const lines = countLines(v);
    if (lines !== this.lines || !this.gutter) {
      this.gutter = Array.from({ length: lines }, (_, i) => i + 1).join("\n");
    }
    this.lines = lines;
    this.bytes = encoder.encode(v).length;
  },
  onInput(e: Event) {
    this.error = "";
    this.count((e.target as HTMLTextAreaElement).value);
  },
  onScroll(e: Event) {
    const g = document.getElementById("gutter");
    if (g) g.scrollTop = (e.target as HTMLTextAreaElement).scrollTop;
  },
  onTab(e: KeyboardEvent) {
    if (e.shiftKey || e.ctrlKey || e.altKey || e.metaKey) return;
    e.preventDefault();
    const ta = e.target as HTMLTextAreaElement;
    if (!document.execCommand("insertText", false, "\t")) {
      ta.setRangeText("\t", ta.selectionStart, ta.selectionEnd, "end");
      ta.dispatchEvent(new Event("input", { bubbles: true }));
    }
  },

  togglePreview() {
    if (this.previewing) {
      this.closePreview();
      setTimeout(() => document.getElementById("editor")?.focus(), 0);
      return;
    }
    if (!this.text.trim()) return;
    this.previewing = true;
    void this.renderPreview();
  },
  closePreview() {
    previewRun++;
    this.previewing = false;
  },
  /** Title or language changed: the preview follows. */
  refreshPreview() {
    if (this.previewing) void this.renderPreview();
  },
  /** Renders the text like the viewer does (view.ts): same language choice, same safe DOM. */
  async renderPreview() {
    const run = ++previewRun;
    const current = () => run === previewRun && this.previewing;
    const text = this.text;
    const lang = this.language || languageFromTitle(this.title.trim())?.id;
    const content = document.getElementById("preview-content");
    const gutter = document.getElementById("preview-gutter");
    const hl = document.getElementById("preview-hl");
    const md = document.getElementById("preview-md");
    if (!content || !gutter || !hl || !md) return;
    // Long lines wrap on phones, as in the viewer.
    this.previewWrap = matchMedia("(max-width: 639px)").matches;
    this.previewLang = "";
    this.previewDetected = false;
    this.previewNote = "";
    this.previewMd = canPreviewMarkdown(text, lang);
    content.textContent = text;
    gutter.textContent = gutterText(countLines(text));
    hl.replaceChildren();
    md.replaceChildren();
    const colored = highlightInto(hl, text, lang, current);
    if (this.previewMd) {
      try {
        await renderMarkdownInto(md, text, current);
      } catch {
        if (current()) {
          this.previewMd = false;
          this.previewNote = t("js.preview_failed");
        }
      }
    }
    const r = await colored;
    if (r && current()) {
      this.previewLang = r.language;
      this.previewDetected = r.detected;
    }
  },
  get editing(): boolean {
    return !this.previewing;
  },
  get previewLabel(): string {
    return this.previewing ? t("js.edit") : t("js.preview");
  },
  get previewDisabled(): boolean {
    return !this.previewing && this.text.trim() === "";
  },
  get showPreviewCode(): boolean {
    return !this.previewMd;
  },
  get previewMarkdown(): boolean {
    return this.previewMd;
  },
  get previewColored(): boolean {
    return this.previewLang !== "";
  },
  get previewPlain(): boolean {
    return this.previewLang === "";
  },
  get previewCodeClass(): string {
    return this.previewWrap ? "code wrap" : "code";
  },
  get hasPreviewNote(): boolean {
    return this.previewing && this.previewNote !== "";
  },
  get editorHint(): string {
    if (!this.previewing) return t("js.editor_hint");
    if (this.previewMd) return t("js.hint_preview_md");
    const l = findLanguage(this.previewLang);
    if (!l) return t("js.hint_preview_plain");
    return t(this.previewDetected ? "js.hint_preview_lang_detected" : "js.hint_preview_lang", { language: languageLabel(l) });
  },

  get stats(): string {
    return t("js.stats", { lines: tn("js.lines", this.lines), size: fmtBytes(this.bytes), max: fmtBytes(this.maxSize) });
  },
  get over(): boolean {
    return this.bytes > this.maxSize;
  },
  get statsClass(): string {
    return this.over ? "font-medium text-error" : "";
  },
  get tooLargeMessage(): string {
    return tooLargeMessage(this.maxSize);
  },
  get createDisabled(): boolean {
    return this.busy || this.over;
  },
  get meterClass(): string {
    return this.over ? "meter over" : "meter";
  },
  get meterStyle(): Record<string, string> {
    return { width: Math.min(100, (this.bytes / this.maxSize) * 100) + "%" };
  },
  get canCreate(): boolean {
    return !this.busy && this.text.trim() !== "";
  },
  get shareHint(): string {
    return [
      this.burn ? t("js.share_burn") : "",
      this.password ? t("js.share_password") : "",
    ].filter(Boolean).join(" ");
  },
  /** The title breaks the format's rule (SPEC §2): too long in UTF-8 bytes, or a control character. */
  get titleInvalid(): boolean {
    const t = this.title.trim();
    return t !== "" && !validTitle(t);
  },
  get titleInvalidAttr(): string {
    return String(this.titleInvalid);
  },
  get titleError(): string {
    return t("js.bad_title", { max: MAX_TITLE_BYTES });
  },
  get autoLabel(): string {
    const l = languageFromTitle(this.title);
    return l ? t("js.auto_from_title", { language: languageLabel(l) }) : t("js.auto");
  },
  get burnLabel(): string {
    return this.burn ? "true" : "false";
  },
  get createLabel(): string {
    return this.busy ? t("js.encrypting") : t("js.create_paste");
  },
  get copyLabel(): string {
    return this.copied ? t("js.copied") : t("js.copy");
  },
  togglePw() {
    this.showPw = !this.showPw;
  },
  toggleBurn() {
    this.burn = !this.burn;
  },
  selectAll(e: Event) {
    (e.target as HTMLInputElement).select();
  },
  get pwLabel(): string {
    return this.pwRequired ? t("js.pw_required") : t("js.pw_optional");
  },
  get pwPlaceholder(): string {
    return this.pwRequired ? t("js.pw_placeholder_required") : t("js.pw_placeholder");
  },
  get pwRequiredLabel(): string {
    return String(this.pwRequired);
  },
  get pwPressed(): string {
    return String(this.showPw);
  },
  get pwType(): string {
    return this.showPw ? "text" : "password";
  },

  async create() {
    if (this.result || this.busy) return;
    if (!this.text.trim()) {
      this.error = t("js.write_first");
      return;
    }
    if (this.over) {
      // The size alert is already shown under the editor.
      this.closePreview();
      setTimeout(() => document.getElementById("editor")?.focus(), 0);
      return;
    }
    if (this.titleInvalid) {
      this.error = this.titleError;
      document.getElementById("title")?.focus();
      return;
    }
    if (this.pwRequired && !this.password) {
      this.error = t("js.pw_link_asks");
      document.getElementById("pw")?.focus();
      return;
    }
    this.busy = true;
    this.error = "";
    try {
      this.result = await publish(location.origin, this.text, {
        password: this.password,
        burn: this.burn,
        expiresIn: this.expiration,
        maxSize: this.maxSize,
        title: this.title.trim(),
        language: this.language,
      });
      this.closePreview();
      this.text = "";
      this.title = "";
      this.language = "";
      this.password = "";
      this.deleted = false;
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  },

  async copyLink() {
    if (!this.result) return;
    if (await copyText(this.result.url)) {
      this.copied = true;
      setTimeout(() => (this.copied = false), 1800);
    }
  },
  async copyToken() {
    if (!this.result) return;
    if (await copyText(this.result.token)) {
      this.tokenCopied = true;
      setTimeout(() => (this.tokenCopied = false), 1800);
    }
  },
  async remove() {
    if (!this.result) return;
    try {
      await deletePaste(this.result.id, this.result.token);
      this.deleted = true;
    } catch (e) {
      this.error = errorMessage(e);
    }
  },
  showQr() {
    if (this.result && !this.deleted) openQRDialog(this.result.url, t("js.qr_label_share"));
  },
  reset() {
    this.result = null;
    this.error = "";
    this.count("");
    this.burn = this.burnPreset;
    setTimeout(() => document.getElementById("editor")?.focus(), 0);
  },
  get resultUrl(): string {
    return this.result?.url ?? "";
  },
  get resultToken(): string {
    return this.result?.token ?? "";
  },
  get resultHref(): string {
    return this.result?.url ?? "#";
  },
  get hasResult(): boolean {
    return this.result !== null;
  },
  get noResult(): boolean {
    return this.result === null;
  },
  get canDelete(): boolean {
    return !this.deleted;
  },
  onShortcut(e: KeyboardEvent) {
    e.preventDefault();
    void this.create();
  },
  onCopyShortcut(e: KeyboardEvent) {
    if (!this.result) return;
    e.preventDefault();
    void this.copyLink();
  },
});
