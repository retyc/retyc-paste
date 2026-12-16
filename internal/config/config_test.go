package config

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefault(t *testing.T) {
	c := Default()
	if c.Listen != ":8080" || c.MetricsListen != "127.0.0.1:9090" || c.Storage != "local" || c.MaxSize != 128<<10 {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if got := strings.Join(c.ExpirationLabels(), ","); got != "5m,1h,1d,1w,1mo" {
		t.Fatalf("expirations = %s", got)
	}
	if d, ok := c.Lookup(""); !ok || d != 24*time.Hour {
		t.Fatalf("default lookup = %v %v", d, ok)
	}
	if _, ok := c.Lookup(Never); ok {
		t.Fatal("never must be disabled by default")
	}
	if c.RateCreate.Events != 2 || c.RateCreate.Every != time.Minute || c.RateCreate.Burst != 2 {
		t.Fatalf("rate create = %+v", c.RateCreate)
	}
	if g := c.RateCreateGlobal; g.Events != 1000 || g.Every != time.Hour || g.Burst != 1000 {
		t.Fatalf("rate create global = %+v", g)
	}
	if c.RateMCP.Events != 10 || c.RateMCP.Every != time.Minute || c.RateMCP.Burst != 5 || c.MCPMaxConcurrent != 4 {
		t.Fatalf("mcp limits = %+v %d", c.RateMCP, c.MCPMaxConcurrent)
	}
	if c.PurgeInterval != 10*time.Minute || !c.MCPEnabled || !c.AllowServerEncryption {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"5m", 5 * time.Minute, true},
		{"1h", time.Hour, true},
		{"1d", 24 * time.Hour, true},
		{"1w", 7 * 24 * time.Hour, true},
		{"1mo", 30 * 24 * time.Hour, true},
		{"1y", 365 * 24 * time.Hour, true},
		{"30s", 30 * time.Second, true},
		{"0m", 0, false},
		{"-1h", 0, false},
		{"+1h", 0, false},
		{"1x", 0, false},
		{"m", 0, false},
		{"10ms", 0, false},
		{"", 0, false},
	}
	for _, tt := range tests {
		got, err := ParseDuration(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v ok=%v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}

func TestParseRate(t *testing.T) {
	tests := []struct {
		in    string
		perS  float64
		ok    bool
		unlim bool
	}{
		{"10/m", 10.0 / 60, true, false},
		{"5/s", 5, true, false},
		{"100/h", 100.0 / 3600, true, false},
		{"0", 0, true, true},
		{"off", 0, true, true},
		{"10", 0, false, false},
		{"10/d", 0, false, false},
		{"x/m", 0, false, false},
		{"-1/m", 0, false, false},
	}
	for _, tt := range tests {
		r, err := ParseRate(tt.in)
		if (err == nil) != tt.ok {
			t.Errorf("ParseRate(%q) err = %v", tt.in, err)
			continue
		}
		if !tt.ok {
			continue
		}
		if r.Unlimited() != tt.unlim || (!tt.unlim && r.PerSecond() != tt.perS) {
			t.Errorf("ParseRate(%q) = %+v", tt.in, r)
		}
	}
}

func TestParseSize(t *testing.T) {
	tests := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"1024", 1024, true},
		{"1MiB", 1 << 20, true},
		{"512KiB", 512 << 10, true},
		{"2m", 2 << 20, true},
		{"10 KB", 10 << 10, true},
		{"abc", 0, false},
		{"-1", 0, false},
	}
	for _, tt := range tests {
		got, err := ParseSize(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("ParseSize(%q) = %d, %v", tt.in, got, err)
		}
	}
}

func TestParsePrefixes(t *testing.T) {
	ps, err := ParsePrefixes("10.0.0.0/8, 192.168.1.1, ::1, fd00::/8")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.0.0.0/8", "192.168.1.1/32", "::1/128", "fd00::/8"}
	for i, p := range ps {
		if p.String() != want[i] {
			t.Errorf("prefix %d = %s, want %s", i, p, want[i])
		}
	}
	if _, err := ParsePrefixes("nope"); err == nil {
		t.Error("expected error")
	}
}

