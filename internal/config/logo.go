package config

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf8"

	"github.com/retyc/retyc-paste/internal/palette"
)

// MaxLogoFile bounds logo_file (and each file of branding_dir): it is held in memory and served as is.
const MaxLogoFile = 2 << 20

// Logo is the image of logo_file, identified by its content.
type Logo struct {
	Data []byte
	Ext  string // "png", "svg", "jpg" or "webp": the logo is served at /logo.<Ext>
	MIME string
	// Width and Height are the pixel size of a PNG (0 for the other formats).
	Width, Height int
}

// SniffLogo identifies a PNG, SVG, JPEG or WebP image by its content. The name
// of the file does not matter.
func SniffLogo(data []byte) (*Logo, error) {
	switch {
	case len(data) == 0:
		return nil, errors.New("empty file")
	case len(data) > MaxLogoFile:
		return nil, fmt.Errorf("larger than %d bytes", MaxLogoFile)
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		l := &Logo{Data: data, Ext: "png", MIME: "image/png"}
		if len(data) >= 24 && string(data[12:16]) == "IHDR" {
			l.Width = int(binary.BigEndian.Uint32(data[16:20]))
			l.Height = int(binary.BigEndian.Uint32(data[20:24]))
		}
		return l, nil
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return &Logo{Data: data, Ext: "jpg", MIME: "image/jpeg"}, nil
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return &Logo{Data: data, Ext: "webp", MIME: "image/webp"}, nil
	case utf8.Valid(data) && bytes.Contains(bytes.ToLower(data), []byte("<svg")):
		return &Logo{Data: data, Ext: "svg", MIME: "image/svg+xml"}, nil
	}
	return nil, errors.New("not a PNG, SVG, JPEG or WebP image")
}

// ReadLogo reads and checks the file of logo_file.
func ReadLogo(name string) (*Logo, error) {
	f, err := os.Open(name) //nolint:gosec // operator-supplied path
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxLogoFile+1))
	if err != nil {
		return nil, err
	}
	l, err := SniffLogo(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return l, nil
}

// hexColor normalises a #rgb or #rrggbb colour of primary_color and secondary_color to
// lowercase #rrggbb.
func hexColor(s string) (string, error) {
	c, err := palette.Parse(s)
	if err != nil {
		return "", err
	}
	return c.Hex(), nil
}
