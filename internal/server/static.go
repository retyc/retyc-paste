package server

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/retyc/retyc-paste/internal/config"
	"github.com/retyc/retyc-paste/internal/palette"
	"github.com/retyc/retyc-paste/internal/store"
)

const (
	cacheImmutable = "public, max-age=31536000, immutable"
	cachePage      = "no-cache"
	cacheRootFile  = "public, max-age=3600"
)

// originPlaceholder is written by the frontend build where an absolute URL
// needs the instance origin (canonical, Open Graph, sitemap...), unknown at
// build time. loadStatic replaces it with the configured public URL.
const originPlaceholder = "%%ORIGIN%%"

// versionPlaceholder is written by the frontend build where the server version
// is shown (footer). loadStatic replaces it in root HTML pages.
const versionPlaceholder = "%%VERSION%%"

// Placeholders written by the frontend build for the branding options
// (docs/SPEC.md section 8). withBranding replaces them in one pass over each
// root page, so an operator value is never expanded a second time.
const (
	siteNamePlaceholder      = "%%SITE_NAME%%"      // HTML-escaped name
	siteNameJSONPlaceholder  = "%%SITE_NAME_JSON%%" // body of a JSON string (JSON-LD, web manifest)
	siteBrandPlaceholder     = "%%SITE_BRAND%%"     // header brand markup
	logoSrcPlaceholder       = "%%LOGO_SRC%%"       // header logo URL
	footerTextPlaceholder    = "%%FOOTER_TEXT%%"
	footerLinkPlaceholder    = "%%FOOTER_LINK%%"
	colorSchemePlaceholder   = "%%COLOR_SCHEME%%"
	uiHidePlaceholder        = "%%UI_HIDE%%"
	themeLinksPlaceholder    = "%%THEME_LINKS%%"
	themeColorPlaceholder    = "%%THEME_COLOR%%"    // content of <meta name="theme-color">
	iconLinksPlaceholder     = "%%ICON_LINKS%%"     // <link rel="icon"> and apple-touch-icon tags
	manifestIconsPlaceholder = "%%MANIFEST_ICONS%%" // items of the "icons" array of the web manifest
	langOptionsPlaceholder   = "%%LANG_OPTIONS%%"   // <option> list of the language picker
)

// defaultThemeColor is the theme-color of the stock look (the dark header colour).
const defaultThemeColor = "#131a36"

// bandBgVar finds the dark header colour a theme preset sets: it is the browser theme colour.
var bandBgVar = regexp.MustCompile(`--band-bg:\s*(#[0-9a-fA-F]{6})\b`)

// defaultBrand is the two-tone header text of the stock site name.
const defaultBrand = `retyc<span class="text-primary">-paste</span>`

const (
	// themesFile is written by the frontend build: theme name to stylesheet URL.
	themesFile = "themes.json"
	// localesFile is written by the frontend build: the languages of the build (see locale).
	localesFile = "locales.json"
	// localesDir holds the pages of the languages other than the source language (sourceLanguage).
	localesDir = "i18n/"
	// maxBrandingFile bounds each file of branding_dir.
	maxBrandingFile = config.MaxLogoFile
)

// brandingFiles are the root files branding_dir may replace.
var brandingFiles = []string{
	"logo.png", "logo.svg", "favicon.svg", "favicon.ico", "apple-touch-icon.png", "icon-192.png", "icon-512.png", "og.png",
}

// uiBlocks match the <!--ui:name-->...<!--/ui:name--> regions of the pages, one per ui_hide value
// (and its negation <!--ui:!name-->, kept only while name is not hidden).
var (
	uiBlocks = func() map[string]*regexp.Regexp {
		m := make(map[string]*regexp.Regexp)
		for _, f := range config.UIFeatures {
			for _, n := range []string{f, "!" + f} {
				m[n] = regexp.MustCompile(`(?s)<!--ui:` + regexp.QuoteMeta(n) + `-->.*?<!--/ui:` + regexp.QuoteMeta(n) + `-->`)
			}
		}
		return m
	}()
	uiMarker = regexp.MustCompile(`<!--/?ui:!?[a-z_]+-->`)
)

// uiHidden reports whether a UI element is removed: hidden by ui_hide, or useless as it is
// (a language picker offering a single language).
type uiHidden func(feature string) bool

