package api

import (
	"testing"
	"time"
)

// FuzzSyncOp checks that no op a device sends can make reading it panic (B-6).
func FuzzSyncOp(f *testing.F) {
	f.Add([]byte(`{"op_id":"00000000-0000-4000-8000-000000000001","type":"highlight_put","book_id":"00000000-0000-4000-8000-000000000002","at":"2027-01-05T09:00:00Z","highlight":{}}`))
	f.Add([]byte(`{"op_id":"00000000-0000-4000-8000-000000000001","type":"position","locator":null}`))
	now := time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, raw []byte) {
		op, reason, err := parseOp(raw, time.Second, now)
		if err != nil || reason != "" {
			return
		}
		if op.At.After(now) || op.Type == "position" && op.Locator == nil || op.Type == "highlight_put" && op.Highlight == nil {
			t.Fatalf("accepted a half-read op: %s", raw)
		}
	})
}
