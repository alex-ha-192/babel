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