// langBlocks match the <!--lang:xx-->...<!--/lang:xx--> regions of the pages (hreflang alternates),
// kept only for the enabled languages.
var (
	langMarker = regexp.MustCompile(`<!--/?lang:[a-z]+-->`)
	langBlock  = regexp.MustCompile(`(?s)<!--lang:([a-z]+)-->.*?<!--/lang:[a-z]+-->`)
)

// extraTypes covers extensions missing from some mime tables.
var extraTypes = map[string]string{
	".ico":         "image/x-icon",
	".webmanifest": "application/manifest+json",
	".xml":         "application/xml; charset=utf-8",
	".txt":         "text/plain; charset=utf-8",
}

// fallbackPage is served when the frontend has not been built.
func fallbackPage(cfg *config.Config) []byte {
	name := html.EscapeString(cfg.SiteName)
	var b strings.Builder
	b.WriteString(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + name + `</title></head>
<body><h1>` + name + `</h1>
<p>The web frontend is not built. The REST API is available under <code>/api/v1</code>.</p>
`)
	if cfg.FooterLinkText != "" && cfg.FooterLinkURL != "" {
		b.WriteString(`<p>Powered by <a href="` + html.EscapeString(cfg.FooterLinkURL) + `">` + html.EscapeString(cfg.FooterLinkText) + `</a>.</p>`)
	}
	b.WriteString("</body></html>\n")
	return []byte(b.String())
}

// variant is one encoding of a file.
type variant struct {
	data []byte
	etag string
}

type asset struct {
	ctype string
	plain variant
	br    *variant
	gz    *variant
}

// static is an in-memory copy of the built frontend with precompressed siblings.
type static struct {
	files  map[string]*asset
	themes map[string]string // theme name to stylesheet URL ("" for the built-in look)

	branded map[string]bool // root files supplied by branding_dir

	locales map[string]locale // languages of the build
	langs   []string          // enabled languages, source language first
	defLang string            // language when nothing else matches (default_language)
}

// staticOptions are the startup-time rewrites applied to the built frontend.
type staticOptions struct {
	// Origin (for example "https://paste.example.com", or "" when the public
	// URL is not configured) replaces the origin placeholder in root text
	// files; see withOrigin.
	Origin string
	// Version replaces the version placeholder in root HTML pages; see withVersion.
	Version string
	// Head, when not empty, is inserted before </head> in every root HTML page.
	Head string
	// Config holds the branding, theme and UI options.
	Config *config.Config
	Log    *slog.Logger
}

func newVariant(data []byte, suffix string) variant {
	sum := sha256.Sum256(data)
	return variant{data: data, etag: `"` + hex.EncodeToString(sum[:12]) + suffix + `"`}
}

