// Package palette turns one brand colour into the 50 to 950 shade scale of the
// frontend (docs/SPEC.md section 8, primary_color and secondary_color).
//
// Shades are computed in OKLCH, a perceptual space where the lightness of two
// colours of the same L looks the same whatever their hue: the scale keeps the
// hue and the chroma of the given colour and follows a fixed lightness curve,
// so every colour gets the same text contrast at the same step.
package palette

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Steps are the shades of a scale, lightest first.
var Steps = [...]int{50, 100, 200, 300, 400, 500, 600, 700, 800, 900, 950}

// curve is the OKLCH lightness of each step, modelled on the usual blue scale
// (Tailwind blue-600 sits at 0.55, 400 at 0.71).
var curve = [...]float64{0.97, 0.935, 0.885, 0.81, 0.715, 0.625, 0.55, 0.485, 0.425, 0.375, 0.285}

const (
	// minGap is the smallest lightness difference between two consecutive steps.
	minGap = 0.025
	// maxLight600 caps step 600, the primary colour on a light page: 0.55 gives
	// at least 4.5:1 against white (WCAG AA for text).
	maxLight600 = 0.55
	// minLight400 floors step 400, the primary colour on the dark page.
	minLight400 = 0.64
	// anchorSplit is the lightness above which the colour is the 500 step
	// instead of the 600 one, so that step 600 stays readable on white.
	anchorSplit = 0.57
	// minAnchor and maxAnchor bound the lightness of the given colour (see Scale).
	minAnchor, maxAnchor = 0.3, 0.86
)

// Color is an sRGB colour.
type Color struct{ R, G, B uint8 }

// Parse reads #rgb or #rrggbb (case-insensitive).
func Parse(s string) (Color, error) {
	h, ok := strings.CutPrefix(strings.TrimSpace(s), "#")
	if !ok {
		return Color{}, fmt.Errorf("%q is not a colour: want #rrggbb or #rgb", s)
	}
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) != 6 {
		return Color{}, fmt.Errorf("%q is not a colour: want #rrggbb or #rgb", s)
	}
	for i := range len(h) {
		if c := h[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return Color{}, fmt.Errorf("%q is not a colour: want #rrggbb or #rgb", s)
		}
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return Color{}, errors.New("invalid colour")
	}
	return Color{uint8(v >> 16 & 0xff), uint8(v >> 8 & 0xff), uint8(v & 0xff)}, nil
}

// Hex returns the lowercase #rrggbb form.
func (c Color) Hex() string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// Luminance is the WCAG relative luminance.
func (c Color) Luminance() float64 {
	return 0.2126*toLinear(c.R) + 0.7152*toLinear(c.G) + 0.0722*toLinear(c.B)
}

