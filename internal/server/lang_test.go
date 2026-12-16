package server

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/retyc/retyc-paste/internal/config"
	"github.com/retyc/retyc-paste/web"
)

func TestParseAcceptLanguage(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"fr", []string{"fr"}},
		{"fr-CA,fr;q=0.9,en;q=0.8", []string{"fr", "fr", "en"}},
		{"en;q=0.5, fr;q=0.9", []string{"fr", "en"}},
		{"en;q=0.8, fr;q=0.8, de", []string{"de", "en", "fr"}},
		{"fr;q=0, en", []string{"en"}},
		{"fr;q=0.000, en;q=0", nil},
		{"*", nil},
		{"en-US , FR ; Q=0.7", []string{"en", "fr"}},
		{"fr;q=abc, en;q=2, de;q=-1, zh-Hant;q=0.1", []string{"zh"}},
		{"x_y, 12, fr", []string{"fr"}},
	} {
		if got := parseAcceptLanguage(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("parseAcceptLanguage(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestMatchLanguage(t *testing.T) {
	enabled := []string{"en", "fr"}
	for in, want := range map[string]string{
		"fr-CA": "fr", "de, fr;q=0.5": "fr", "de": "", "en-GB,fr;q=0.9": "en", "fr;q=0, de": "", "*": "",
	} {
		if got := matchLanguage(in, enabled); got != want {
			t.Errorf("matchLanguage(%q) = %q, want %q", in, got, want)
		}
	}
	if got := matchLanguage("fr", []string{"en"}); got != "" {
		t.Errorf("disabled language matched: %q", got)
	}
}

// langFS has a source, a French and a German page, with the markers the build writes.
func langFS() fstest.MapFS {
	page := func(lang, word string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(`<html lang="` + lang + `"><head>` +
			`<!--lang:en--><link rel="alternate" hreflang="en" href="%%ORIGIN%%/?lang=en"><!--/lang:en-->` +
			`<!--lang:fr--><link rel="alternate" hreflang="fr" href="%%ORIGIN%%/?lang=fr"><!--/lang:fr-->` +
			`<!--lang:de--><link rel="alternate" hreflang="de" href="%%ORIGIN%%/?lang=de"><!--/lang:de-->` +
			`</head><body>` + word + `<footer>%%FOOTER_TEXT%%</footer>` +
			`<!--ui:language_picker--><select>%%LANG_OPTIONS%%</select><!--/ui:language_picker--></body></html>`)}
	}
	return fstest.MapFS{
		"index.html":         page("en", "home"),
		"404.html":           page("en", "missing"),
		"paste.html":         page("en", "paste"),
		"about.html":         page("en", "about"),
		"i18n/fr/index.html": page("fr", "accueil"),
		"i18n/fr/404.html":   page("fr", "introuvable"),
		"i18n/fr/paste.html": page("fr", "collage"),
		"i18n/fr/about.html": page("fr", "apropos"),
		"i18n/de/index.html": page("de", "startseite"),
		"robots.txt":         {Data: []byte("User-agent: *")},
		"locales.json": {Data: []byte(`{"en":{"name":"English","og_locale":"en_US","footer_text":"by"},` +
			`"fr":{"name":"Français","og_locale":"fr_FR","footer_text":"par"},"de":{"name":"Deutsch","og_locale":"de_DE","footer_text":"von"}}`)},
		"assets/app-1.js": {Data: []byte("x")},
	}
}

func langEnv(t *testing.T, mutate func(*config.Config)) *env {
	t.Helper()
	return newEnv(t, func(c *config.Config) {
		c.Languages = []string{"en", "fr"}
		if mutate != nil {
			mutate(c)
		}
	}, langFS())
}

func TestLanguageNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*config.Config)
		path   string
		hdr    map[string]string
		want   string // language of the page
	}{
		{"default", nil, "/", nil, "en"},
		{"configured default", func(c *config.Config) { c.DefaultLanguage = "fr" }, "/", nil, "fr"},
		{"accept-language", nil, "/", map[string]string{"Accept-Language": "fr-CA,fr;q=0.9,en;q=0.8"}, "fr"},
		{"quality order", nil, "/", map[string]string{"Accept-Language": "fr;q=0.4,en;q=0.8"}, "en"},
		{"unsupported falls back to the default", func(c *config.Config) { c.DefaultLanguage = "fr" }, "/", map[string]string{"Accept-Language": "es"}, "fr"},
		{"disabled language is ignored", nil, "/", map[string]string{"Accept-Language": "de,fr;q=0.5"}, "fr"},
		{"q=0 is ignored", nil, "/", map[string]string{"Accept-Language": "fr;q=0"}, "en"},
		{"cookie beats header", nil, "/", map[string]string{"Cookie": "lang=fr", "Accept-Language": "en"}, "fr"},
		{"query beats cookie", nil, "/?lang=en", map[string]string{"Cookie": "lang=fr"}, "en"},
		{"query beats header", nil, "/?lang=fr", map[string]string{"Accept-Language": "en"}, "fr"},
		{"disabled query is ignored", nil, "/?lang=de", map[string]string{"Cookie": "lang=fr"}, "fr"},
		{"unknown cookie is ignored", nil, "/", map[string]string{"Cookie": "lang=xx", "Accept-Language": "fr"}, "fr"},
		{"404 page", nil, "/nope", map[string]string{"Accept-Language": "fr"}, "fr"},
		{"paste page", nil, "/p/AbC123xYz789", map[string]string{"Accept-Language": "fr"}, "fr"},
		{"html root file", nil, "/index.html", map[string]string{"Accept-Language": "fr"}, "fr"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := langEnv(t, tc.mutate).do(t, "GET", tc.path, nil, tc.hdr)
			if !strings.Contains(w.Body.String(), `<html lang="`+tc.want+`">`) {
				t.Fatalf("want a %s page, got %d %s", tc.want, w.Code, w.Body)
			}
			if got := w.Header().Get("Content-Language"); got != tc.want {
				t.Errorf("Content-Language = %q", got)
			}
			vary := strings.Join(w.Header().Values("Vary"), ", ")
			for _, v := range []string{"Accept-Language", "Cookie"} {
				if !strings.Contains(vary, v) {
					t.Errorf("Vary = %q lacks %s", vary, v)
				}
			}
			if len(w.Header().Values("Vary")) != 1 {
				t.Errorf("Vary must be a single header: %q", w.Header().Values("Vary"))
			}
		})
	}
}

