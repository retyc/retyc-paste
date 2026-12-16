package server

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/retyc/retyc-paste/internal/config"
)

// sourceLanguage is the language of the frontend sources. Its pages are written at the root of
// the build; the pages of the other languages are under localesDir/<lang>/.
const sourceLanguage = "en"

// langCookie names the cookie where the language picker stores the visitor's choice.
const (
	langCookie = "lang"
	langParam  = "lang"
)

// locale describes one language of the frontend build (dist/locales.json).
type locale struct {
	Name       string `json:"name"` // native name, shown in the language picker
	OGLocale   string `json:"og_locale"`
	FooterText string `json:"footer_text"` // translation of the default footer text
}

// localizedName is the file name of a page in a language.
func localizedName(lang, name string) string {
	if lang == sourceLanguage {
		return name
	}
	return localesDir + lang + "/" + name
}

// fileLanguage is the language a file of the build is written in.
func fileLanguage(name string) string {
	if rest, ok := strings.CutPrefix(name, localesDir); ok {
		if lang, _, ok := strings.Cut(rest, "/"); ok {
			return lang
		}
	}
	return sourceLanguage
}

// loadLocales reads the language manifest written by the frontend build and removes it from
// the served files. A build without a manifest only offers the source language.
func (st *static) loadLocales() error {
	st.locales = map[string]locale{sourceLanguage: {Name: "English", OGLocale: "en_US", FooterText: config.DefaultFooterText}}
	a, ok := st.files[localesFile]
	if !ok {
		return nil
	}
	delete(st.files, localesFile)
	var m map[string]locale
	if err := json.Unmarshal(a.plain.data, &m); err != nil {
		return fmt.Errorf("%s: %w", localesFile, err)
	}
	if _, ok := m[sourceLanguage]; !ok {
		return fmt.Errorf("%s: no %s language", localesFile, sourceLanguage)
	}
	st.locales = m
	return nil
}

// availableLanguages lists the languages of the build, the source language first.
func (st *static) availableLanguages() []string {
	langs := make([]string, 0, len(st.locales))
	for l := range st.locales {
		langs = append(langs, l)
	}
	sort.Slice(langs, func(i, j int) bool {
		if (langs[i] == sourceLanguage) != (langs[j] == sourceLanguage) {
			return langs[i] == sourceLanguage
		}
		return langs[i] < langs[j]
	})
	return langs
}

// withLanguages applies default_language and languages: unknown languages are an error, the
// pages of disabled languages are dropped.
func (st *static) withLanguages(cfg *config.Config) error {
	if st.locales == nil {
		st.locales = map[string]locale{sourceLanguage: {Name: "English", OGLocale: "en_US", FooterText: config.DefaultFooterText}}
	}
	available := st.availableLanguages()
	unknown := func(key, lang string) error {
		return fmt.Errorf("%s: unknown language %q (available: %s)", key, lang, strings.Join(available, ", "))
	}
	if _, ok := st.locales[cfg.DefaultLanguage]; !ok {
		return unknown("default_language", cfg.DefaultLanguage)
	}
	st.defLang = cfg.DefaultLanguage
	st.langs = available
	if len(cfg.Languages) > 0 {
		for _, l := range cfg.Languages {
			if _, ok := st.locales[l]; !ok {
				return unknown("languages", l)
			}
		}
		st.langs = slices.DeleteFunc(slices.Clone(available), func(l string) bool { return !slices.Contains(cfg.Languages, l) })
	}
	if !slices.Contains(st.langs, st.defLang) {
		return fmt.Errorf("languages: must include default_language %q", st.defLang)
	}
	for name := range st.files {
		if strings.HasPrefix(name, localesDir) && !slices.Contains(st.langs, fileLanguage(name)) {
			delete(st.files, name)
		}
	}
	return nil
}

// languageOptions is the <option> list of the language picker, with native names.
func (st *static) languageOptions() string {
	var b strings.Builder
	for _, l := range st.langs {
		b.WriteString(`<option value="` + html.EscapeString(l) + `" lang="` + html.EscapeString(l) + `">` + html.EscapeString(st.locales[l].Name) + `</option>`)
	}
	return b.String()
}

// page returns the page name in a language, in the source language when it has no such page.
func (st *static) page(lang, name string) (*asset, bool) {
	if a, ok := st.files[localizedName(lang, name)]; ok {
		return a, true
	}
	a, ok := st.files[name]
	return a, ok
}

// negotiate picks the language of a page: the lang query parameter, then the lang cookie, then
// Accept-Language, then default_language; only enabled languages count.
func (st *static) negotiate(r *http.Request) string {
	if len(st.langs) < 2 {
		return st.defLang
	}
	if l := r.URL.Query().Get(langParam); slices.Contains(st.langs, l) {
		return l
	}
	if c, err := r.Cookie(langCookie); err == nil && slices.Contains(st.langs, c.Value) {
		return c.Value
	}
	for _, h := range r.Header.Values("Accept-Language") {
		if l := matchLanguage(h, st.langs); l != "" {
			return l
		}
	}
	return st.defLang
}

// matchLanguage returns the first of enabled the Accept-Language header asks for, by decreasing
// quality, comparing primary subtags ("fr-CA" matches "fr"); "" when none matches. A quality of 0
// means "not acceptable".
func matchLanguage(header string, enabled []string) string {
	for _, tag := range parseAcceptLanguage(header) {
		if slices.Contains(enabled, tag) {
			return tag
		}
	}
	return ""
}

// parseAcceptLanguage returns the primary subtags (lowercase) of an Accept-Language header by
// decreasing quality, the order of the header breaking ties. Tags with q=0, the wildcard and
// malformed entries are dropped.
func parseAcceptLanguage(header string) []string {
	type pref struct {
		tag string
		q   float64
	}
	var prefs []pref
	for part := range strings.SplitSeq(header, ",") {
		tag, params, _ := strings.Cut(part, ";")
		tag = strings.ToLower(strings.TrimSpace(tag))
		primary, _, _ := strings.Cut(tag, "-")
		if primary == "" || primary == "*" || len(primary) > 8 || strings.Trim(primary, "abcdefghijklmnopqrstuvwxyz") != "" {
			continue
		}
		q := 1.0
		for p := range strings.SplitSeq(params, ";") {
			if v, ok := strings.CutPrefix(strings.ReplaceAll(strings.ToLower(p), " ", ""), "q="); ok {
				f, err := strconv.ParseFloat(v, 64)
				if err != nil || f < 0 || f > 1 {
					f = 0
				}
				q = f
			}
		}
		if q > 0 {
			prefs = append(prefs, pref{primary, q})
		}
	}
	sort.SliceStable(prefs, func(i, j int) bool { return prefs[i].q > prefs[j].q })
	out := make([]string, len(prefs))
	for i, p := range prefs {
		out[i] = p.tag
	}
	return out
}

// addVary adds header names to the Vary header, in a single value.
func addVary(h http.Header, names ...string) {
	cur := h.Values("Vary")
	if len(cur) > 0 {
		names = append(cur, names...)
	}
	h.Set("Vary", strings.Join(names, ", "))
}
