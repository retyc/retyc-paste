// Build the frontend into web/dist: bundle JS, run Tailwind, render HTML pages, hash + precompress assets.
import { createHash } from "node:crypto";
import { brotliCompressSync, constants } from "node:zlib";
import { cp, mkdir, readdir, rm } from "node:fs/promises";
import { join, resolve } from "node:path";

const root = resolve(import.meta.dir, "..");
const src = join(root, "src");
const dist = join(root, "dist");
const tmp = join(root, ".build");

const log = (...a: unknown[]) => console.log(...a);
const hash = (b: string | Uint8Array) => createHash("sha256").update(b).digest("hex").slice(0, 10);

/** Written to dist/assets with a content hash; returns its public URL. */
async function emit(name: string, ext: string, data: string | Uint8Array): Promise<string> {
  const file = `assets/${name}-${hash(data)}.${ext}`;
  await Bun.write(join(dist, file), data);
  return "/" + file;
}

async function cleanDist() {
  await mkdir(dist, { recursive: true });
  for (const f of await readdir(dist)) if (f !== ".gitkeep") await rm(join(dist, f), { recursive: true, force: true });
  await rm(tmp, { recursive: true, force: true });
  await mkdir(tmp, { recursive: true });
}

/**
 * Bundles an entry point. With `split`, dynamic imports (highlight.js grammars, marked)
 * become chunks loaded on demand, written to dist/assets under content-hashed names that the
 * entry imports relatively.
 */
async function bundle(entry: string, name: string, split = false): Promise<string> {
  const outdir = join(tmp, "js", name);
  const out = await Bun.build({
    entrypoints: [join(src, "ts", entry)],
    outdir,
    naming: { entry: `${name}.js`, chunk: "chunk-[hash].[ext]" },
    splitting: split,
    minify: true,
    target: "browser",
    format: "esm",
    // Alpine's CSP build enumerates window globals; some (fenced frames) throw in Chromium.
    plugins: [
      {
        name: "alpine-globals-fix",
        setup(b) {
          b.onLoad({ filter: /@alpinejs\/csp\/dist\/module\.esm\.js$/ }, async ({ path }) => {
            const needle = 'key === "styleMedia" || key === "sharedStorage"';
            const src = await Bun.file(path).text();
            if (!src.includes(needle)) throw new Error("alpine-globals-fix: upstream Alpine changed, patch no longer applies");
            const patched = src.replace(
              needle,
              needle + ' || key === "fence" || key === "Fence" || key === "FencedFrameConfig" || key === "HTMLFencedFrameElement"',
            );
            if (patched === src) throw new Error("alpine-globals-fix: replacement did not happen");
            return { contents: patched, loader: "js" };
          });
        },
      },
    ],
  });
  if (!out.success) {
    for (const l of out.logs) console.error(l);
    throw new Error("JS build failed");
  }
  for (const o of out.outputs) {
    if (o.kind !== "chunk") continue;
    const file = o.path.slice(outdir.length + 1);
    if (!/^chunk-[a-z0-9]+\.js$/.test(file)) throw new Error(`unexpected chunk name ${file}`);
    await Bun.write(join(dist, "assets", file), await Bun.file(o.path).text());
  }
  return emit(name, "js", await Bun.file(join(outdir, `${name}.js`)).text());
}

async function css(): Promise<{ url: string; fonts: Record<string, string> }> {
  const outFile = join(tmp, "app.css");
  const p = Bun.spawn(
    ["bun", "--bun", join(root, "node_modules/.bin/tailwindcss"), "-i", join(src, "css/main.css"), "-o", outFile, "--minify"],
    { cwd: root, stdout: "inherit", stderr: "inherit" },
  );
  if ((await p.exited) !== 0) throw new Error("Tailwind failed");
  let text = await Bun.file(outFile).text();
  const fonts: Record<string, string> = {};
  for (const w of ["400", "500", "700"]) {
    const data = new Uint8Array(await Bun.file(join(root, `node_modules/@fontsource/dm-sans/files/dm-sans-latin-${w}-normal.woff2`)).arrayBuffer());
    const url = await emit(`dm-sans-${w}`, "woff2", data);
    fonts[w] = url;
    text = text.replaceAll(`/assets/fonts/dm-sans-${w}.woff2`, url);
  }
  return { url: await emit("app", "css", text), fonts };
}

/**
 * Colour presets (src/themes/<name>.css, only CSS custom properties) emitted as hashed assets.
 * dist/themes.json maps each selectable theme to its stylesheet URL ("" for the built-in look):
 * the server reads it to validate `theme` and to link the chosen preset.
 */
