import { afterEach, expect, test } from "bun:test";
import { readdirSync } from "node:fs";
import { join } from "node:path";
import en from "../src/i18n/en.json";
import { fmtNumber, languageCookie, setCatalog, t, tn } from "../src/ts/i18n";
import { fmtBytes, fmtRemaining } from "../src/ts/util";

const dir = join(import.meta.dir, "../src/i18n");
const src = join(import.meta.dir, "../src");
const catalogs: Record<string, Record<string, string>> = {};
for (const f of readdirSync(dir).filter((f) => f.endsWith(".json"))) catalogs[f.slice(0, -5)] = await Bun.file(join(dir, f)).json();

const placeholders = (s: string) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]!).sort();

test("every language has exactly the keys and placeholders of English", () => {
  expect(Object.keys(catalogs)).toContain("en");
  const keys = Object.keys(en).sort();
  for (const [lang, c] of Object.entries(catalogs)) {
    expect(Object.keys(c).sort(), lang).toEqual(keys);
    for (const k of keys) {
      expect(typeof c[k], `${lang}: ${k}`).toBe("string");
      expect(c[k]!.trim(), `${lang}: ${k}`).not.toBe("");
      expect(placeholders(c[k]!), `${lang}: ${k}`).toEqual(placeholders((en as Record<string, string>)[k]!));
    }
    expect(c["meta.og_locale"], lang).toMatch(/^[a-z]{2}_[A-Z]{2}$/);
  }
});

test("catalog markup keeps the same tags and %%placeholders%% as English", () => {
  const shape = (s: string) => (s.match(/<\/?[a-z]+|%%[A-Z_]+%%/g) ?? []).join(" ");
  for (const [lang, c] of Object.entries(catalogs))
    for (const [k, v] of Object.entries(en)) expect(shape(c[k]!), `${lang}: ${k}`).toBe(shape(v));
});

test("plural keys come with one and other", () => {
  for (const [lang, c] of Object.entries(catalogs))
    for (const k of Object.keys(c).filter((k) => k.endsWith(".one"))) expect(c[k.replace(/\.one$/, ".other")], `${lang}: ${k}`).toBeDefined();
});

test("templates and scripts only use known keys", async () => {
  const files: string[] = [];
  const walk = (d: string) => {
    for (const e of readdirSync(d, { withFileTypes: true })) {
      if (e.isDirectory()) walk(join(d, e.name));
      else if (/\.(html|ts)$/.test(e.name)) files.push(join(d, e.name));
    }
  };
  walk(src);
  files.push(join(import.meta.dir, "../scripts/build.ts"));
  const keys = new Set(Object.keys(en));
  for (const f of files) {
    const text = await Bun.file(f).text();
    for (const m of text.matchAll(/\{\{t:([\w.-]+)(?:\|attr)?\}\}/g)) expect(keys.has(m[1]!), `${f}: ${m[1]}`).toBe(true);
    for (const m of text.matchAll(/\btn?\("([\w.-]+)"/g)) {
      const k = m[1]!;
      expect(keys.has(k) || keys.has(`${k}.other`), `${f}: ${k}`).toBe(true);
    }
  }
});

test("page titles and descriptions fit the SEO limits in every language", () => {
  for (const [lang, c] of Object.entries(catalogs))
    for (const p of ["index", "about", "docs", "paste", "404"]) {
      expect(`${c[`page.${p}.title`]} — retyc-paste`.length, `${lang}: ${p} title`).toBeLessThanOrEqual(60);
      expect(c[`page.${p}.description`]!.replaceAll("%%SITE_NAME%%", "retyc-paste").length, `${lang}: ${p} description`).toBeLessThanOrEqual(155);
    }
});

test("long pages are translated with the same structure", async () => {
  const shape = (s: string) =>
    [...s.matchAll(/ id="([^"]+)"|href="(#[^"]*)"|\{\{[^}]*\}\}|<!--[^>]*-->|<(h[1-6]|section|table|pre|ul|ol|li|p|a|code|div)\b/g)].map((m) => m[0]).join("|");
  for (const lang of Object.keys(catalogs).filter((l) => l !== "en"))
    for (const page of ["about", "docs"]) {
      const file = Bun.file(join(src, "pages", `${page}.${lang}.html`));
      expect(await file.exists(), `${page}.${lang}.html`).toBe(true);
      expect(shape(await file.text()), `${page}.${lang}.html`).toBe(shape(await Bun.file(join(src, "pages", `${page}.html`)).text()));
    }
});

afterEach(() => setCatalog(Object.fromEntries(Object.entries(en).filter(([k]) => k.startsWith("js.")))));

test("t fills placeholders and returns unknown keys as is", () => {
  setCatalog({ a: "Hello {name}, {n} new", b: "{x}" });
  expect(t("a", { name: "Ada", n: 3 })).toBe("Hello Ada, 3 new");
  expect(t("a", { name: "Ada" })).toBe("Hello Ada, {n} new");
  expect(t("b", { x: "<b>" })).toBe("<b>");
  expect(t("missing.key")).toBe("missing.key");
});

test("tn picks the plural form of the page language", () => {
  expect(tn("js.lines", 1)).toBe("1 line");
  expect(tn("js.lines", 0)).toBe("0 lines");
  expect(tn("js.lines", 12)).toBe("12 lines");
});

test("sizes, durations and numbers use the strings of the catalog", () => {
  expect(fmtBytes(512)).toBe("512 B");
  expect(fmtBytes(2048)).toBe("2.0 KB");
  expect(fmtBytes(5 * 1048576)).toBe("5.0 MB");
  expect(fmtRemaining(26 * 3600 * 1000)).toBe("1d 2h");
  expect(fmtRemaining(90_000)).toBe("1m 30s");
  expect(fmtNumber(1.5, 1)).toBe("1.5");
  setCatalog({ "js.size_kb": "{n} Ko", "js.remaining_hm": "{h} h {m} min" });
  expect(fmtBytes(2048)).toBe("2.0 Ko");
  expect(fmtRemaining(3_700_000)).toBe("1 h 1 min");
});

test("the language cookie lasts a year, is same-site and Secure over https", () => {
  expect(languageCookie("fr", false)).toBe("lang=fr; Path=/; Max-Age=31536000; SameSite=Lax");
  expect(languageCookie("fr", true)).toBe("lang=fr; Path=/; Max-Age=31536000; SameSite=Lax; Secure");
});
