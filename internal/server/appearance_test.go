package server

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/retyc/retyc-paste/internal/config"
)

var (
	colorsLink = regexp.MustCompile(`<link rel="stylesheet" href="(/assets/colors-[0-9a-f]{10}\.css)">`)
	iconTags   = regexp.MustCompile(`<link rel="(?:icon|apple-touch-icon)"[^>]*>`)
)

// pngLogo is a minimal PNG of the given size (only its signature and IHDR are read).
func pngLogo(w, h uint32) *config.Logo {
	data := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)...)
	l, err := config.SniffLogo(data)
	if err != nil {
		panic(err)
	}
	return l
}

func svgLogo() *config.Logo {
	l, err := config.SniffLogo([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>`))
	if err != nil {
		panic(err)
	}
	return l
}

func TestColorStylesheet(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.Theme = "emerald"
		c.PrimaryColor = "#0f766e"
		c.SecondaryColor = "#c026d3"
		c.CustomCSS = ":root{--band-bg:#000}"
	}, brandingFS())
	body := e.do(t, "GET", "/", nil, nil).Body.String()
	m := colorsLink.FindStringSubmatchIndex(body)
	if m == nil {
		t.Fatalf("no colour stylesheet:\n%s", body)
	}
	app := strings.Index(body, `href="/assets/app-1.css"`)
	theme := strings.Index(body, `href="/assets/theme-emerald-1.css"`)
	custom := strings.Index(body, `href="/assets/custom-`)
	if app < 0 || app >= theme || theme >= m[0] || m[0] >= custom {
		t.Errorf("order must be app, theme, colours, custom CSS (%d %d %d %d):\n%s", app, theme, m[0], custom, body)
	}
	w := e.do(t, "GET", body[m[2]:m[3]], nil, nil)
	css := w.Body.String()
	if w.Code != 200 || w.Header().Get("Cache-Control") != cacheImmutable || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
		t.Errorf("colour css: %d %v", w.Code, w.Header())
	}
	for _, want := range []string{
		":root {", "--color-cornflower-blue-600: #0f766e;", "--color-cornflower-blue-50:", "--color-cornflower-blue-950:",
		"--color-jacaranda-500: #c026d3;", "--band-bg:", "--band-bg-deep:", "--page-light-from:", "--page-light-glow:",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("colour css lacks %q:\n%s", want, css)
		}
	}
	if !strings.Contains(body, `<meta name="theme-color" content="#0f766e">`) {
		t.Errorf("theme-color is not the primary colour:\n%s", body)
	}
}

func TestSecondaryColorOnly(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.SecondaryColor = "#c026d3" }, brandingFS())
	body := e.do(t, "GET", "/", nil, nil).Body.String()
	m := colorsLink.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no colour stylesheet:\n%s", body)
	}
	css := e.do(t, "GET", m[1], nil, nil).Body.String()
	if strings.Contains(css, "cornflower") || !strings.Contains(css, "jacaranda-500") {
		t.Errorf("css:\n%s", css)
	}
	if !strings.Contains(body, `content="#131a36"`) {
		t.Errorf("theme-color changed by the secondary colour:\n%s", body)
	}
}

func TestColorHashFollowsColor(t *testing.T) {
	href := func(color string) string {
		e := newEnv(t, func(c *config.Config) { c.PrimaryColor = color }, brandingFS())
		return colorsLink.FindStringSubmatch(e.do(t, "GET", "/", nil, nil).Body.String())[1]
	}
	if a, b, a2 := href("#0f766e"), href("#be185d"), href("#0f766e"); a == b || a != a2 {
		t.Errorf("content hash: %s %s %s", a, b, a2)
	}
}

func TestThemeColorOfPresets(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Theme = "emerald" }, brandingFS())
	if body := e.do(t, "GET", "/", nil, nil).Body.String(); !strings.Contains(body, `<meta name="theme-color" content="#0f2a24">`) {
		t.Errorf("preset theme-color:\n%s", body)
	}
}

func TestInvalidColorFails(t *testing.T) {
	for _, bad := range []string{"teal", "#12", "0f766e"} {
		svc := newEnv(t, nil, nil).svc
		svc.Config().PrimaryColor = bad
		if _, err := New(svc, Options{Static: brandingFS()}); err == nil || !strings.Contains(err.Error(), "primary_color") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestLogoFile(t *testing.T) {
	logo := svgLogo()
	e := newEnv(t, func(c *config.Config) { c.Logo = logo }, brandingFS())
	w := e.do(t, "GET", "/logo.svg", nil, nil)
	if w.Code != 200 || w.Body.String() != string(logo.Data) || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("logo.svg: %d %q %s", w.Code, w.Body, w.Header().Get("Content-Type"))
	}
	if w := e.do(t, "GET", "/logo.png", nil, nil); !strings.HasPrefix(w.Body.String(), "\x89PNG") {
		t.Errorf("built-in logo.png replaced by an SVG logo: %q", w.Body)
	}
	for _, page := range []string{"/", "/about", "/docs", "/p/aaaaaaaaaaaa", "/nope"} {
		body := e.do(t, "GET", page, nil, nil).Body.String()
		if !strings.Contains(body, `<img src="/logo.svg">`) {
			t.Errorf("%s: header logo:\n%s", page, body)
		}
		// The logo is the favicon too.
		if got := strings.Join(iconTags.FindAllString(body, -1), "\n"); got !=
			`<link rel="icon" href="/logo.svg" type="image/svg+xml">`+"\n"+`<link rel="apple-touch-icon" href="/apple-touch-icon.png">` {
			t.Errorf("%s: icon tags:\n%s", page, got)
		}
	}
	// The manifest keeps the PNG icons and points the SVG one to the logo.
	m := e.do(t, "GET", "/site.webmanifest", nil, nil).Body.String()
	if !strings.Contains(m, `"/icon-192.png"`) || !strings.Contains(m, `{ "src": "/logo.svg", "sizes": "any", "type": "image/svg+xml" }`) || strings.Contains(m, "/favicon.svg") {
		t.Errorf("manifest:\n%s", m)
	}
}

func TestLogoFilePNG(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Logo = pngLogo(512, 256) }, brandingFS())
	w := e.do(t, "GET", "/logo.png", nil, nil)
	if w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte("\x89PNG")) || w.Header().Get("Content-Type") != "image/png" || strings.Contains(w.Body.String(), "old") {
		t.Errorf("logo.png: %d %q", w.Code, w.Header())
	}
	body := e.do(t, "GET", "/", nil, nil).Body.String()
	if got := strings.Join(iconTags.FindAllString(body, -1), "\n"); got !=
		`<link rel="icon" href="/logo.png" type="image/png">`+"\n"+`<link rel="apple-touch-icon" href="/logo.png">` {
		t.Errorf("icon tags:\n%s", got)
	}
	if !strings.Contains(body, `<img src="/logo.png">`) {
		t.Errorf("header logo:\n%s", body)
	}
	m := e.do(t, "GET", "/site.webmanifest", nil, nil).Body.String()
	if want := `"icons":[` + "\n" + `    { "src": "/logo.png", "sizes": "512x256", "type": "image/png" }` + "\n]"; !strings.Contains(m, want) {
		t.Errorf("manifest:\n%s", m)
	}
}