// loadStatic loads the built frontend into memory and applies the startup
// rewrites of o. An unknown theme or an unusable branding file is an error.
func loadStatic(fsys fs.FS, o staticOptions) (*static, error) {
	if o.Config == nil {
		o.Config = config.Default()
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	st := &static{files: make(map[string]*asset), branded: make(map[string]bool), themes: map[string]string{config.DefaultTheme: ""}}
	if fsys == nil {
		if o.Config.Theme != config.DefaultTheme {
			return nil, st.unknownTheme(o.Config.Theme)
		}
		if err := st.withLanguages(o.Config); err != nil {
			return nil, err
		}
		return st, nil
	}
	compressed := make(map[string][]byte)
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(path.Base(name), ".") {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, ".br") || strings.HasSuffix(name, ".gz") {
			compressed[name] = data
			return nil
		}
		ctype := extraTypes[path.Ext(name)]
		if ctype == "" {
			ctype = mime.TypeByExtension(path.Ext(name))
		}
		if ctype == "" {
			ctype = http.DetectContentType(data)
		}
		st.files[name] = &asset{ctype: ctype, plain: newVariant(data, "")}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for name, data := range compressed {
		base, enc := name[:len(name)-3], name[len(name)-2:]
		a, ok := st.files[base]
		if !ok {
			// Orphan archive: serve as a regular file.
			st.files[name] = &asset{ctype: mime.TypeByExtension(path.Ext(name)), plain: newVariant(data, "")}
			continue
		}
		v := newVariant(data, "-"+enc)
		if enc == "br" {
			a.br = &v
		} else {
			a.gz = &v
		}
	}
	if err := st.loadThemes(); err != nil {
		return nil, err
	}
	if err := st.loadLocales(); err != nil {
		return nil, err
	}
	if err := st.withLanguages(o.Config); err != nil {
		return nil, err
	}
	if err := st.withBrandingDir(o.Config.BrandingDir, o.Log); err != nil {
		return nil, err
	}
	if err := st.withLogoFile(o.Config.Logo, o.Log); err != nil {
		return nil, err
	}
	themeLinks, themeColor, err := st.styleLinks(o.Config)
	if err != nil {
		return nil, err
	}
	if err := st.withOrigin(o.Origin); err != nil {
		return nil, err
	}
	if err := st.withVersion(o.Version); err != nil {
		return nil, err
	}
	if err := st.withBranding(o.Config, themeLinks, themeColor); err != nil {
		return nil, err
	}
	if err := st.withHead(o.Head); err != nil {
		return nil, err
	}
	return st, nil
}

func (st *static) unknownTheme(name string) error {
	names := make([]string, 0, len(st.themes))
	for n := range st.themes {
		names = append(names, n)
	}
	sort.Strings(names)
	return fmt.Errorf("theme: unknown theme %q (available: %s)", name, strings.Join(names, ", "))
}

// loadThemes reads the theme manifest written by the frontend build and removes
// it from the served files. A build without a manifest only offers the default theme.
func (st *static) loadThemes() error {
	a, ok := st.files[themesFile]
	if !ok {
		return nil
	}
	delete(st.files, themesFile)
	var m map[string]string
	if err := json.Unmarshal(a.plain.data, &m); err != nil {
		return fmt.Errorf("%s: %w", themesFile, err)
	}
	for name, url := range m {
		if url != "" && !st.has(strings.TrimPrefix(url, "/")) {
			return fmt.Errorf("%s: theme %q points to the missing %s", themesFile, name, url)
		}
		st.themes[name] = url
	}
	return nil
}

// styleLinks selects the theme stylesheet, adds the colour and operator stylesheets as hashed
// assets, in this order (the later one wins), and returns the <link> tags to insert after the
// main stylesheet with the theme-color of the pages.
func (st *static) styleLinks(cfg *config.Config) (links, themeColor string, err error) {
	url, ok := st.themes[cfg.Theme]
	if !ok {
		return "", "", st.unknownTheme(cfg.Theme)
	}
	var b strings.Builder
	link := func(href string) { b.WriteString(`<link rel="stylesheet" href="` + html.EscapeString(href) + `">`) }
	asset := func(prefix, css string) error {
		sum := sha256.Sum256([]byte(css))
		name := "assets/" + prefix + "-" + hex.EncodeToString(sum[:5]) + ".css"
		a := &asset{ctype: "text/css; charset=utf-8"}
		if err := a.setData([]byte(css)); err != nil {
			return err
		}
		st.files[name] = a
		link("/" + name)
		return nil
	}
	themeColor = defaultThemeColor
	if url != "" {
		link(url)
		if a := st.files[strings.TrimPrefix(url, "/")]; a != nil {
			if m := bandBgVar.FindSubmatch(a.plain.data); m != nil {
				themeColor = strings.ToLower(string(m[1]))
			}
		}
	}
	primary, secondary, err := colors(cfg)
	if err != nil {
		return "", "", err
	}
	if css := palette.Stylesheet(primary, secondary); css != "" {
		if err := asset("colors", css); err != nil {
			return "", "", err
		}
	}
	if primary != nil {
		themeColor = primary.Hex()
	}
	if cfg.CustomCSS != "" {
		if err := asset("custom", cfg.CustomCSS); err != nil {
			return "", "", err
		}
	}
	return b.String(), themeColor, nil
}

// colors parses primary_color and secondary_color (nil when unset).
func colors(cfg *config.Config) (primary, secondary *palette.Color, err error) {
	parse := func(key, v string) (*palette.Color, error) {
		if v == "" {
			return nil, nil
		}
		c, err := palette.Parse(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		return &c, nil
	}
	if primary, err = parse("primary_color", cfg.PrimaryColor); err != nil {
		return nil, nil, err
	}
	if secondary, err = parse("secondary_color", cfg.SecondaryColor); err != nil {
		return nil, nil, err
	}
	return primary, secondary, nil
}

// withBrandingDir replaces the root files of the same name with the files of
// dir (see brandingFiles); other files are ignored with a warning.
func (st *static) withBrandingDir(dir string, log *slog.Logger) error {
	if dir == "" {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("branding_dir: %w", err)
	}
	defer root.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("branding_dir: %w", err)
	}
	for _, e := range entries {
		name := e.Name()
		if !slices.Contains(brandingFiles, name) {
			log.Warn("branding_dir: ignoring a file that is not a branding file", "file", name, "allowed", strings.Join(brandingFiles, ", "))
			continue
		}
		data, err := readBranding(root, name)
		if err != nil {
			return fmt.Errorf("branding_dir: %s: %w", name, err)
		}
		a := st.files[name]
		if a == nil {
			ctype := extraTypes[path.Ext(name)]
			if ctype == "" {
				ctype = mime.TypeByExtension(path.Ext(name))
			}
			a = &asset{ctype: ctype}
			st.files[name] = a
		}
		if err := a.setData(data); err != nil {
			return err
		}
		st.branded[name] = true
		log.Info("branding_dir: file replaced", "file", name, "bytes", len(data))
	}
	return nil
}

func readBranding(root *os.Root, name string) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBrandingFile+1))
	if err != nil {
		return nil, err
	}
	switch {
	case len(data) > maxBrandingFile:
		return nil, fmt.Errorf("larger than %d bytes", maxBrandingFile)
	case len(data) == 0:
		return nil, errors.New("empty file")
	case strings.HasSuffix(name, ".png") && !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return nil, errors.New("not a PNG image")
	case strings.HasSuffix(name, ".svg") && !bytes.Contains(data, []byte("<svg")):
		return nil, errors.New("not an SVG image")
	}
	return data, nil
}

