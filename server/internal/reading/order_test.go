package reading

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"babel/internal/library"
	"babel/internal/locate"
	"babel/internal/store"
)

// TestAnyOrder sends the same ops from two devices in different orders, with
// repeats, and expects the same end state every time.
func TestAnyOrder(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)
	data, err := os.ReadFile("../../../testdata/xpointer/books/inline.epub")
	if err != nil {
		t.Fatal(err)
	}
	for round := range 40 {
		rng := rand.New(rand.NewPCG(uint64(round), 1))
		var ops []Op
		marks := []string{"m1", "m2"}
		// Times often collide, so ties are settled too.
		at := func() time.Time { return base.Add(time.Duration(rng.IntN(6)) * time.Second) }
		for i := range 14 {
			op := Op{ID: fmt.Sprintf("op-%02d", i), At: at()}
			switch rng.IntN(3) {
			case 0:
				total := []float64{0.2, 0.5, 0.99}[rng.IntN(3)]
				op.Type, op.Locator = "position", &locate.Locator{FileSHA256: "other", Total: &total}
			case 1:
				op.Type, op.Status = "status", []string{"not_started", "reading", "finished"}[rng.IntN(3)]
			default:
				id := marks[rng.IntN(2)]
				op.Type, op.Highlight = "highlight_put", &Highlight{ID: id, Kind: "bookmark", Color: fmt.Sprint(rng.IntN(9)), Locator: locate.Locator{}}
			}
			ops = append(ops, op)
		}
		// A deletion only comes from a device that has seen the highlight.
		var deletes []Op
		for i, id := range marks {
			deletes = append(deletes, Op{ID: fmt.Sprintf("del-%d", i), Type: "highlight_delete", At: at(), HighlightID: id})
			ops = append(ops, Op{ID: fmt.Sprintf("first-%d", i), Type: "highlight_put", At: base.Add(-time.Hour),
				Highlight: &Highlight{ID: id, Kind: "bookmark"}})
		}
		var want string
		for try := range 6 {
			db, err := store.Open(ctx, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			lib, err := library.Open(db, t.TempDir(), t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			book := add(t, lib, data)
			s := New(db, lib, func() time.Time { return base })
			order := slices.Clone(ops)
			rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
			// The first puts go first, then everything else, then repeats.
			slices.SortStableFunc(order, func(a, b Op) int {
				return boolToInt(b.At.Before(base)) - boolToInt(a.At.Before(base))
			})
			for _, d := range deletes {
				n := 2 + rng.IntN(len(order)-1)
				order = slices.Insert(order, n, d)
			}
			order = append(order, order[rng.IntN(len(order))], order[rng.IntN(len(order))])
			for _, op := range order {
				op.BookID, op.Raw = book, []byte(op.ID)
				if op.Locator != nil {
					loc := *op.Locator
					op.Locator = &loc
				}
				if _, err := s.Apply(ctx, "device", op); err != nil {
					t.Fatal(err)
				}
			}
			page, err := s.Changes(ctx, "", true)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range page.Reading {
				got = append(got, fmt.Sprint(r.Status, r.StatusAt, r.ReadAt))
				if r.Locator != nil {
					got = append(got, fmt.Sprint(*r.Locator.Total))
				}
			}
			for _, m := range page.Marks {
				line := fmt.Sprint(m.ID, m.Deleted, m.UpdatedAt)
				if m.Highlight != nil {
					line += m.Highlight.Color
				}
				got = append(got, line)
			}
			slices.Sort(got)
			if try == 0 {
				want = fmt.Sprint(got)
			} else if fmt.Sprint(got) != want {
				t.Fatalf("round %d: order changed the result\n%s\n%v", round, want, got)
			}
			lib.Close()
			db.Close()
		}
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func add(t *testing.T, lib *library.Library, data []byte) string {
	t.Helper()
	f, name, err := lib.NewUpload()
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Discard(f, name)
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	b, err := lib.Import(context.Background(), f, int64(len(data)), hex.EncodeToString(sum[:]), "inline.epub")
	if err != nil {
		t.Fatal(err)
	}
	return b.ID
}
