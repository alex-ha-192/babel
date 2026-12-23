package covers

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestHugeImageRefused(t *testing.T) {
	ihdr := append([]byte("IHDR"), 0, 0, 0xea, 0x60, 0, 0, 0xea, 0x60, 8, 0, 0, 0, 0)
	data := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d"), ihdr...)
	data = binary.BigEndian.AppendUint32(data, crc32.ChecksumIEEE(ihdr))
	if _, err := Decode(data); err != ErrBadImage {
		t.Error(err)
	}
	for _, bad := range []string{"", "<svg/>", "BM123456"} {
		if _, err := Decode([]byte(bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestVariantsDropMetadata(t *testing.T) {
	var in bytes.Buffer
	png.Encode(&in, image.NewRGBA(image.Rect(0, 0, 1000, 1500)))
	raw := append(in.Bytes(), []byte("secret-location-data")...)
	img, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	all, err := All(img)
	if err != nil || len(all) != 4 {
		t.Fatal(err)
	}
	for name, data := range all {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		v := Variants[name]
		if err != nil || cfg.Width > v.W || cfg.Height > v.H || bytes.Contains(data, []byte("secret")) || bytes.Contains(data, []byte("Exif")) {
			t.Error(name, err, cfg.Width, cfg.Height)
		}
	}
}

func TestDraw(t *testing.T) {
	for _, title := range []string{"", "A very long title that has to wrap over many lines because it keeps going on and on and on", "Supercalifragilisticexpialidocious_Supercalifragilisticexpialidocious", "Война и мир"} {
		img, err := Draw(title, "An Author")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := All(img); err != nil {
			t.Fatal(err)
		}
	}
}

func jpegHeader(marker byte, w, h int, sampling ...byte) []byte {
	seg := []byte{8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), byte(len(sampling))}
	for i, s := range sampling {
		seg = append(seg, byte(i+1), s, 0)
	}
	out := []byte{0xff, 0xd8, 0xff, marker, 0, byte(len(seg) + 2)}
	return append(out, seg...)
}

func pngHeader(w, h int, depth, colour, interlace byte) []byte {
	ihdr := []byte("IHDR")
	ihdr = binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(ihdr, uint32(w)), uint32(h))
	ihdr = append(ihdr, depth, colour, 0, 0, interlace)
	out := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d"), ihdr...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(ihdr))
}

// Under the pixel limit, but too expensive to decode.
func TestDecodeCost(t *testing.T) {
	for name, data := range map[string][]byte{
		"progressive CMYK":  jpegHeader(0xc2, 7000, 7000, 0x11, 0x11, 0x11, 0x11),
		"progressive 4:4:4": jpegHeader(0xc2, 7000, 7000, 0x11, 0x11, 0x11),
		"16 bit interlaced": pngHeader(7000, 7000, 16, 6, 1),
		"16 bit":            pngHeader(7000, 7000, 16, 6, 0),
	} {
		format := "jpeg"
		if data[0] == 0x89 {
			format = "png"
		}
		cfg := image.Config{Width: 7000, Height: 7000}
		if cost, ok := decodeCost(data, format, cfg); !ok || cost <= maxDecode {
			t.Error(name, "allowed at", cost>>20, "MiB")
		}
		if _, err := Decode(data); err != ErrBadImage {
			t.Error(name, err)
		}
	}
	for name, data := range map[string][]byte{
		"baseline 4:2:0":    jpegHeader(0xc0, 7000, 7000, 0x22, 0x11, 0x11),
		"progressive cover": jpegHeader(0xc2, 1600, 2400, 0x22, 0x11, 0x11),
		"8 bit":             pngHeader(1600, 2400, 8, 6, 0),
	} {
		format, cfg := "jpeg", image.Config{Width: 7000, Height: 7000}
		if data[0] == 0x89 {
			format = "png"
		}
		if name != "baseline 4:2:0" {
			cfg = image.Config{Width: 1600, Height: 2400}
		}
		if cost, ok := decodeCost(data, format, cfg); !ok || cost > maxDecode {
			t.Error(name, "refused at", cost>>20, "MiB", ok)
		}
	}
}
