package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/retyc/retyc-paste/internal/config"
	"github.com/retyc/retyc-paste/web"
)

// brandingFS mimics the markup the frontend build produces for the branding options.
func brandingFS() fstest.MapFS {
	const page = `<!doctype html><html lang="en" class="dark" data-color-scheme-default="%%COLOR_SCHEME%%" data-ui-hide="%%UI_HIDE%%">` +
		`<head><title>Home — %%SITE_NAME%%</title><meta name="theme-color" content="%%THEME_COLOR%%">%%ICON_LINKS%%<meta name="application-name" content="%%SITE_NAME%%">` +
		`<link rel="stylesheet" href="/assets/app-1.css">` + "\n%%THEME_LINKS%%\n" +
		`<script type="application/ld+json">{"name":"%%SITE_NAME_JSON%%"}</script></head><body>` +
		`<a class="brand" aria-label="%%SITE_NAME%%"><img src="%%LOGO_SRC%%"><span>%%SITE_BRAND%%</span></a>` +
		`<!--ui:ai--><button data-open-ai>Use with AI</button><!--/ui:ai-->` +
		`<!--ui:about--><a href="/about">About</a><!--/ui:about--><!--ui:docs--><a href="/docs">Docs</a><!--/ui:docs-->` +
		`<!--ui:github--><a href="https://github.com/retyc/retyc-paste">GitHub</a><!--/ui:github-->` +
		`<!--ui:theme_toggle--><button>theme</button><!--/ui:theme_toggle-->` +
		`<!--ui:docs-->LINKTEXT<!--/ui:docs--><!--ui:!docs-->plain<!--/ui:!docs-->` +
		`<!--ui:footer--><footer><span>%%FOOTER_TEXT%%</span>%%FOOTER_LINK%%<!--ui:version--><i>%%VERSION%%</i><!--/ui:version--></footer><!--/ui:footer-->` +
		`</body></html>`
	return fstest.MapFS{
		"index.html":                 {Data: []byte(page)},
		"about.html":                 {Data: []byte(page)},
		"docs.html":                  {Data: []byte(page)},
		"404.html":                   {Data: []byte(page)},
		"paste.html":                 {Data: []byte(page)},
		"index.html.br":              {Data: []byte("stale br")},
		"index.html.gz":              {Data: []byte("stale gz")},
		"logo.png":                   {Data: []byte("\x89PNG\r\n\x1a\nold")},
		"logo.png.br":                {Data: []byte("stale br")},
		"favicon.svg":                {Data: []byte("<svg>old</svg>")},
		"favicon.svg.br":             {Data: []byte("stale br")},
		"favicon.svg.gz":             {Data: []byte("stale gz")},
		"sitemap.xml":                {Data: []byte("<urlset><url><loc>%%ORIGIN%%/</loc></url><!--ui:about--><url><loc>%%ORIGIN%%/about</loc></url><!--/ui:about--><!--ui:docs--><url><loc>%%ORIGIN%%/docs</loc></url><!--/ui:docs--></urlset>")},
		"site.webmanifest":           {Data: []byte(`{"name":"%%SITE_NAME_JSON%%","short_name":"%%SITE_NAME_JSON%%","icons":[` + "\n%%MANIFEST_ICONS%%\n" + `]}`)},
		"themes.json":                {Data: []byte(`{"retyc":"","emerald":"/assets/theme-emerald-1.css"}`)},
		"assets/theme-emerald-1.css": {Data: []byte(":root{--color-cornflower-blue-600:#047857;--band-bg: #0F2A24}")},
		"assets/app-1.css":           {Data: []byte("body{}")},
	}
}

// The icon markup of the stock look, which an unset logo_file must leave unchanged.
const defaultIconLinks = `<link rel="icon" href="/favicon.ico" sizes="48x48">` + "\n" +
	`<link rel="icon" href="/favicon.svg" type="image/svg+xml">` + "\n" +
	`<link rel="apple-touch-icon" href="/apple-touch-icon.png">`

const defaultManifestIcons = `    { "src": "/icon-192.png", "sizes": "192x192", "type": "image/png" },
    { "src": "/icon-512.png", "sizes": "512x512", "type": "image/png" },
    { "src": "/favicon.svg", "sizes": "any", "type": "image/svg+xml" }`

func publicURL(c *config.Config) {
	u, _ := config.Parse(map[string]string{"public_url": "https://paste.example.com"})
	c.PublicURL = u.PublicURL
}