// withLogoFile serves logo_file at /logo.<ext>. It wins over the logo.png or logo.svg of branding_dir
// for the header (see logoSrc).
func (st *static) withLogoFile(logo *config.Logo, log *slog.Logger) error {
	if logo == nil {
		return nil
	}
	name := "logo." + logo.Ext
	a := st.files[name]
	if a == nil {
		a = &asset{}
		st.files[name] = a
	}
	a.ctype = logo.MIME
	if err := a.setData(logo.Data); err != nil {
		return err
	}
	log.Info("logo_file: logo served", "path", "/"+name, "bytes", len(logo.Data))
	return nil
}

// logoSrc is the URL of the header logo.
func (st *static) logoSrc(logo *config.Logo) string {
	switch {
	case logo != nil:
		return "/logo." + logo.Ext
	case st.has("logo.svg"):
		return "/logo.svg"
	default:
		return "/logo.png"
	}
}

// logoIsFavicon reports whether logo_file stands for the favicon: branding_dir did not supply one.
func (st *static) logoIsFavicon(logo *config.Logo) bool {
	return logo != nil && !st.branded["favicon.svg"] && !st.branded["favicon.ico"]
}

// iconLinks returns the favicon and apple-touch-icon tags: the built-in ones, or the logo of logo_file.
func (st *static) iconLinks(logo *config.Logo) string {
	icons := `<link rel="icon" href="/favicon.ico" sizes="48x48">` + "\n" +
		`<link rel="icon" href="/favicon.svg" type="image/svg+xml">`
	if st.logoIsFavicon(logo) {
		icons = `<link rel="icon" href="/logo.` + logo.Ext + `" type="` + logo.MIME + `">`
	}
	apple := "/apple-touch-icon.png"
	if logo != nil && logo.Ext == "png" && !st.branded["apple-touch-icon.png"] {
		apple = "/logo.png"
	}
	return icons + "\n" + `<link rel="apple-touch-icon" href="` + apple + `">`
}