func TestLogoFileOtherFormats(t *testing.T) {
	for _, tc := range []struct{ data, ext, mime string }{
		{"\xff\xd8\xff\xe0\x00\x10JFIF", "jpg", "image/jpeg"},
		{"RIFF\x10\x00\x00\x00WEBPVP8 ", "webp", "image/webp"},
	} {
		logo, err := config.SniffLogo([]byte(tc.data))
		if err != nil {
			t.Fatal(err)
		}
		e := newEnv(t, func(c *config.Config) { c.Logo = logo }, brandingFS())
		if w := e.do(t, "GET", "/logo."+tc.ext, nil, nil); w.Code != 200 || w.Header().Get("Content-Type") != tc.mime {
			t.Errorf("%s: %d %s", tc.ext, w.Code, w.Header().Get("Content-Type"))
		}
		body := e.do(t, "GET", "/", nil, nil).Body.String()
		if !strings.Contains(body, `<img src="/logo.`+tc.ext+`">`) || !strings.Contains(body, `<link rel="icon" href="/logo.`+tc.ext+`" type="`+tc.mime+`">`) ||
			!strings.Contains(body, `href="/apple-touch-icon.png"`) {
			t.Errorf("%s page:\n%s", tc.ext, body)
		}
		m := e.do(t, "GET", "/site.webmanifest", nil, nil).Body.String()
		if !strings.Contains(m, "/icon-512.png") || strings.Contains(m, "/logo.") || strings.Contains(m, "/favicon.svg") {
			t.Errorf("%s manifest:\n%s", tc.ext, m)
		}
	}
}

func TestLogoFilePrecedence(t *testing.T) {
	dir := t.TempDir()
	const brandSVG = `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>`
	for name, data := range map[string]string{"logo.svg": brandSVG, "favicon.svg": brandSVG, "apple-touch-icon.png": "\x89PNG\r\n\x1a\nbrand"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	logo := pngLogo(64, 64)
	e := newEnv(t, func(c *config.Config) { c.BrandingDir = dir; c.Logo = logo }, brandingFS())

	body := e.do(t, "GET", "/", nil, nil).Body.String()
	// logo_file wins over the logo.svg of branding_dir in the header...
	if !strings.Contains(body, `<img src="/logo.png">`) {
		t.Errorf("header logo:\n%s", body)
	}
	// ... but the favicon and apple-touch-icon supplied by branding_dir are kept.
	if got := strings.Join(iconTags.FindAllString(body, -1), "\n"); got != defaultIconLinks {
		t.Errorf("icon tags:\n%s", got)
	}
	if w := e.do(t, "GET", "/logo.svg", nil, nil); w.Body.String() != brandSVG {
		t.Errorf("branding logo.svg changed: %q", w.Body)
	}
	if w := e.do(t, "GET", "/favicon.svg", nil, nil); w.Body.String() != brandSVG {
		t.Errorf("favicon.svg: %q", w.Body)
	}
	// With a favicon.ico only, the logo is not the favicon either.
	if err := os.Remove(filepath.Join(dir, "favicon.svg")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "favicon.ico"), []byte("ico"), 0o600); err != nil {
		t.Fatal(err)
	}
	e = newEnv(t, func(c *config.Config) { c.BrandingDir = dir; c.Logo = logo }, brandingFS())
	if got := strings.Join(iconTags.FindAllString(e.do(t, "GET", "/", nil, nil).Body.String(), -1), "\n"); got != defaultIconLinks {
		t.Errorf("icon tags with favicon.ico:\n%s", got)
	}
	// Without a favicon of branding_dir, only the apple-touch-icon supplied there is kept.
	for _, f := range []string{"favicon.ico"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	e = newEnv(t, func(c *config.Config) { c.BrandingDir = dir; c.Logo = logo }, brandingFS())
	if got := strings.Join(iconTags.FindAllString(e.do(t, "GET", "/", nil, nil).Body.String(), -1), "\n"); got !=
		`<link rel="icon" href="/logo.png" type="image/png">`+"\n"+`<link rel="apple-touch-icon" href="/apple-touch-icon.png">` {
		t.Errorf("icon tags without favicon:\n%s", got)
	}
}
