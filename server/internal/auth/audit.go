package auth

import (
	"context"
	"log/slog"
	"time"
)

// Entry is one line of the audit log (S-23).
type Entry struct {
	At                         time.Time
	Event, Address, DeviceName string
}

// Audit records an event. It never takes secrets. A failure to record is logged
// but does not undo what already happened.
func (s *Service) Audit(ctx context.Context, event, address, deviceName string) {
	ctx = context.WithoutCancel(ctx)
	_, err := s.db.W.ExecContext(ctx, "INSERT INTO audit (at, event, address, device_name) VALUES (?, ?, ?, ?)",
		s.now().UnixMilli(), event, address, deviceName)
	if err == nil {
		_, err = s.db.W.ExecContext(ctx, "DELETE FROM audit WHERE id <= (SELECT max(id) FROM audit) - ?", maxAudit)
	}
	if err != nil {
		slog.Error("audit", "event", event, "error", err)
	}
}

// Entries returns the newest entries first.
func (s *Service) Entries(ctx context.Context, limit int) ([]Entry, error) {
	rows, err := s.db.R.QueryContext(ctx, "SELECT at, event, address, device_name FROM audit ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var at int64
		if err := rows.Scan(&at, &e.Event, &e.Address, &e.DeviceName); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(at)
		out = append(out, e)
	}
	return out, rows.Err()
}