func TestParseValidation(t *testing.T) {
	tests := []struct {
		name string
		raw  map[string]string
		want string // substring of the error, "" for success
	}{
		{"ok", map[string]string{}, ""},
		{"metrics off", map[string]string{"metrics_listen": "off"}, ""},
		{"metrics on listen", map[string]string{"listen": ":8080", "metrics_listen": ":8080"}, "metrics_listen"},
		{"bad storage", map[string]string{"storage": "ftp"}, "storage"},
		{"s3 missing bucket", map[string]string{"storage": "s3", "s3_endpoint": "x"}, "s3_bucket"},
		{"bad default", map[string]string{"default_expiration": "2d"}, "default_expiration"},
		{"never default", map[string]string{"default_expiration": "never", "allow_never": "true"}, ""},
		{"never listed", map[string]string{"expirations": "1h,never"}, "allow_never"},
		{"bad public url", map[string]string{"public_url": "example.com"}, "public_url"},
		{"bad bool", map[string]string{"allow_never": "maybe"}, "allow_never"},
		{"public url path", map[string]string{"public_url": "https://example.com/paste"}, "sub-path"},
		{"public url trailing slash", map[string]string{"public_url": "https://example.com/"}, ""},
		{"bad level", map[string]string{"log_level": "loud"}, "log_level"},
		{"bad burst", map[string]string{"rate_read_burst": "0"}, "rate_read_burst"},
		{"zero purge", map[string]string{"purge_interval": "0"}, ""},
		{"bad purge", map[string]string{"purge_interval": "10"}, "purge_interval"},
		{"dup exp", map[string]string{"expirations": "1h,1h"}, "duplicate"},
		{"origin trial tokens", map[string]string{"webmcp_origin_trial": " QUJD+/=, ,REVG "}, ""},
		{"custom csp", map[string]string{"csp": "default-src 'self'; script-src 'self' https://stats.example.com"}, ""},
		{"blank csp", map[string]string{"csp": "  "}, "csp"},
		{"csp header injection", map[string]string{"csp": "default-src 'self'\r\nX-Evil: 1"}, "csp"},
		{"missing head html file", map[string]string{"head_html_file": "/nonexistent/head.html"}, "head_html_file"},
		{"bad origin trial", map[string]string{"webmcp_origin_trial": "abc\r\nX-Evil: 1"}, "webmcp_origin_trial"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.raw)
			if tt.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestLoaderPrecedence(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "c.yaml")
	yml := "listen: ':1111'\nmax_size: 2048\nexpirations: [1h, 1d]\ndefault_expiration: 1h\ntrusted_proxies:\n  - 10.0.0.0/8\nlog_level: debug\n"
	if err := os.WriteFile(file, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"RETYC_PASTE_LISTEN":   ":2222",
		"RETYC_PASTE_MAX_SIZE": "4096",
	}
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	l := NewLoader(fs)
	if err := fs.Parse([]string{"--config", file, "--listen", ":3333"}); err != nil {
		t.Fatal(err)
	}
	c, err := l.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":3333" {
		t.Errorf("listen = %s (flag should win)", c.Listen)
	}
	if c.MaxSize != 4096 {
		t.Errorf("max_size = %d (env should win over file)", c.MaxSize)
	}
	if got := strings.Join(c.ExpirationLabels(), ","); got != "1h,1d" || c.DefaultExpiration != "1h" {
		t.Errorf("expirations = %s default %s", got, c.DefaultExpiration)
	}
	if len(c.TrustedProxies) != 1 || c.LogLevel.String() != "DEBUG" {
		t.Errorf("file values not applied: %+v", c)
	}
}

func TestSecretHasNoFlag(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	l := NewLoader(fs)
	if fs.Lookup("s3-secret-key") != nil {
		t.Fatal("--s3-secret-key must not exist (visible in ps)")
	}
	if fs.Lookup("s3-access-key") == nil {
		t.Fatal("non-secret keys keep their flag")
	}
	if err := fs.Parse([]string{"--s3-secret-key", "x"}); err == nil {
		t.Fatal("--s3-secret-key accepted")
	}
	c, err := l.Load(func(k string) string {
		if k == "RETYC_PASTE_S3_SECRET_KEY" {
			return "from-env"
		}
		return ""
	})
	if err != nil || c.S3.SecretKey != "from-env" {
		t.Fatalf("secret from env: %v %q", err, c.S3.SecretKey)
	}
}

func TestLoaderUnknownYAMLKey(t *testing.T) {
	file := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(file, []byte("nope: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	l := NewLoader(fs)
	_ = fs.Parse([]string{"--config", file})
	if _, err := l.Load(func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("err = %v", err)
	}
}

func TestHeadHTMLFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const tags = `<script defer src="https://stats.example.com/s.js" data-id="abc"></script>` + "\n" + `<meta name="x" content="y">`
	c, err := Parse(map[string]string{"head_html_file": write("head.html", []byte(tags+"\n"))})
	if err != nil || c.HeadHTML != tags {
		t.Fatalf("head html = %q, %v", c.HeadHTML, err)
	}
	for name, data := range map[string][]byte{
		"binary":    {'<', 0, '>'},
		"not-utf8":  {0xff, 0xfe},
		"too-large": bytes.Repeat([]byte("a"), maxHeadHTML+1),
	} {
		if _, err := Parse(map[string]string{"head_html_file": write(name, data)}); err == nil || !strings.Contains(err.Error(), "head_html_file") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestParseTokens(t *testing.T) {
	got, err := ParseTokens(" QUJD+/=, ,REVG ")
	if err != nil || strings.Join(got, "|") != "QUJD+/=|REVG" {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := ParseTokens(""); err != nil || got != nil {
		t.Fatalf("empty: %q, %v", got, err)
	}
	for _, bad := range []string{"a b", "a\nb", "a;b", strings.Repeat("A", 4097)} {
		if _, err := ParseTokens(bad); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}

func TestCustomisationDefaults(t *testing.T) {
	c := Default()
	if c.SiteName != "retyc-paste" || c.FooterText != "retyc-paste — an open-source project by" ||
		c.FooterLinkText != "Retyc" || c.FooterLinkURL != "https://retyc.com/" || c.Theme != "retyc" ||
		c.ColorScheme != "dark" || c.BrandingDir != "" || c.CustomCSS != "" || len(c.UIHide) != 0 ||
		c.PrimaryColor != "" || c.SecondaryColor != "" || c.Logo != nil {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestCustomisation(t *testing.T) {
	dir := t.TempDir()
	css := filepath.Join(dir, "custom.css")
	if err := os.WriteFile(css, []byte(":root { --band-bg: #000; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Parse(map[string]string{
		"site_name": " Acme & Co ", "footer_text": "Run by Acme", "footer_link_text": "", "footer_link_url": "",
		"branding_dir": dir, "theme": "Emerald", "custom_css_file": css, "default_color_scheme": "SYSTEM",
		"ui_hide": "github, AI,ai,,version",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.SiteName != "Acme & Co" || c.FooterText != "Run by Acme" || c.FooterLinkURL != "" || c.BrandingDir != dir ||
		c.Theme != "emerald" || c.CustomCSS != ":root { --band-bg: #000; }" || c.ColorScheme != "system" ||
		strings.Join(c.UIHide, ",") != "ai,github,version" || !c.Hides("ai") || c.Hides("docs") {
		t.Fatalf("config = %+v", c)
	}
}

func TestLanguages(t *testing.T) {
	if c := Default(); c.DefaultLanguage != "en" || len(c.Languages) != 0 {
		t.Fatalf("defaults: %+v", c)
	}
	c, err := Parse(map[string]string{"default_language": " FR", "languages": "en, FR,,fr", "ui_hide": "language_picker"})
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultLanguage != "fr" || strings.Join(c.Languages, ",") != "en,fr" || !c.Hides("language_picker") {
		t.Fatalf("config = %+v", c)
	}
}

func TestCustomisationErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "big.css")
	if err := os.WriteFile(big, bytes.Repeat([]byte("a"), maxCustomCSS+1), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		raw  map[string]string
		key  string
	}{
		{"empty site name", map[string]string{"site_name": ""}, "site_name"},
		{"long site name", map[string]string{"site_name": strings.Repeat("a", 65)}, "site_name"},
		{"control in site name", map[string]string{"site_name": "a\nb"}, "site_name"},
		{"control in footer text", map[string]string{"footer_text": "a\tb"}, "footer_text"},
		{"javascript link", map[string]string{"footer_link_url": "javascript:alert(1)"}, "footer_link_url"},
		{"relative link", map[string]string{"footer_link_url": "/about"}, "footer_link_url"},
		{"missing branding dir", map[string]string{"branding_dir": filepath.Join(dir, "nope")}, "branding_dir"},
		{"branding dir is a file", map[string]string{"branding_dir": file}, "branding_dir"},
		{"bad theme", map[string]string{"theme": "../x"}, "theme"},
		{"missing css", map[string]string{"custom_css_file": filepath.Join(dir, "nope.css")}, "custom_css_file"},
		{"large css", map[string]string{"custom_css_file": big}, "custom_css_file"},
		{"bad primary", map[string]string{"primary_color": "teal"}, "primary_color"},
		{"short primary", map[string]string{"primary_color": "#12"}, "primary_color"},
		{"bad secondary", map[string]string{"secondary_color": "#12345g"}, "secondary_color"},
		{"missing logo", map[string]string{"logo_file": filepath.Join(dir, "nope.png")}, "logo_file"},
		{"text logo", map[string]string{"logo_file": file}, "logo_file"},
		{"bad scheme", map[string]string{"default_color_scheme": "blue"}, "default_color_scheme"},
		{"unknown ui element", map[string]string{"ui_hide": "ai,nope"}, "ui_hide"},
		{"bad default language", map[string]string{"default_language": "fr_CA"}, "default_language"},
		{"bad language", map[string]string{"languages": "en,../x"}, "languages"},
		{"languages without the default", map[string]string{"default_language": "fr", "languages": "en"}, "languages"},
	} {
		if _, err := Parse(tc.raw); err == nil || !strings.Contains(err.Error(), tc.key) {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
}

func TestColorsAndLogo(t *testing.T) {
	dir := t.TempDir()
	logo := filepath.Join(dir, "brand.bin") // the name does not matter, the content does
	if err := os.WriteFile(logo, []byte("<?xml version=\"1.0\"?>\n<SVG xmlns=\"http://www.w3.org/2000/svg\"/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Parse(map[string]string{"primary_color": " #0F766E ", "secondary_color": "#Abc", "logo_file": logo})
	if err != nil {
		t.Fatal(err)
	}
	if c.PrimaryColor != "#0f766e" || c.SecondaryColor != "#aabbcc" || c.Logo == nil || c.Logo.Ext != "svg" || c.Logo.MIME != "image/svg+xml" {
		t.Fatalf("config = %+v %+v", c, c.Logo)
	}
}

func TestSniffLogo(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), 0, 0, 1, 0, 0, 0, 0, 128)
	for _, tc := range []struct {
		name, ext, mime string
		data            []byte
	}{
		{"png", "png", "image/png", png},
		{"jpeg", "jpg", "image/jpeg", []byte("\xff\xd8\xff\xe0\x00\x10JFIF")},
		{"webp", "webp", "image/webp", []byte("RIFF\x10\x00\x00\x00WEBPVP8 ")},
		{"svg", "svg", "image/svg+xml", []byte("<svg viewBox=\"0 0 1 1\"></svg>")},
	} {
		l, err := SniffLogo(tc.data)
		if err != nil || l.Ext != tc.ext || l.MIME != tc.mime {
			t.Errorf("%s: %+v, %v", tc.name, l, err)
		}
	}
	if l, _ := SniffLogo(png); l.Width != 256 || l.Height != 128 {
		t.Errorf("png size %dx%d", l.Width, l.Height)
	}
	for name, data := range map[string][]byte{
		"empty": nil, "text": []byte("hello"), "gif": []byte("GIF89a....."), "html": []byte("<html><body>hi</body></html>"),
		"binary svg": append([]byte("\xff\xfe<svg"), 0x80), "big": append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, MaxLogoFile)...),
	} {
		if _, err := SniffLogo(data); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
