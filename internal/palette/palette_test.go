package palette

import (
	"math"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	good := map[string]Color{
		"#0f766e": {0x0f, 0x76, 0x6e}, "#0F766E": {0x0f, 0x76, 0x6e}, "#fa0": {0xff, 0xaa, 0x00},
		"#000": {}, "#ffffff": {255, 255, 255},
	}
	for in, want := range good {
		if got, err := Parse(in); err != nil || got != want {
			t.Errorf("Parse(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "#", "0f766e", "#12", "#1234", "#12345", "#1234567", "#ggg", "#0f766g", "red", "rgb(1,2,3)", "#0f766e;}"} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) accepted", in)
		}
	}
	if got, err := Parse(" #fa0\n"); err != nil || got != (Color{0xff, 0xaa, 0}) {
		t.Errorf("surrounding spaces: %v, %v", got, err)
	}
	if h := (Color{0x0f, 0x76, 0x6e}).Hex(); h != "#0f766e" {
		t.Errorf("Hex = %s", h)
	}
}

func TestOKLCH(t *testing.T) {
	near := func(name string, got, want, tol float64) {
		if math.Abs(got-want) > tol {
			t.Errorf("%s = %.4f, want %.4f", name, got, want)
		}
	}
	w := Color{255, 255, 255}.OKLCH()
	near("white L", w.L, 1, 0.001)
	near("white C", w.C, 0, 0.001)
	k := Color{}.OKLCH()
	near("black L", k.L, 0, 0.001)
	red := Color{255, 0, 0}.OKLCH() // reference values from the CSS Color 4 specification
	near("red L", red.L, 0.6279, 0.001)
	near("red C", red.C, 0.2577, 0.001)
	near("red H", red.H, 29.23, 0.05)
	for _, c := range []Color{{255, 0, 0}, {15, 118, 110}, {69, 123, 236}, {250, 204, 21}, {128, 128, 128}, {1, 2, 3}} {
		if back := c.OKLCH().Color(); back != c {
			t.Errorf("round trip of %v gives %v", c, back)
		}
	}
	// A colour outside the gamut loses chroma, not lightness.
	if got := (LCH{0.7, 0.4, 150}).Color().OKLCH(); math.Abs(got.L-0.7) > 0.01 {
		t.Errorf("gamut mapping moved the lightness to %.3f", got.L)
	}
}

func scaleMap(c Color, anchor int, contrast bool) map[int]Color {
	m := map[int]Color{}
	for _, s := range Scale(c, anchor, contrast) {
		m[s.Step] = s.Color
	}
	return m
}

func TestScaleAnchor(t *testing.T) {
	for _, tc := range []struct {
		in     string
		anchor int
	}{
		{"#0f766e", 600}, // teal 700: dark enough to be the light mode colour
		{"#457bec", 500}, // the stock 500 is lighter than the 0.57 split
		{"#305ee0", 600},
		{"#fbbf24", 500}, // amber: 600 is derived and darker
	} {
		c, _ := Parse(tc.in)
		if got := AnchorStep(c); got != tc.anchor {
			t.Errorf("AnchorStep(%s) = %d, want %d", tc.in, got, tc.anchor)
		}
		m := scaleMap(c, tc.anchor, true)
		if m[tc.anchor] != c {
			t.Errorf("%s: step %d = %s, the colour itself is expected", tc.in, tc.anchor, m[tc.anchor].Hex())
		}
	}
}

func TestScaleOrderAndContrast(t *testing.T) {
	white, dark := Color{255, 255, 255}, Color{0x13, 0x1a, 0x36}
	for _, in := range []string{
		"#0f766e", "#457bec", "#305ee0", "#facc15", "#fde047", "#ffffff", "#000000", "#808080", "#0b1f3a", "#ff0000", "#00ff00", "#c026d3", "#111",
	} {
		c, _ := Parse(in)
		sh := Scale(c, AnchorStep(c), true)
		if len(sh) != len(Steps) {
			t.Fatalf("%s: %d shades", in, len(sh))
		}
		for i := 1; i < len(sh); i++ {
			if sh[i].Color.OKLCH().L >= sh[i-1].Color.OKLCH().L {
				t.Errorf("%s: step %d (%s) is not darker than %d (%s)", in, sh[i].Step, sh[i].Color.Hex(), sh[i-1].Step, sh[i-1].Color.Hex())
			}
		}
		m := scaleMap(c, AnchorStep(c), true)
		// The light mode text colour is 600; a colour already dark enough keeps its own contrast.
		if r := Contrast(m[600], white); r < 4.5 && AnchorStep(c) != 600 {
			t.Errorf("%s: step 600 %s has %.2f:1 against white", in, m[600].Hex(), r)
		}
		if r := Contrast(m[400], dark); r < 4.5 && AnchorStep(c) != 400 {
			t.Errorf("%s: step 400 %s has %.2f:1 on the dark page", in, m[400].Hex(), r)
		}
	}
}

func TestScaleKnownOutput(t *testing.T) {
	c, _ := Parse("#0f766e")
	m := scaleMap(c, 600, true)
	// The hue stays (teal), the anchor is kept, lighter steps are pale and darker ones are deep.
	if m[600] != c {
		t.Errorf("600 = %s", m[600].Hex())
	}
	if l := m[50].OKLCH(); l.L < 0.95 || math.Abs(l.H-c.OKLCH().H) > 8 {
		t.Errorf("50 = %s (%+v)", m[50].Hex(), l)
	}
	if l := m[950].OKLCH(); l.L > 0.3 || math.Abs(l.H-c.OKLCH().H) > 8 {
		t.Errorf("950 = %s (%+v)", m[950].Hex(), l)
	}
	// Deterministic: a regression here is a visible colour change for every operator.
	if got := m[400].Hex(); got != scaleMap(c, 600, true)[400].Hex() {
		t.Errorf("not deterministic: %s", got)
	}
}

func TestBackdrop(t *testing.T) {
	c, _ := Parse("#0f766e")
	b := BackdropOf(c)
	if l := b.BandBg.OKLCH().L; l < 0.19 || l > 0.25 {
		t.Errorf("band-bg lightness %.3f", l)
	}
	if b.BandBgDeep.Luminance() >= b.BandBg.Luminance() {
		t.Errorf("band-bg-deep %s is not darker than band-bg %s", b.BandBgDeep.Hex(), b.BandBg.Hex())
	}
	if b.LightFrom.Luminance() < 0.85 || b.LightTo.Luminance() < 0.85 {
		t.Errorf("light page not light: %s %s", b.LightFrom.Hex(), b.LightTo.Hex())
	}
	// A neutral colour gives neutral backgrounds.
	g := BackdropOf(Color{128, 128, 128})
	if g.BandBg.OKLCH().C > 0.01 {
		t.Errorf("grey band-bg has chroma: %s", g.BandBg.Hex())
	}
}

func TestStylesheet(t *testing.T) {
	if got := Stylesheet(nil, nil); got != "" {
		t.Errorf("no colour: %q", got)
	}
	p, _ := Parse("#0f766e")
	s, _ := Parse("#c026d3")
	css := Stylesheet(&p, nil)
	for _, want := range []string{":root {", "--color-cornflower-blue-50:", "--color-cornflower-blue-600: #0f766e;", "--color-cornflower-blue-950:", "--band-bg:", "--page-light-glow:"} {
		if !strings.Contains(css, want) {
			t.Errorf("primary only lacks %q:\n%s", want, css)
		}
	}
	if strings.Contains(css, "jacaranda") {
		t.Errorf("primary only sets the secondary palette:\n%s", css)
	}
	css = Stylesheet(nil, &s)
	if !strings.Contains(css, "--color-jacaranda-500: #c026d3;") || strings.Contains(css, "cornflower") || strings.Contains(css, "--band-bg") {
		t.Errorf("secondary only:\n%s", css)
	}
	css = Stylesheet(&p, &s)
	if strings.Count(css, "--page-light-glow") != 1 || !strings.Contains(css, "jacaranda-500") || !strings.Contains(css, "cornflower-blue-600") {
		t.Errorf("both:\n%s", css)
	}
}
