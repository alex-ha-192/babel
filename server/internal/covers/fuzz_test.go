package covers

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

// FuzzDecode checks that no picture can make decoding panic (B-6).
func FuzzDecode(f *testing.F) {
	var seed bytes.Buffer
	png.Encode(&seed, image.NewGray(image.Rect(0, 0, 8, 8)))
	f.Add(seed.Bytes())
	f.Add([]byte("\xff\xd8\xff\xc2\x00\x11\x08\x00\x10\x00\x10\x03\x01\x22\x00\x02\x11\x01\x03\x11\x01"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if img, err := Decode(data); err == nil && img.Bounds().Empty() {
			t.Fatal("an empty picture was accepted")
		}
	})
}