func TestLanguageCacheHeaders(t *testing.T) {
	e := langEnv(t, nil)
	w := e.do(t, "GET", "/", nil, map[string]string{"Accept-Language": "fr"})
	if got := w.Header().Get("Cache-Control"); got != cachePage {
		t.Errorf("cache-control = %q", got)
	}
	// Each language has its own validator.
	en := e.do(t, "GET", "/", nil, nil).Header().Get("ETag")
	if fr := w.Header().Get("ETag"); fr == "" || fr == en {
		t.Errorf("etags: fr %q en %q", fr, en)
	}
}

func TestLanguagePagesAreNotRootFiles(t *testing.T) {
	e := langEnv(t, nil)
	for _, p := range []string{"/i18n/fr/index.html", "/i18n/fr/", "/i18n/de/index.html", "/locales.json"} {
		if w := e.do(t, "GET", p, nil, map[string]string{"Accept-Language": "fr"}); w.Code != 404 {
			t.Errorf("%s: status %d", p, w.Code)
		}
	}
}

func TestLanguageRewrites(t *testing.T) {
	e := langEnv(t, func(c *config.Config) { publicURL(c); c.SiteName = "Acme" })
	fr := e.do(t, "GET", "/", nil, map[string]string{"Accept-Language": "fr"}).Body.String()
	en := e.do(t, "GET", "/", nil, nil).Body.String()
	// Default footer text: translated. hreflang of the disabled language: dropped.
	if !strings.Contains(fr, "<footer>par</footer>") || !strings.Contains(en, "<footer>by</footer>") {
		t.Errorf("footer:\n%s\n%s", fr, en)
	}
	for _, body := range []string{fr, en} {
		if strings.Contains(body, `hreflang="de"`) || !strings.Contains(body, `hreflang="fr" href="https://paste.example.com/?lang=fr"`) ||
			!strings.Contains(body, `hreflang="en"`) {
			t.Errorf("alternates:\n%s", body)
		}
		if strings.Contains(body, "<!--") || strings.Contains(body, "%%") {
			t.Errorf("leftover:\n%s", body)
		}
		if !strings.Contains(body, `<select><option value="en" lang="en">English</option><option value="fr" lang="fr">Français</option></select>`) {
			t.Errorf("picker:\n%s", body)
		}
	}
	// An operator footer is used as is in every language.
	e = langEnv(t, func(c *config.Config) { c.FooterText = "Run by <Acme>" })
	for _, hdr := range []map[string]string{nil, {"Accept-Language": "fr"}} {
		if body := e.do(t, "GET", "/", nil, hdr).Body.String(); !strings.Contains(body, "<footer>Run by &lt;Acme&gt;</footer>") {
			t.Errorf("footer:\n%s", body)
		}
	}
}