func TestBrandingDefaults(t *testing.T) {
	e := newEnv(t, publicURL, brandingFS())
	body := e.do(t, "GET", "/", nil, nil).Body.String()
	for _, want := range []string{
		`data-color-scheme-default="dark"`, `data-ui-hide=""`, `<title>Home — retyc-paste</title>`,
		`<span>retyc<span class="text-primary">-paste</span></span>`, `src="/logo.png"`, `data-open-ai`, `href="/about"`,
		`href="/docs"`, `https://github.com/retyc/retyc-paste`, `<button>theme</button>`, `Use with AI`, `>v1.2.3<`,
		`<span>retyc-paste — an open-source project by</span> <a href="https://retyc.com/" target="_blank" rel="noopener">Retyc</a>`,
		`{"name":"retyc-paste"}`, `LINKTEXT`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("default page lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "plain") || strings.Contains(body, "%%") || strings.Contains(body, "<!--ui") {
		t.Errorf("leftover placeholder or marker:\n%s", body)
	}
	if strings.Contains(body, "theme-emerald") {
		t.Errorf("default theme adds a stylesheet:\n%s", body)
	}
	if m := e.do(t, "GET", "/site.webmanifest", nil, nil).Body.String(); m != `{"name":"retyc-paste","short_name":"retyc-paste","icons":[`+"\n"+defaultManifestIcons+"\n"+`]}` {
		t.Errorf("manifest = %s", m)
	}
	for _, want := range []string{`<meta name="theme-color" content="#131a36">`, defaultIconLinks} {
		if !strings.Contains(body, want) {
			t.Errorf("default page lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "colors-") {
		t.Errorf("default look adds a colour stylesheet:\n%s", body)
	}
	if sm := e.do(t, "GET", "/sitemap.xml", nil, nil).Body.String(); !strings.Contains(sm, "/about</loc>") || !strings.Contains(sm, "/docs</loc>") {
		t.Errorf("sitemap = %s", sm)
	}
}

func TestSiteName(t *testing.T) {
	const name = `Test & "Co" <b>%%VERSION%%`
	e := newEnv(t, func(c *config.Config) { c.SiteName = name }, brandingFS())
	body := e.do(t, "GET", "/", nil, nil).Body.String()
	esc := `Test &amp; &#34;Co&#34; &lt;b&gt;%%VERSION%%`
	for _, want := range []string{
		`<title>Home — ` + esc + `</title>`, `content="` + esc + `"`, `aria-label="` + esc + `"`, `<span>` + esc + `</span>`,
		`{"name":"Test \u0026 \"Co\" \u003cb\u003e%%VERSION%%"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `<b>`) || strings.Contains(body, "retyc<span") {
		t.Errorf("unescaped name or default brand:\n%s", body)
	}
	m := e.do(t, "GET", "/site.webmanifest", nil, nil).Body.String()
	if !strings.HasPrefix(m, `{"name":"Test \u0026 \"Co\" \u003cb\u003e%%VERSION%%","short_name":"Test \u0026 \"Co\" \u003cb\u003e%%VERSION%%",`) {
		t.Errorf("manifest = %s", m)
	}
	if w := e.do(t, "GET", "/no-such-page", nil, nil); w.Code != 404 {
		t.Errorf("status %d", w.Code)
	}
}

func TestSiteNameQuotedAtBothEnds(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.SiteName = `"Quoted"` }, brandingFS())
	m := e.do(t, "GET", "/site.webmanifest", nil, nil).Body.String()
	if !strings.HasPrefix(m, `{"name":"\"Quoted\"","short_name":"\"Quoted\"",`) {
		t.Errorf("manifest = %s", m)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(m), &v); err != nil {
		t.Errorf("manifest is not valid JSON: %v\n%s", err, m)
	}
}

func TestFooterOptions(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.FooterText = `Run by <Acme> & co`
		c.FooterLinkText, c.FooterLinkURL = "Acme", `https://acme.example/?a=1&b="2"`
	}, brandingFS())
	body := e.do(t, "GET", "/", nil, nil).Body.String()
	want := `<span>Run by &lt;Acme&gt; &amp; co</span> <a href="https://acme.example/?a=1&amp;b=&#34;2&#34;" target="_blank" rel="noopener">Acme</a>`
	if !strings.Contains(body, want) {
		t.Errorf("footer:\n%s", body)
	}
	e = newEnv(t, func(c *config.Config) { c.FooterLinkURL = "" }, brandingFS())
	if body := e.do(t, "GET", "/", nil, nil).Body.String(); strings.Contains(body, "<a href=\"https://retyc.com") || !strings.Contains(body, "</span><") {
		t.Errorf("link without URL:\n%s", body)
	}
}

func TestUIHide(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		publicURL(c)
		c.UIHide = []string{"about", "ai", "docs", "github", "theme_toggle", "version"}
	}, brandingFS())
	body := e.do(t, "GET", "/", nil, nil).Body.String()
	for _, gone := range []string{"data-open-ai", "Use with AI", "/about", "/docs", "github.com", "<button>theme", "<i>", "LINKTEXT"} {
		if strings.Contains(body, gone) {
			t.Errorf("page still has %q:\n%s", gone, body)
		}
	}
	for _, want := range []string{`data-ui-hide="about,ai,docs,github,theme_toggle,version"`, "plain", "<footer>"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q:\n%s", want, body)
		}
	}
	for _, p := range []string{"/about", "/docs", "/about.html", "/docs.html"} {
		if w := e.do(t, "GET", p, nil, nil); w.Code != 404 {
			t.Errorf("%s: status %d", p, w.Code)
		}
	}
	if sm := e.do(t, "GET", "/sitemap.xml", nil, nil).Body.String(); strings.Contains(sm, "about") || strings.Contains(sm, "docs") || strings.Contains(sm, "<!--") {
		t.Errorf("sitemap = %s", sm)
	}

	e = newEnv(t, func(c *config.Config) { c.UIHide = []string{"footer"} }, brandingFS())
	body = e.do(t, "GET", "/", nil, nil).Body.String()
	if strings.Contains(body, "<footer>") || strings.Contains(body, "%%FOOTER") || !strings.Contains(body, "data-open-ai") {
		t.Errorf("footer hidden:\n%s", body)
	}
	if w := e.do(t, "GET", "/about", nil, nil); w.Code != 200 {
		t.Errorf("/about: status %d", w.Code)
	}
}

func TestThemeAndCustomCSS(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.Theme = "emerald"
		c.CustomCSS = ":root{--band-bg:#000}"
	}, brandingFS())
	body := e.do(t, "GET", "/", nil, nil).Body.String()
	i := strings.Index(body, `href="/assets/app-1.css"`)
	j := strings.Index(body, `<link rel="stylesheet" href="/assets/theme-emerald-1.css">`)
	k := regexp.MustCompile(`<link rel="stylesheet" href="(/assets/custom-[0-9a-f]{10}\.css)">`).FindStringSubmatchIndex(body)
	if i < 0 || j < i || k == nil || k[0] < j {
		t.Fatalf("stylesheet order:\n%s", body)
	}
	href := body[k[2]:k[3]]
	w := e.do(t, "GET", href, nil, nil)
	if w.Code != 200 || w.Body.String() != ":root{--band-bg:#000}" || w.Header().Get("Cache-Control") != cacheImmutable ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
		t.Errorf("custom css: %d %q %v", w.Code, w.Body, w.Header())
	}
	if w := e.do(t, "GET", "/themes.json", nil, nil); w.Code != 404 {
		t.Errorf("themes.json is served: %d", w.Code)
	}

	svc := newEnv(t, nil, nil).svc
	cfg := svc.Config()
	cfg.Theme = "nope"
	_, err := New(svc, Options{Static: brandingFS()})
	if err == nil || !strings.Contains(err.Error(), `unknown theme "nope" (available: emerald, retyc)`) {
		t.Errorf("unknown theme: %v", err)
	}
	if _, err := New(svc, Options{}); err == nil {
		t.Error("unknown theme without frontend accepted")
	}
}