async function themes(): Promise<Record<string, string>> {
  const out: Record<string, string> = { retyc: "" };
  for (const f of (await readdir(join(src, "themes"))).sort()) {
    if (!f.endsWith(".css")) continue;
    const name = f.slice(0, -4);
    if (name === "retyc") throw new Error("themes/retyc.css: the default theme has no stylesheet");
    const text = (await Bun.file(join(src, "themes", f)).text()).replace(/\/\*[\s\S]*?\*\//g, "").replace(/\s+/g, " ").trim();
    out[name] = await emit(`theme-${name}`, "css", text);
  }
  return out;
}

// ---------- Templates ----------
interface IconSet {
  width?: number;
  icons: Record<string, { body: string; width?: number }>;
  aliases?: Record<string, { parent: string }>;
}
const lucide = (await Bun.file(join(root, "node_modules/@iconify-json/lucide/icons.json")).json()) as IconSet;
const simple = (await Bun.file(join(root, "node_modules/@iconify-json/simple-icons/icons.json")).json()) as IconSet;

function icon(spec: string, cls = ""): string {
  const [set, name] = spec.includes(":") ? (spec.split(":") as [string, string]) : (["lucide", spec] as const);
  const data = set === "si" ? simple : lucide;
  const ic = data.icons[name] ?? data.icons[data.aliases?.[name]?.parent ?? ""];
  if (!ic) throw new Error(`unknown icon ${spec}`);
  const fill = set === "si" ? ' fill="currentColor"' : "";
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${ic.width ?? data.width ?? 24} ${data.width ?? 24}" class="${cls}" aria-hidden="true"${fill}>${ic.body}</svg>`;
}

// ---------- Languages ----------
type Catalog = Record<string, string>;
/** Language of the source texts, written at the root of dist; the others go under dist/i18n/<lang>/. */
const SOURCE_LANG = "en";
/** Pages whose prose is translated as a whole (pages/<name>.<lang>.html) rather than key by key. */
const LONG_PAGES = ["about", "docs"];

async function loadCatalogs(): Promise<Record<string, Catalog>> {
  const out: Record<string, Catalog> = {};
  for (const f of (await readdir(join(src, "i18n"))).sort()) {
    if (!f.endsWith(".json")) continue;
    const lang = f.slice(0, -5);
    if (!/^[a-z]{2,3}$/.test(lang)) throw new Error(`i18n/${f}: the file name must be a lowercase language code`);
    out[lang] = (await Bun.file(join(src, "i18n", f)).json()) as Catalog;
  }
  if (!out[SOURCE_LANG]) throw new Error(`i18n/${SOURCE_LANG}.json is missing`);
  for (const [lang, c] of Object.entries(out))
    for (const k of ["meta.name", "meta.og_locale"]) if (!c[k]) throw new Error(`i18n/${lang}.json: ${k} is required`);
  // English first, then alphabetical.
  return Object.fromEntries(Object.entries(out).sort(([a], [b]) => (a === SOURCE_LANG ? -1 : b === SOURCE_LANG ? 1 : a.localeCompare(b))));
}
const catalogs = await loadCatalogs();
const langs = Object.keys(catalogs);

/** Lookup in a language, falling back to English (with a warning, once per key). */
function translator(lang: string): (key: string) => string {
  const warned = new Set<string>();
  return (key) => {
    const v = catalogs[lang]![key];
    if (v !== undefined) return v;
    const en = catalogs[SOURCE_LANG]![key];
    if (en === undefined) throw new Error(`unknown i18n key ${key}`);
    if (!warned.has(key)) {
      warned.add(key);
      console.warn(`warning: i18n/${lang}.json has no ${key}: using English`);
    }
    return en;
  };
}
/**
 * Text that mentions the AI features: when the catalog has a `<key>_no_ai` variant, both are
 * written in ui markers and the server keeps the one matching ui_hide=ai.
 */
function aiAware(tr: (key: string) => string, key: string, map: (s: string) => string = (s) => s): string {
  if (catalogs[SOURCE_LANG]![`${key}_no_ai`] === undefined) return map(tr(key));
  return `<!--ui:ai-->${map(tr(key))}<!--/ui:ai--><!--ui:!ai-->${map(tr(`${key}_no_ai`))}<!--/ui:!ai-->`;
}
/** Keys with the "js." prefix are shipped to the browser, in each page. */
function clientCatalog(tr: (key: string) => string): Catalog {
  return Object.fromEntries(Object.keys(catalogs[SOURCE_LANG]!).filter((k) => k.startsWith("js.")).map((k) => [k, tr(k)]));
}
/** Public location of a page rendered in lang. */
const outPath = (lang: string, out: string) => (lang === SOURCE_LANG ? out : `i18n/${lang}/${out}`);

interface Page {
  src: string;
  out: string;
  /** Public path, for the canonical URL and the sitemap; unset for pages that are not indexed. */
  path?: string;
  robots?: string;
  /** Builds the JSON-LD graph of the page from its rendered content and the translator. */
  jsonld?: (content: string, tr: (key: string) => string, lang: string) => object[];
}
/** Replaced by the server with its public origin (internal/server/static.go). */
const ORIGIN = "%%ORIGIN%%";
/** Site name (config site_name), replaced by the server: HTML-escaped in HTML, as a JSON string body in JSON. */
const NAME = "%%SITE_NAME%%";
const NAME_JSON = "%%SITE_NAME_JSON%%";
/** Name the page length limits are checked against. */
const DEFAULT_NAME = "retyc-paste";

const RETYC = {
  "@type": "Organization",
  "@id": "https://retyc.com/#organization",
  name: "Retyc",
  url: "https://retyc.com/",
  logo: { "@type": "ImageObject", url: `${ORIGIN}/icon-512.png`, width: 512, height: 512 },
};
const SITE = { "@type": "WebSite", "@id": `${ORIGIN}/#website`, name: NAME_JSON, url: `${ORIGIN}/`, publisher: { "@id": RETYC["@id"] } };
const breadcrumb = (name: string, path: string) => ({
  "@type": "BreadcrumbList",
  itemListElement: [
    { "@type": "ListItem", position: 1, name: NAME_JSON, item: `${ORIGIN}/` },
    { "@type": "ListItem", position: 2, name, item: `${ORIGIN}${path}` },
  ],
});
const text = (html: string) =>
  html
    .replace(/<svg[\s\S]*?<\/svg>/g, "")
    .replace(/<[^>]+>/g, "")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/&amp;/g, "&")
    .replace(/\s+/g, " ")
    .trim();