// manifestIcons returns the items of the "icons" array of the web manifest, like iconLinks.
func (st *static) manifestIcons(logo *config.Logo) string {
	item := func(src, sizes, mime string) string {
		return `    { "src": "` + src + `", "sizes": "` + sizes + `", "type": "` + mime + `" }`
	}
	var items []string
	if logo != nil && logo.Ext == "png" && !st.branded["icon-192.png"] && !st.branded["icon-512.png"] {
		sizes := "any"
		if logo.Width > 0 && logo.Height > 0 {
			sizes = fmt.Sprintf("%dx%d", logo.Width, logo.Height)
		}
		items = append(items, item("/logo.png", sizes, "image/png"))
	} else {
		items = append(items, item("/icon-192.png", "192x192", "image/png"), item("/icon-512.png", "512x512", "image/png"))
		if !st.logoIsFavicon(logo) {
			items = append(items, item("/favicon.svg", "any", "image/svg+xml"))
		}
	}
	if st.logoIsFavicon(logo) && logo.Ext == "svg" {
		items = append(items, item("/logo.svg", "any", "image/svg+xml"))
	}
	return strings.Join(items, ",\n")
}

// withBranding applies the branding options to the root pages and the web
// manifest: the <!--ui:...--> regions of ui_hide are removed or unwrapped, then the
// placeholders are replaced in a single pass. Pages and files hidden by ui_hide
// are not served.
func (st *static) withBranding(cfg *config.Config, themeLinks, themeColor string) error {
	brand := defaultBrand
	if cfg.SiteName != config.DefaultSiteName {
		brand = html.EscapeString(cfg.SiteName)
	}
	logo := st.logoSrc(cfg.Logo)
	link := ""
	if cfg.FooterLinkText != "" && cfg.FooterLinkURL != "" {
		link = ` <a href="` + html.EscapeString(cfg.FooterLinkURL) + `" target="_blank" rel="noopener">` + html.EscapeString(cfg.FooterLinkText) + `</a>`
	}
	nameJSON, err := json.Marshal(cfg.SiteName)
	if err != nil {
		return err
	}
	hidden := func(feature string) bool {
		return cfg.Hides(feature) || (feature == "language_picker" && len(st.langs) < 2)
	}
	icons, manifestIcons := st.iconLinks(cfg.Logo), st.manifestIcons(cfg.Logo)
	// One replacer per language: only the footer text and nothing else depends on it.
	repls := make(map[string]*strings.Replacer, len(st.langs))
	for _, lang := range st.langs {
		footer := cfg.FooterText
		if footer == config.DefaultFooterText {
			footer = st.locales[lang].FooterText
		}
		repls[lang] = strings.NewReplacer(
			siteNamePlaceholder, html.EscapeString(cfg.SiteName),
			siteNameJSONPlaceholder, string(nameJSON[1:len(nameJSON)-1]), // only the wrapping quotes
			siteBrandPlaceholder, brand,
			logoSrcPlaceholder, logo,
			footerTextPlaceholder, html.EscapeString(footer),
			footerLinkPlaceholder, link,
			colorSchemePlaceholder, cfg.ColorScheme,
			uiHidePlaceholder, strings.Join(cfg.UIHide, ","),
			themeLinksPlaceholder, themeLinks,
			themeColorPlaceholder, themeColor,
			iconLinksPlaceholder, icons,
			manifestIconsPlaceholder, manifestIcons,
			langOptionsPlaceholder, st.languageOptions(),
		)
	}
	for _, page := range []string{"about", "docs"} {
		if cfg.Hides(page) {
			delete(st.files, page+".html")
			for _, lang := range st.langs {
				delete(st.files, localizedName(lang, page+".html"))
			}
		}
	}
	for name, a := range st.files {
		if strings.HasPrefix(name, "assets/") {
			continue
		}
		isHTML := strings.HasPrefix(a.ctype, "text/html")
		if !isHTML && name != "sitemap.xml" && name != "site.webmanifest" {
			continue
		}
		data := a.plain.data
		if isHTML || name == "sitemap.xml" {
			data = applyUI(data, hidden)
		}
		if isHTML {
			data = applyLanguages(data, st.langs)
		}
		repl := repls[fileLanguage(name)]
		if repl == nil {
			repl = repls[st.defLang] // root files of the source language when it is disabled
		}
		data = []byte(repl.Replace(string(data)))
		if bytes.Equal(data, a.plain.data) {
			continue
		}
		if err := a.setData(data); err != nil {
			return err
		}
	}
	return nil
}

