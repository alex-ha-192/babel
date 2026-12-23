// Package covers re-encodes every picture we serve and draws one when there is
// none (S-16).
package covers

import (
	"bytes"
	"errors"
	"hash/fnv"
	"image"
	"image/color"
	_ "image/gif" // accepted input
	"image/jpeg"
	_ "image/png" // accepted input
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp" // accepted input
)

const (
	MaxBytes  = 20 << 20
	MaxPixels = 50_000_000
	quality   = 85
	// maxDecode bounds the memory one picture may take to decode. Pixels alone
	// don't: some formats need 20 bytes for each.
	maxDecode = 150 << 20
)

// ErrBadImage means the bytes are not a picture we accept.
var ErrBadImage = errors.New("not a usable image")

// Variant is one size to serve.
type Variant struct {
	W, H int
	Grey bool
}

// Variants are the sizes from contract.md.
var Variants = map[string]Variant{
	"kobo-list":   {128, 192, true},
	"kobo-detail": {424, 636, true},
	"small":       {192, 288, false},
	"large":       {640, 960, false},
}

// jpegCost walks the segments before the frame header. It is stricter than the
// decoder, so it can't read a different header than the decoder does.
func jpegCost(data []byte) (int64, bool) {
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xff {
			return 0, false
		}
		m := data[i+1]
		if m == 0xff { // fill byte
			i++
			continue
		}
		if m < 0xc0 || (m >= 0xd0 && m <= 0xda) {
			return 0, false
		}
		n := int(data[i+2])<<8 | int(data[i+3])
		if n < 2 || i+2+n > len(data) {
			return 0, false
		}
		seg := data[i+4 : i+2+n]
		i += 2 + n
		if m > 0xcf || m == 0xc4 || m == 0xc8 || m == 0xcc {
			continue
		}
		if len(seg) < 6 {
			return 0, false
		}
		h, w, comps := int64(seg[1])<<8|int64(seg[2]), int64(seg[3])<<8|int64(seg[4]), int(seg[5])
		if comps < 1 || comps > 4 || len(seg) < 6+3*comps {
			return 0, false
		}
		var maxH, maxV, blocks int64 = 1, 1, 0
		for c := range comps {
			hv := seg[7+3*c]
			maxH, maxV = max(maxH, int64(hv>>4)), max(maxV, int64(hv&15))
			blocks += int64(hv>>4) * int64(hv&15)
		}
		// Sizes are rounded up to whole blocks of the largest sampling.
		w, h = w+8*maxH, h+8*maxV
		samples := w * h * blocks / (maxH * maxV)
		cost := samples
		if m == 0xc2 { // progressive: every coefficient is kept as 4 bytes
			cost += 4 * samples
		}
		if comps == 4 { // converted to a second image
			cost += 4 * w * h
		}
		return cost, true
	}
	return 0, false
}

// decodeCost estimates, from the header, the bytes a picture needs to decode.
func decodeCost(data []byte, format string, cfg image.Config) (int64, bool) {
	pixels := int64(cfg.Width) * int64(cfg.Height)
	switch format {
	case "jpeg":
		return jpegCost(data)
	case "png":
		if len(data) < 29 {
			return 0, false
		}
		depth, colour, interlaced := data[24], data[25], data[28] != 0
		channels := map[byte]int64{0: 1, 2: 4, 3: 1, 4: 4, 6: 4}[colour]
		cost := pixels * channels
		if depth == 16 {
			cost *= 2
		}
		if interlaced { // each pass is decoded into an image of its own
			cost *= 2
		}
		return cost, channels != 0
	case "gif":
		return pixels, true
	case "webp":
		return 8 * pixels, true
	}
	return 0, false
}

// Decode reads a JPEG, PNG, GIF or WebP after checking what it would take.
func Decode(data []byte) (image.Image, error) {
	if len(data) > MaxBytes {
		return nil, ErrBadImage
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return nil, ErrBadImage
	}
	if cost, ok := decodeCost(data, format, cfg); !ok || cost > maxDecode {
		return nil, ErrBadImage
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrBadImage
	}
	return img, nil
}

// Fit scales src to fit inside w by h on white, without enlarging, and encodes
// it as a new JPEG, which carries none of the original's metadata.
func Fit(src image.Image, w, h int, grey bool) ([]byte, error) {
	b := src.Bounds()
	scale := min(float64(w)/float64(b.Dx()), float64(h)/float64(b.Dy()), 1)
	r := image.Rect(0, 0, max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale)))
	var dst draw.Image = image.NewRGBA(r)
	if grey {
		dst = image.NewGray(r)
	}
	draw.Draw(dst, r, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(dst, r, src, b, draw.Over, nil)
	var out bytes.Buffer
	err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality})
	return out.Bytes(), err
}

// Height returns a picture's height without decoding it, or 0.
func Height(data []byte) int {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0
	}
	return cfg.Height
}

// All makes every variant. Large comes first and the others are made from it,
// so a huge original is only walked twice.
func All(src image.Image) (map[string][]byte, error) {
	large := Variants["large"]
	first, err := Fit(src, large.W, large.H, false)
	if err != nil {
		return nil, err
	}
	base, err := jpeg.Decode(bytes.NewReader(first))
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{"large": first}
	for name, v := range Variants {
		if name != "large" {
			if out[name], err = Fit(base, v.W, v.H, v.Grey); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

var (
	bold, _    = opentype.Parse(gobold.TTF)
	regular, _ = opentype.Parse(goregular.TTF)
	palette    = []color.RGBA{{31, 78, 69, 255}, {74, 52, 100, 255}, {122, 58, 46, 255}, {36, 66, 110, 255}, {92, 78, 30, 255}, {60, 66, 72, 255}}
)

func face(f *opentype.Font, size float64) (font.Face, error) {
	return opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
}

// wrap breaks text into at most n lines no wider than width.
func wrap(f font.Face, text string, width, n int) []string {
	var lines []string
	line := ""
	fits := func(s string) bool { return font.MeasureString(f, s).Ceil() <= width }
	for _, word := range strings.Fields(text) {
		for !fits(word) && len([]rune(word)) > 1 {
			word = string([]rune(word)[:len([]rune(word))-1])
		}
		switch {
		case line == "":
			line = word
		case fits(line + " " + word):
			line += " " + word
		default:
			lines = append(lines, line)
			line = word
		}
		if len(lines) == n {
			lines[n-1] += "…"
			return lines
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// Draw makes a plain cover from the title and author.
func Draw(title, author string) (image.Image, error) {
	const w, h, margin = 640, 960, 56
	sum := fnv.New32a()
	sum.Write([]byte(title + "\x00" + author))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(palette[int(sum.Sum32()%uint32(len(palette)))]), image.Point{}, draw.Src)
	write := func(f *opentype.Font, size float64, text string, y, maxLines int) error {
		fc, err := face(f, size)
		if err != nil {
			return err
		}
		defer fc.Close()
		d := font.Drawer{Dst: img, Src: image.White, Face: fc}
		for i, line := range wrap(fc, text, w-2*margin, maxLines) {
			d.Dot = fixed.P(margin, y+i*int(size*1.25))
			d.DrawString(line)
		}
		return nil
	}
	if err := write(bold, 62, title, 190, 6); err != nil {
		return nil, err
	}
	if err := write(regular, 38, author, 800, 2); err != nil {
		return nil, err
	}
	return img, nil
}