/** FAQ entries read from the visible #faq section (h3 question, following p answer). */
function faq(content: string): object {
  const section = content.match(/<section id="faq"[\s\S]*?<\/section>/)?.[0] ?? "";
  const items = [...section.matchAll(/<h3>([\s\S]*?)<\/h3>\s*<p>([\s\S]*?)<\/p>/g)];
  if (items.length < 3) throw new Error("about: FAQ section not found");
  return {
    "@type": "FAQPage",
    "@id": `${ORIGIN}/about#faq`,
    mainEntity: items.map((m) => ({ "@type": "Question", name: text(m[1]!), acceptedAnswer: { "@type": "Answer", text: text(m[2]!) } })),
  };
}

const pages: Page[] = [
  {
    src: "index",
    out: "index.html",
    path: "/",
    jsonld: (_, tr) => [
      SITE,
      {
        "@type": "WebApplication",
        "@id": `${ORIGIN}/#app`,
        name: NAME_JSON,
        url: `${ORIGIN}/`,
        description: tr("ld.app_description"),
        applicationCategory: "DeveloperApplication",
        applicationSubCategory: "UtilitiesApplication",
        operatingSystem: "Any",
        browserRequirements: tr("ld.browser_requirements"),
        isAccessibleForFree: true,
        offers: { "@type": "Offer", price: "0", priceCurrency: "EUR" },
        image: `${ORIGIN}/og.png`,
        license: "https://www.gnu.org/licenses/agpl-3.0.html",
        sameAs: ["https://github.com/retyc/retyc-paste"],
        author: RETYC,
        publisher: { "@id": RETYC["@id"] },
      },
    ],
  },
  {
    src: "about",
    out: "about.html",
    path: "/about",
    jsonld: (content, tr) => [
      { "@type": "AboutPage", "@id": `${ORIGIN}/about`, url: `${ORIGIN}/about`, name: tr("ld.about_name"), isPartOf: SITE, publisher: RETYC },
      breadcrumb(tr("ld.about_crumb"), "/about"),
      faq(content),
    ],
  },
  {
    src: "docs",
    out: "docs.html",
    path: "/docs",
    jsonld: (_, tr, lang) => [
      {
        "@type": "TechArticle",
        "@id": `${ORIGIN}/docs`,
        url: `${ORIGIN}/docs`,
        headline: tr("ld.docs_headline"),
        description: tr("ld.docs_description"),
        inLanguage: lang,
        image: `${ORIGIN}/og.png`,
        isPartOf: SITE,
        author: RETYC,
        publisher: RETYC,
      },
      breadcrumb(tr("ld.docs_crumb"), "/docs"),
    ],
  },
  { src: "paste", out: "paste.html", robots: "noindex, nofollow, noarchive" },
  { src: "404", out: "404.html" },
];
for (const lang of langs) {
  const tr = translator(lang);
  for (const p of pages) {
    for (const suffix of ["", "_no_ai"]) {
      const tkey = `page.${p.src}.title${suffix}`;
      const dkey = `page.${p.src}.description${suffix}`;
      if (suffix && catalogs[SOURCE_LANG]![tkey] === undefined && catalogs[SOURCE_LANG]![dkey] === undefined) continue;
      const title = `${tr(catalogs[SOURCE_LANG]![tkey] === undefined ? `page.${p.src}.title` : tkey)} — ${DEFAULT_NAME}`;
      if (title.length > 60) throw new Error(`${lang}/${p.out}: title must be ≤ 60 chars with the brand last`);
      const desc = tr(catalogs[SOURCE_LANG]![dkey] === undefined ? `page.${p.src}.description` : dkey).replaceAll(NAME, DEFAULT_NAME);
      if (desc.length > 155) throw new Error(`${lang}/${p.out}: description is ${desc.length} chars (max 155)`);
    }
  }
}