// Contrast is the WCAG contrast ratio of two colours.
func Contrast(a, b Color) float64 {
	la, lb := a.Luminance(), b.Luminance()
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// LCH is a colour in OKLCH: lightness 0..1, chroma (about 0..0.37) and hue in degrees.
type LCH struct{ L, C, H float64 }

func toLinear(v uint8) float64 {
	f := float64(v) / 255
	if f <= 0.04045 {
		return f / 12.92
	}
	return math.Pow((f+0.055)/1.055, 2.4)
}

func fromLinear(f float64) float64 {
	if f <= 0.0031308 {
		return 12.92 * f
	}
	return 1.055*math.Pow(f, 1/2.4) - 0.055
}

// OKLCH converts the colour to OKLCH (Ottosson's matrices).
func (c Color) OKLCH() LCH {
	r, g, b := toLinear(c.R), toLinear(c.G), toLinear(c.B)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	L := 0.2104542553*l + 0.7936177850*m - 0.0040720468*s
	A := 1.9779984951*l - 2.4285922050*m + 0.4505937099*s
	B := 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
	h := math.Atan2(B, A) * 180 / math.Pi
	if h < 0 {
		h += 360
	}
	return LCH{L, math.Hypot(A, B), h}
}

// rgb converts to sRGB without clamping; ok reports whether it is inside the gamut.
func (o LCH) rgb() (r, g, b float64, ok bool) {
	a := o.C * math.Cos(o.H*math.Pi/180)
	bb := o.C * math.Sin(o.H*math.Pi/180)
	cube := func(x float64) float64 { return x * x * x }
	l := cube(o.L + 0.3963377774*a + 0.2158037573*bb)
	m := cube(o.L - 0.1055613458*a - 0.0638541728*bb)
	s := cube(o.L - 0.0894841775*a - 1.2914855480*bb)
	r = 4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	g = -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	b = -0.0041960863*l - 0.7034186147*m + 1.7076147010*s
	const eps = 1e-4
	ok = r >= -eps && r <= 1+eps && g >= -eps && g <= 1+eps && b >= -eps && b <= 1+eps
	return r, g, b, ok
}

// Color converts back to sRGB. A colour outside the gamut keeps its lightness and hue
// and loses chroma until it fits.
func (o LCH) Color() Color {
	o.L = math.Min(math.Max(o.L, 0), 1)
	if _, _, _, ok := o.rgb(); !ok {
		lo, hi := 0.0, o.C
		for range 24 {
			mid := (lo + hi) / 2
			if _, _, _, ok := (LCH{o.L, mid, o.H}).rgb(); ok {
				lo = mid
			} else {
				hi = mid
			}
		}
		o.C = lo
	}
	r, g, b, _ := o.rgb()
	q := func(f float64) uint8 {
		return uint8(math.Round(math.Min(math.Max(fromLinear(math.Min(math.Max(f, 0), 1)), 0), 1) * 255))
	}
	return Color{q(r), q(g), q(b)}
}

// Shade is one step of a scale.
type Shade struct {
	Step  int
	Color Color
}

// AnchorStep returns the step the primary colour takes: 600 (the colour used on a light
// page), or 500 for a light colour, whose 600 is then a darker, readable shade.
func AnchorStep(c Color) int {
	if c.OKLCH().L > anchorSplit {
		return 500
	}
	return 600
}

// Scale builds the 50 to 950 scale of c, c itself being the anchor step (500 or 600), unless
// it is too light or too dark to leave room for the other steps (see minAnchor).
// With contrast, step 600 is capped to keep AA contrast against white and step 400 is
// floored to stay legible on a dark page (a primary colour); a secondary colour does
// not need it.
func Scale(c Color, anchor int, contrast bool) []Shade {
	ai := 5
	if anchor == 600 {
		ai = 6
	}
	base := c.OKLCH()
	// A colour too light or too dark leaves no room for the other steps: it is moved
	// into [minAnchor, maxAnchor] (same hue and chroma), so white and black still give a scale.
	if l := math.Min(math.Max(base.L, minAnchor), maxAnchor); l != base.L {
		base.L = l
		c = base.Color()
	}
	d := base.L - curve[ai]
	var lights [len(Steps)]float64
	for k := range lights {
		span := float64(ai)
		if k > ai {
			span = float64(len(Steps) - 1 - ai)
		}
		w := 1 - math.Abs(float64(k-ai))/span
		lights[k] = curve[k] + d*w
	}
	lights[ai] = base.L
	if contrast {
		if ai != 6 {
			lights[6] = math.Min(lights[6], maxLight600)
		}
		if ai != 4 {
			lights[4] = math.Max(lights[4], minLight400)
		}
	}
	// Keep the scale strictly ordered, moving away from the anchor.
	for k := ai + 1; k < len(lights); k++ {
		lights[k] = math.Max(math.Min(lights[k], lights[k-1]-minGap), 0.08)
	}
	for k := ai - 1; k >= 0; k-- {
		lights[k] = math.Min(math.Max(lights[k], lights[k+1]+minGap), 0.99-minGap*float64(k))
	}
	out := make([]Shade, len(Steps))
	for k, step := range Steps {
		if k == ai {
			out[k] = Shade{step, c}
			continue
		}
		// Chroma fades towards the light and dark ends of the scale.
		f := 1.0
		if lights[k] > base.L {
			f = 1 - 0.75*(lights[k]-base.L)/(0.99-base.L)
		} else if base.L > 0.08 {
			f = 1 - 0.45*(base.L-lights[k])/(base.L-0.08)
		}
		out[k] = Shade{step, LCH{lights[k], base.C * f, base.H}.Color()}
	}
	return out
}

// Backdrop is the page background of a primary colour: the dark header and page gradient,
// and the light page gradient.
type Backdrop struct {
	BandBg, BandBgDeep            Color // dark mode header and gradient ends
	LightFrom, LightTo, LightGlow Color // light mode page gradient and corner glow
}

// BackdropOf derives the page background from the hue of c, with the lightness of the
// stock look (a deep night tone in dark mode, a barely tinted white in light mode).
func BackdropOf(c Color) Backdrop {
	p := c.OKLCH()
	tone := func(l, chroma, limit float64) Color { return LCH{l, math.Min(p.C*chroma, limit), p.H}.Color() }
	return Backdrop{
		BandBg:     tone(0.22, 0.5, 0.07),
		BandBgDeep: tone(0.16, 0.45, 0.06),
		LightFrom:  tone(0.965, 0.15, 0.025),
		LightTo:    tone(0.975, 0.08, 0.015),
		LightGlow:  tone(0.88, 0.45, 0.09),
	}
}

// Stylesheet returns the CSS overriding the custom properties the colour presets set:
// the primary palette (--color-cornflower-blue-*) and the page background for a primary
// colour, the secondary palette (--color-jacaranda-*) for a secondary one. A nil colour
// leaves the theme as it is. The result is empty when both are nil.
func Stylesheet(primary, secondary *Color) string {
	if primary == nil && secondary == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(":root {\n")
	scale := func(name string, c Color, anchor int, contrast bool) {
		for _, s := range Scale(c, anchor, contrast) {
			fmt.Fprintf(&b, "  --color-%s-%d: %s;\n", name, s.Step, s.Color.Hex())
		}
	}
	if primary != nil {
		scale("cornflower-blue", *primary, AnchorStep(*primary), true)
		bd := BackdropOf(*primary)
		fmt.Fprintf(&b, "  --band-bg: %s;\n  --band-bg-deep: %s;\n  --page-light-from: %s;\n  --page-light-to: %s;\n",
			bd.BandBg.Hex(), bd.BandBgDeep.Hex(), bd.LightFrom.Hex(), bd.LightTo.Hex())
		if secondary == nil {
			fmt.Fprintf(&b, "  --page-light-glow: %s;\n", bd.LightGlow.Hex())
		}
	}
	if secondary != nil {
		scale("jacaranda", *secondary, 500, false)
		fmt.Fprintf(&b, "  --page-light-glow: %s;\n", BackdropOf(*secondary).LightGlow.Hex())
	}
	b.WriteString("}\n")
	return b.String()
}