func TestColorSchemeAttribute(t *testing.T) {
	for _, scheme := range []string{"light", "system"} {
		e := newEnv(t, func(c *config.Config) { c.ColorScheme = scheme }, brandingFS())
		if body := e.do(t, "GET", "/", nil, nil).Body.String(); !strings.Contains(body, `data-color-scheme-default="`+scheme+`"`) {
			t.Errorf("%s:\n%s", scheme, body)
		}
	}
}

func TestBrandingDir(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>`
	write("favicon.svg", svg+strings.Repeat(" ", 200))
	write("logo.svg", svg)
	write("secret.txt", "ignored")
	e := newEnv(t, func(c *config.Config) { c.BrandingDir = dir }, brandingFS())

	w := e.do(t, "GET", "/favicon.svg", nil, map[string]string{"Accept-Encoding": "br, gzip"})
	if w.Header().Get("Content-Encoding") == "br" {
		t.Error("stale brotli variant served")
	}
	got := w.Body.Bytes()
	if w.Header().Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(bytes.NewReader(got))
		if err != nil {
			t.Fatal(err)
		}
		if got, err = io.ReadAll(zr); err != nil {
			t.Fatal(err)
		}
	}
	if string(got) != svg+strings.Repeat(" ", 200) {
		t.Errorf("favicon = %q", got)
	}
	if w := e.do(t, "GET", "/logo.svg", nil, nil); w.Code != 200 || w.Body.String() != svg || !strings.HasPrefix(w.Header().Get("Content-Type"), "image/svg+xml") {
		t.Errorf("logo.svg: %d %q %s", w.Code, w.Body, w.Header().Get("Content-Type"))
	}
	if w := e.do(t, "GET", "/logo.png", nil, nil); !strings.HasPrefix(w.Body.String(), "\x89PNG") {
		t.Errorf("logo.png changed: %q", w.Body)
	}
	if w := e.do(t, "GET", "/secret.txt", nil, nil); w.Code != 404 {
		t.Errorf("unknown file served: %d", w.Code)
	}
	if body := e.do(t, "GET", "/", nil, nil).Body.String(); !strings.Contains(body, `src="/logo.svg"`) {
		t.Errorf("header logo:\n%s", body)
	}

	for name, data := range map[string]string{"og.png": "not a png", "logo.svg": "not svg", "favicon.ico": ""} {
		bad := t.TempDir()
		if err := os.WriteFile(filepath.Join(bad, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		svc := newEnv(t, nil, nil).svc
		svc.Config().BrandingDir = bad
		if _, err := New(svc, Options{Static: brandingFS()}); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	big := t.TempDir()
	if err := os.WriteFile(filepath.Join(big, "og.png"), append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, maxBrandingFile)...), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := newEnv(t, nil, nil).svc
	svc.Config().BrandingDir = big
	if _, err := New(svc, Options{Static: brandingFS()}); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("oversized file: %v", err)
	}
}

func TestFallbackPageUsesSiteName(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.SiteName = "A&B" }, nil)
	body := e.do(t, "GET", "/", nil, nil).Body.String()
	if !strings.Contains(body, "<h1>A&amp;B</h1>") || !strings.Contains(body, `<a href="https://retyc.com/">Retyc</a>`) {
		t.Errorf("fallback = %s", body)
	}
}

// TestBuiltFrontend checks the real build (skipped when web/dist is not built): the default
// pages keep every element, and no UI marker or placeholder survives whatever is hidden.
func TestBuiltFrontend(t *testing.T) {
	dist, err := web.Dist.ReadFile("dist/index.html")
	if err != nil || len(dist) == 0 {
		t.Skip("frontend not built")
	}
	sub, err := fsSub()
	if err != nil {
		t.Fatal(err)
	}
	pages := []string{"/", "/about", "/docs", "/p/" + strings.Repeat("a", 12), "/nope", "/site.webmanifest", "/sitemap.xml"}

	def := newBuiltEnv(t, sub, publicURL)
	home := def.do(t, "GET", "/", nil, nil).Body.String()
	for _, want := range []string{
		"https://github.com/retyc/retyc-paste", `data-open-ai`, "Use with AI", `href="/about"`, `href="/docs"`, `id="ai-dialog"`,
		"Toggle dark mode", `class="site-footer"`, `class="site-version"`, ">v1.2.3<", `<span>retyc-paste — an open-source project by</span>`,
		`href="https://retyc.com/"`, `<span>retyc<span class="text-primary">-paste</span></span>`, `src="/logo.png"`,
		`og:site_name" content="retyc-paste"`, "<title>Encrypted text sharing for humans and AI — retyc-paste</title>",
		`data-color-scheme-default="dark"`, "MCP for AI assistants</strong>",
	} {
		if !strings.Contains(home, want) {
			t.Errorf("default home page lacks %q", want)
		}
	}
	if m := def.do(t, "GET", "/site.webmanifest", nil, nil).Body.String(); !strings.Contains(m, `"name": "retyc-paste"`) {
		t.Errorf("manifest = %s", m)
	}

	for _, want := range []string{`<meta name="theme-color" content="#131a36">`, defaultIconLinks} {
		if !strings.Contains(home, want) {
			t.Errorf("default home page lacks %q", want)
		}
	}
	if m := def.do(t, "GET", "/site.webmanifest", nil, nil).Body.String(); !strings.Contains(m, `"icons": [`+"\n"+defaultManifestIcons+"\n  ]") {
		t.Errorf("default manifest icons changed:\n%s", m)
	}

	// Colours and logo on the real pages: nothing left to replace, the logo is the header image and the favicon.
	logo := svgLogo()
	custom := newBuiltEnv(t, sub, func(c *config.Config) { publicURL(c); c.PrimaryColor = "#0f766e"; c.Logo = logo })
	for _, p := range pages {
		body := custom.do(t, "GET", p, nil, nil).Body.String()
		if strings.Contains(body, "%%") {
			t.Errorf("%s: placeholder left", p)
		}
		if p == "/" {
			for _, want := range []string{`<meta name="theme-color" content="#0f766e">`, `src="/logo.svg"`, `<link rel="icon" href="/logo.svg" type="image/svg+xml">`, "/assets/colors-"} {
				if !strings.Contains(body, want) {
					t.Errorf("home page lacks %q", want)
				}
			}
		}
	}
	if m := custom.do(t, "GET", "/site.webmanifest", nil, nil).Body.String(); json.Unmarshal([]byte(m), new(map[string]any)) != nil {
		t.Errorf("manifest is not JSON:\n%s", m)
	}

	hides := [][]string{nil, config.UIFeatures, {"ai"}, {"about"}, {"docs"}, {"footer"}, {"github", "version"}, {"theme_toggle"}}
	for _, hide := range hides {
		e := newBuiltEnv(t, sub, func(c *config.Config) {
			publicURL(c)
			c.UIHide = hide
			c.SiteName = `Acme "Paste" & <Co>`
			c.Theme = "emerald"
			c.ColorScheme = "light"
		})
		for _, p := range pages {
			w := e.do(t, "GET", p, nil, nil)
			body := w.Body.String()
			if strings.Contains(body, "<!--ui:") || strings.Contains(body, "<!--/ui:") || strings.Contains(body, "%%") {
				t.Errorf("hide=%v %s: marker or placeholder left", hide, p)
			}
			if w.Header().Get("Content-Type") != "" && strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") && w.Code == 200 {
				if !strings.Contains(body, `data-color-scheme-default="light"`) || !strings.Contains(body, "/assets/theme-emerald-") {
					t.Errorf("hide=%v %s: scheme or theme missing", hide, p)
				}
			}
		}
		for _, f := range hide {
			switch f {
			case "ai":
				if body := e.do(t, "GET", "/", nil, nil).Body.String(); strings.Contains(body, "data-open-ai") || strings.Contains(body, "ai-dialog") || strings.Contains(body, "MCP for AI assistants</strong>") {
					t.Errorf("ai not hidden")
				}
			case "about", "docs":
				if w := e.do(t, "GET", "/"+f, nil, nil); w.Code != 404 {
					t.Errorf("/%s: %d", f, w.Code)
				}
				for _, p := range []string{"/", "/about", "/docs"} {
					if body := e.do(t, "GET", p, nil, nil).Body.String(); strings.Contains(body, `href="/`+f+`"`) || strings.Contains(body, `href="/`+f+`#`) {
						t.Errorf("hide=%v %s still links /%s", hide, p, f)
					}
				}
			case "footer":
				if strings.Contains(e.do(t, "GET", "/", nil, nil).Body.String(), "site-footer") {
					t.Errorf("footer not hidden")
				}
			case "github":
				if strings.Contains(e.do(t, "GET", "/", nil, nil).Body.String(), `aria-label="GitHub"`) {
					t.Errorf("github link left")
				}
			case "version":
				if strings.Contains(e.do(t, "GET", "/", nil, nil).Body.String(), "site-version") {
					t.Errorf("version left")
				}
			case "theme_toggle":
				if strings.Contains(e.do(t, "GET", "/", nil, nil).Body.String(), "Toggle dark mode") {
					t.Errorf("toggle left")
				}
			}
		}
	}
}

func fsSub() (fs.FS, error) { return fs.Sub(web.Dist, "dist") }

// newBuiltEnv is newEnv over a real frontend build.
func newBuiltEnv(t *testing.T, sub fs.FS, mutate func(*config.Config)) *env {
	t.Helper()
	return newEnvFS(t, mutate, sub)
}