async function renderPages(urls: { css: string; app: string; theme: string; mdWorker: string; fonts: Record<string, string> }) {
  const read = (p: string) => Bun.file(join(src, p)).text();
  const layout = await read("layout.html");
  const partials: Record<string, string> = {
    header: await read("partials/header.html"),
    footer: await read("partials/footer.html"),
    "ai-dialog": await read("partials/ai-dialog.html"),
    "qr-dialog": await read("partials/qr-dialog.html"),
  };
  const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
  for (const lang of langs) {
    const tr = translator(lang);
    const expand = (html: string): string =>
      html
        .replace(/\{\{partial:([\w-]+)\}\}/g, (_, n: string) => expand(partials[n] ?? ""))
        .replace(/\{\{i ([\w:-]+)(?: ([^}]*))?\}\}/g, (_, n: string, c?: string) => icon(n, c))
        .replace(/\{\{t:([\w.-]+)(\|attr)?\}\}/g, (_, k: string, attr?: string) => (attr ? esc(tr(k)) : tr(k)));
    for (const p of pages) {
      let content = await read(`pages/${p.src}.html`);
      if (lang !== SOURCE_LANG) {
        const file = join(src, `pages/${p.src}.${lang}.html`);
        if (await Bun.file(file).exists()) content = await Bun.file(file).text();
        else if (LONG_PAGES.includes(p.src)) console.warn(`warning: pages/${p.src}.${lang}.html is missing: using English`);
      }
      let html = layout.replace("{{content}}", content);
      // JSON-LD is data, not script: script-src 'self' does not apply to it. "<" is escaped so
      // the text can never close the element.
      const data = (v: unknown) => JSON.stringify(v).replace(/</g, "\\u003c");
      const ld = p.jsonld
        ? `<script type="application/ld+json">${data({ "@context": "https://schema.org", "@graph": p.jsonld(content, tr, lang) })}</script>`
        : "";
      // The page path of this language: the source language is the plain path, the others add ?lang=.
      const href = p.path ? `${ORIGIN}${p.path}${lang === SOURCE_LANG ? "" : `?lang=${lang}`}` : "";
      // hreflang alternates, wrapped in <!--lang:xx--> markers: the server drops the disabled languages.
      const alternates =
        p.path && langs.length > 1
          ? [
              ...langs.map((l) => `<!--lang:${l}--><link rel="alternate" hreflang="${l}" href="${ORIGIN}${p.path}?lang=${l}"><!--/lang:${l}-->`),
              `<link rel="alternate" hreflang="x-default" href="${ORIGIN}${p.path}">`,
            ].join("\n")
          : "";
      html = expand(html)
        .replaceAll("{{lang}}", lang)
        .replaceAll("{{og_locale}}", esc(tr("meta.og_locale")))
        .replaceAll("{{title}}", `${aiAware(tr, `page.${p.src}.title`, esc)} — ${NAME}`)
        .replaceAll("{{description}}", aiAware(tr, `page.${p.src}.description`, esc))
        .replaceAll("{{robots}}", p.robots ?? (p.path ? "index, follow" : "noindex, nofollow"))
        .replace("{{canonical}}", p.path ? `<link rel="canonical" href="${href}">` : "")
        .replace("{{alternates}}", alternates)
        .replace("{{jsonld}}", ld)
        .replace("{{i18n}}", `<script type="application/json" id="i18n">${data(clientCatalog(tr))}</script>`)
        .replace("{{og:url}}", p.path ? `<meta property="og:url" content="${href}">` : "")
        .replace("{{asset:app.css}}", urls.css)
        .replace("{{asset:app.js}}", urls.app)
        .replace("{{asset:theme.js}}", urls.theme)
        .replace("{{asset:md-worker.js}}", urls.mdWorker)
        .replace("{{font:400}}", urls.fonts["400"]!);
      const left = html.match(/\{\{[^}]*\}\}/);
      if (left) throw new Error(`${lang}/${p.out}: unresolved ${left[0]}`);
      await Bun.write(join(dist, outPath(lang, p.out)), html.replace(/\n{2,}/g, "\n"));
    }
  }
}