func TestLanguagePickerHidden(t *testing.T) {
	// ui_hide.
	e := langEnv(t, func(c *config.Config) { c.UIHide = []string{"language_picker"} })
	if body := e.do(t, "GET", "/", nil, nil).Body.String(); strings.Contains(body, "<select") || strings.Contains(body, "%%") {
		t.Errorf("picker shown:\n%s", body)
	}
	// A single enabled language needs no picker, no negotiation and no Vary.
	e = newEnv(t, func(c *config.Config) { c.Languages = []string{"en"} }, langFS())
	w := e.do(t, "GET", "/", nil, map[string]string{"Accept-Language": "fr", "Cookie": "lang=fr"})
	if body := w.Body.String(); strings.Contains(body, "<select") || !strings.Contains(body, `<html lang="en">`) || strings.Contains(body, `hreflang="fr"`) {
		t.Errorf("single language:\n%s", body)
	}
	if strings.Contains(w.Header().Get("Vary"), "Accept-Language") || w.Header().Get("Content-Language") != "en" {
		t.Errorf("headers: %v", w.Header())
	}
	if w := e.do(t, "GET", "/i18n/fr/index.html", nil, nil); w.Code != 404 {
		t.Errorf("disabled language page: status %d", w.Code)
	}
}

func TestLanguageOnlyNonSource(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.DefaultLanguage = "fr"; c.Languages = []string{"fr"} }, langFS())
	w := e.do(t, "GET", "/", nil, map[string]string{"Accept-Language": "en"})
	if !strings.Contains(w.Body.String(), `<html lang="fr">`) || strings.Contains(w.Body.String(), "%%") {
		t.Errorf("body:\n%s", w.Body)
	}
	if w := e.do(t, "GET", "/robots.txt", nil, nil); w.Code != 200 {
		t.Errorf("robots: %d", w.Code)
	}
}

func TestLanguageHidesLocalizedPages(t *testing.T) {
	e := langEnv(t, func(c *config.Config) { c.UIHide = []string{"about"} })
	for _, hdr := range []map[string]string{nil, {"Accept-Language": "fr"}} {
		if w := e.do(t, "GET", "/about", nil, hdr); w.Code != 404 {
			t.Errorf("/about: status %d", w.Code)
		}
	}
}

func TestLanguageStartupErrors(t *testing.T) {
	for name, mutate := range map[string]func(*config.Config){
		"unknown default":  func(c *config.Config) { c.DefaultLanguage = "xx" },
		"unknown language": func(c *config.Config) { c.Languages = []string{"en", "xx"} },
		"default disabled": func(c *config.Config) { c.DefaultLanguage = "de" },
	} {
		c := config.Default()
		c.Languages = []string{"en", "fr"}
		mutate(c)
		if _, err := loadStatic(langFS(), staticOptions{Config: c}); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	c := config.Default()
	c.DefaultLanguage = "fr"
	if _, err := loadStatic(nil, staticOptions{Config: c}); err == nil || !strings.Contains(err.Error(), "default_language") {
		t.Errorf("no frontend: err = %v", err)
	}
	if _, err := loadStatic(fstest.MapFS{"locales.json": {Data: []byte("{")}}, staticOptions{}); err == nil {
		t.Error("bad manifest: want an error")
	}
}

// The built frontend, in every language and with UI elements hidden or not.
func TestBuiltFrontendLanguages(t *testing.T) {
	if dist, err := web.Dist.ReadFile("dist/locales.json"); err != nil || len(dist) == 0 {
		t.Skip("frontend not built")
	}
	sub, err := fsSub()
	if err != nil {
		t.Fatal(err)
	}
	langs := newBuiltEnv(t, sub, publicURL).srv.static.langs
	if len(langs) < 2 {
		t.Skip("single-language build")
	}
	if langs[0] != "en" {
		t.Fatalf("languages = %v", langs)
	}
	for _, hide := range [][]string{nil, {"ai", "about", "docs", "github", "version", "language_picker"}, config.UIFeatures} {
		for _, lang := range langs {
			e := newBuiltEnv(t, sub, func(c *config.Config) {
				publicURL(c)
				c.UIHide = hide
				c.DefaultLanguage = lang
				c.SiteName = "Acme Secret"
			})
			for _, p := range []string{"/", "/about", "/docs", "/p/" + strings.Repeat("a", 12), "/nope"} {
				w := e.do(t, "GET", p, nil, map[string]string{"Accept-Language": "de"})
				body := w.Body.String()
				if strings.Contains(body, "%%") || strings.Contains(body, "<!--ui:") || strings.Contains(body, "<!--/ui:") ||
					strings.Contains(body, "<!--lang:") || strings.Contains(body, "{{") {
					t.Errorf("lang=%s hide=%v %s: marker or placeholder left", lang, hide, p)
				}
				if (w.Code == 200 || w.Code == 404) && !strings.Contains(body, `<html lang="`+lang+`"`) {
					t.Errorf("lang=%s hide=%v %s: wrong page language", lang, hide, p)
				}
			}
		}
	}
}
