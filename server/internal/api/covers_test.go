package api

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestCovers(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	book := f.upload(s, makeBook(t, "The Title", "An Author", 0)).body
	id := book["id"].(string)
	if book["state"] != "finding_details" || book["cover_version"].(float64) != 0 {
		t.Fatal(book)
	}
	f.find.Drain(context.Background())
	book = f.do(call{method: "GET", path: "/books/" + id, cookie: s}).body
	if book["state"] != "ready" || book["cover_version"].(float64) != 1 {
		t.Fatal("no cover was drawn", book)
	}
	token, _ := f.connect("kobo", testPass)
	r := f.do(call{method: "GET", path: "/books/" + id + "/cover/kobo-list?v=1", token: token})
	if r.status != 200 || r.header.Get("Content-Type") != "image/jpeg" || r.header.Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Fatal(r.status, r.header)
	}
	for _, bad := range []string{"huge", "..%2F..%2Fbabel.db"} {
		if f.do(call{method: "GET", path: "/books/" + id + "/cover/" + bad, token: token}).status == 200 {
			t.Error("served", bad)
		}
	}
	if r := f.do(call{method: "PUT", path: "/books/" + id + "/cover", cookie: s, body: "<svg/>"}); r.code() != "bad_image" {
		t.Error(r.status, r.code())
	}
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 100, 150)))
	r = f.do(call{method: "PUT", path: "/books/" + id + "/cover", cookie: s, body: pic.String()})
	if r.status != 200 || r.body["cover_version"].(float64) != 2 {
		t.Fatal(r.status, r.body)
	}
	data, _, err := f.lib.Cover(context.Background(), id, "large")
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 100 {
		t.Error(cfg, err)
	}
	// Switched off, there is nothing to suggest and nothing goes out.
	if r := f.do(call{method: "GET", path: "/books/" + id + "/matches", cookie: s}); r.status != 200 || len(r.body["matches"].([]any)) != 0 {
		t.Error(r.status, r.body)
	}
	if f.do(call{method: "GET", path: "/match-covers/nothing", cookie: s}).status != 404 {
		t.Error("unknown match")
	}
}

// A book that was being worked on when the server stopped is not decoded again.
func TestCrashedBookGetsDrawnCover(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	id := f.upload(s, makeBook(t, "T", "A", 0)).body["id"].(string)
	ctx := context.Background()
	if n, err := f.lib.BeginDetails(ctx, id); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	f.find.Drain(ctx)
	book := f.do(call{method: "GET", path: "/books/" + id, cookie: s}).body
	if book["state"] != "ready" || book["cover_version"].(float64) != 1 {
		t.Fatal(book)
	}
}