/** dist/locales.json: the languages of this build, read by the server to validate and negotiate languages. */
async function localesManifest() {
  const out = Object.fromEntries(
    langs.map((l) => [l, { name: catalogs[l]!["meta.name"], og_locale: catalogs[l]!["meta.og_locale"], footer_text: translator(l)("footer.text") }]),
  );
  await Bun.write(join(dist, "locales.json"), JSON.stringify(out, null, 2) + "\n");
}

/** Pages a deployment can hide (config ui_hide), by public path: their sitemap entry is wrapped in markers. */
const HIDABLE: Record<string, string> = { "/about": "about", "/docs": "docs" };

/** sitemap.xml with the indexed pages; the server drops it when PUBLIC_URL is unset. */
async function sitemap() {
  const lastmod = new Date().toISOString().slice(0, 10);
  const urls = pages
    .filter((p) => p.path)
    .map((p) => {
      const url = `<url><loc>${ORIGIN}${p.path}</loc><lastmod>${lastmod}</lastmod></url>`;
      const ui = HIDABLE[p.path!];
      return `  ${ui ? `<!--ui:${ui}-->${url}<!--/ui:${ui}-->` : url}`;
    })
    .join("\n");
  await Bun.write(
    join(dist, "sitemap.xml"),
    `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${urls}\n</urlset>\n`,
  );
}

async function precompress() {
  const walk = async (dir: string): Promise<string[]> =>
    (await Promise.all(
      (await readdir(dir, { withFileTypes: true })).map((e) => (e.isDirectory() ? walk(join(dir, e.name)) : [join(dir, e.name)])),
    )).flat();
  let n = 0;
  for (const f of await walk(dist)) {
    if (!/\.(html|css|js|svg|txt|xml|webmanifest)$/.test(f)) continue;
    const data = new Uint8Array(await Bun.file(f).arrayBuffer());
    await Bun.write(f + ".gz", Bun.gzipSync(data, { level: 9 }));
    await Bun.write(
      f + ".br",
      brotliCompressSync(data, { params: { [constants.BROTLI_PARAM_QUALITY]: 11, [constants.BROTLI_PARAM_SIZE_HINT]: data.length } }),
    );
    n++;
  }
  return n;
}

const t0 = performance.now();
await cleanDist();
const [app, theme, mdWorker, style] = await Promise.all([
  bundle("main.ts", "app", true),
  bundle("theme.ts", "theme"),
  bundle("md-worker.ts", "md-worker"),
  css(),
]);
await renderPages({ css: style.url, app, theme, mdWorker, fonts: style.fonts });
await cp(join(src, "static"), dist, { recursive: true });
await Bun.write(join(dist, "themes.json"), JSON.stringify(await themes(), null, 2) + "\n");
await sitemap();
await localesManifest();
const n = await precompress();

const gz = (u: string) => Bun.gzipSync(new Uint8Array(require("node:fs").readFileSync(join(dist, u)))).length;
log(`built in ${Math.round(performance.now() - t0)} ms, ${n} files precompressed`);
for (const [label, u] of [["js", app], ["theme", theme], ["md", mdWorker], ["css", style.url]] as const)
  log(`  ${label.padEnd(6)} ${u.padEnd(34)} ${(gz(u) / 1024).toFixed(1)} KB gz`);
const chunks = (await readdir(join(dist, "assets"))).filter((f) => /^chunk-[a-z0-9]+\.js$/.test(f));
const chunkGz = chunks.reduce((n, f) => n + gz(`assets/${f}`), 0);
log(`  chunks ${String(chunks.length).padEnd(34)} ${(chunkGz / 1024).toFixed(1)} KB gz (loaded on demand)`);