// applyUI removes the regions of the hidden UI elements, and the regions meant for
// when an element is shown (<!--ui:!name-->) otherwise, then drops the remaining markers.
func applyUI(data []byte, hidden uiHidden) []byte {
	if !bytes.Contains(data, []byte("<!--")) {
		return data
	}
	for _, f := range config.UIFeatures {
		drop := f
		if !hidden(f) {
			drop = "!" + f
		}
		data = uiBlocks[drop].ReplaceAll(data, nil)
	}
	return uiMarker.ReplaceAll(data, nil)
}

// applyLanguages drops the language regions (hreflang alternates) of the disabled languages and
// the markers of the others.
func applyLanguages(data []byte, enabled []string) []byte {
	if !bytes.Contains(data, []byte("<!--lang:")) {
		return data
	}
	data = langBlock.ReplaceAllFunc(data, func(m []byte) []byte {
		name := string(langBlock.FindSubmatch(m)[1])
		if !slices.Contains(enabled, name) {
			return nil
		}
		return m
	})
	return langMarker.ReplaceAll(data, nil)
}

// withOrigin replaces the origin placeholder in the root text files (pages,
// sitemap.xml, robots.txt...); see setData for their compressed variants.
//
// Without an origin, absolute URLs become root-relative, the sitemap is not
// served (it requires absolute URLs) and robots.txt loses its Sitemap line.
func (st *static) withOrigin(origin string) error {
	placeholder := []byte(originPlaceholder)
	for name, a := range st.files {
		if strings.HasPrefix(name, "assets/") || !bytes.Contains(a.plain.data, placeholder) {
			continue
		}
		if origin == "" && name == "sitemap.xml" {
			delete(st.files, name)
			continue
		}
		data := a.plain.data
		if origin == "" && name == "robots.txt" {
			data = dropLines(data, placeholder)
		}
		if err := a.setData(bytes.ReplaceAll(data, placeholder, []byte(origin))); err != nil {
			return err
		}
	}
	return nil
}

// withVersion replaces the version placeholder in root HTML pages with the
// display form of version: "v1.2.3" for a release, as is otherwise ("dev").
func (st *static) withVersion(version string) error {
	placeholder := []byte(versionPlaceholder)
	display := []byte(html.EscapeString(displayVersion(version)))
	for name, a := range st.files {
		if strings.HasPrefix(name, "assets/") || !strings.HasPrefix(a.ctype, "text/html") ||
			!bytes.Contains(a.plain.data, placeholder) {
			continue
		}
		if err := a.setData(bytes.ReplaceAll(a.plain.data, placeholder, display)); err != nil {
			return err
		}
	}
	return nil
}

// displayVersion prefixes release versions with "v".
func displayVersion(version string) string {
	switch {
	case version == "":
		return "dev"
	case version[0] >= '0' && version[0] <= '9':
		return "v" + version
	default:
		return version
	}
}

// withHead inserts head before the first </head> of every root HTML page.
func (st *static) withHead(head string) error {
	if head == "" {
		return nil
	}
	end := []byte("</head>")
	for name, a := range st.files {
		if strings.HasPrefix(name, "assets/") || !strings.HasPrefix(a.ctype, "text/html") {
			continue
		}
		i := bytes.Index(a.plain.data, end)
		if i < 0 {
			continue
		}
		data := make([]byte, 0, len(a.plain.data)+len(head))
		data = append(append(append(data, a.plain.data[:i]...), head...), a.plain.data[i:]...)
		if err := a.setData(data); err != nil {
			return err
		}
	}
	return nil
}

// setData replaces the content of a file rewritten at startup. Its build-time
// compressed variants no longer match, so a gzip variant is rebuilt once here
// (fast enough for a few small files, keeps the ETag tied to the served bytes)
// and brotli is dropped.
func (a *asset) setData(data []byte) error {
	a.plain = newVariant(data, "")
	a.br = nil
	a.gz = nil
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := zw.Write(data); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if buf.Len() < len(data) {
		v := newVariant(buf.Bytes(), "-gz")
		a.gz = &v
	}
	return nil
}

// dropLines removes the lines of data that contain sub.
func dropLines(data, sub []byte) []byte {
	var out []byte
	for line := range bytes.Lines(data) {
		if !bytes.Contains(line, sub) {
			out = append(out, line...)
		}
	}
	return out
}

func (st *static) has(name string) bool { _, ok := st.files[name]; return ok }

// acceptsEncoding reports whether the Accept-Encoding header allows enc.
func acceptsEncoding(header, enc string) bool {
	for part := range strings.SplitSeq(header, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), enc) {
			continue
		}
		params = strings.ReplaceAll(params, " ", "")
		return params != "q=0" && params != "q=0.0" && params != "q=0.00" && params != "q=0.000"
	}
	return false
}

// serve writes a static asset with status, negotiating precompressed variants.
func (st *static) serve(w http.ResponseWriter, r *http.Request, a *asset, status int, cacheControl string) {
	v := &a.plain
	h := w.Header()
	if a.br != nil || a.gz != nil {
		addVary(h, "Accept-Encoding")
		ae := r.Header.Get("Accept-Encoding")
		switch {
		case a.br != nil && acceptsEncoding(ae, "br"):
			v = a.br
			h.Set("Content-Encoding", "br")
		case a.gz != nil && acceptsEncoding(ae, "gzip"):
			v = a.gz
			h.Set("Content-Encoding", "gzip")
		}
	}
	h.Set("Content-Type", a.ctype)
	h.Set("Cache-Control", cacheControl)
	if status != http.StatusOK {
		writeBody(w, r, status, v.data)
		return
	}
	h.Set("ETag", v.etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(v.data))
}

func writeBody(w http.ResponseWriter, r *http.Request, status int, data []byte) {
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// servePage serves an HTML page in the negotiated language (see static.negotiate), or the
// fallback page if the frontend is missing.
func (s *Server) servePage(w http.ResponseWriter, r *http.Request, name string, status int) {
	s.originTrial(w.Header())
	lang := s.static.negotiate(r)
	if a, ok := s.static.page(lang, name); ok {
		h := w.Header()
		h.Set("Content-Language", lang)
		if len(s.static.langs) > 1 {
			addVary(h, "Accept-Language", "Cookie")
		}
		s.static.serve(w, r, a, status, cachePage)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", cachePage)
	writeBody(w, r, status, fallbackPage(s.cfg))
}

// originTrial adds the configured Origin Trial tokens (WebMCP) to an HTML response.
func (s *Server) originTrial(h http.Header) {
	for _, t := range s.cfg.WebMCPOriginTrial {
		h.Add("Origin-Trial", t)
	}
}

func (s *Server) page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { s.servePage(w, r, name, http.StatusOK) }
}

func (s *Server) notFoundPage(w http.ResponseWriter, r *http.Request) {
	if s.static.has("404.html") {
		s.servePage(w, r, "404.html", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writeBody(w, r, http.StatusNotFound, []byte("404 page not found\n"))
}

func (s *Server) handlePastePage(w http.ResponseWriter, r *http.Request) {
	// Paste links must never show up in search results. The header works even when a
	// crawler only follows a shared link, which is why robots.txt does not block /p/.
	w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	if !store.ValidID(r.PathValue("id")) {
		s.notFoundPage(w, r)
		return
	}
	// The page is static: whether the paste exists is checked by the frontend
	// through the API, so a burn-after-reading paste is not consumed here.
	s.servePage(w, r, "paste.html", http.StatusOK)
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if a, ok := s.static.files[name]; ok && strings.HasPrefix(name, "assets/") {
		s.static.serve(w, r, a, http.StatusOK, cacheImmutable)
		return
	}
	s.notFoundPage(w, r)
}

// handleRootFile serves other files of the build (favicon.svg, robots.txt...)
// and the 404 page for anything else.
func (s *Server) handleRootFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	// The pages of the other languages are only served through language negotiation.
	if a, ok := s.static.files[name]; ok && !strings.HasPrefix(name, localesDir) {
		if strings.HasPrefix(a.ctype, "text/html") {
			s.servePage(w, r, name, http.StatusOK)
			return
		}
		s.static.serve(w, r, a, http.StatusOK, cacheRootFile)
		return
	}
	s.notFoundPage(w, r)
}
