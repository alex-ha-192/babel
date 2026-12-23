package auth

import (
	"context"
	"log/slog"
	"strings"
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
		// Failures are capped on their own, so that a stream of them can't
		// push what really happened out of the log.
		_, err = s.db.W.ExecContext(ctx, "DELETE FROM audit WHERE ("+isFailure+") = ?1 AND id NOT IN (SELECT id FROM audit WHERE ("+isFailure+") = ?1 ORDER BY id DESC LIMIT ?2)",
			strings.HasSuffix(event, "_failed"), map[bool]int{true: maxFailures, false: maxAudit}[strings.HasSuffix(event, "_failed")])
	}
	if err != nil {
		slog.Error("audit", "event", event, "error", err)
	}
}

const (
	isFailure   = "event IN ('sign_in_failed', 'setup_failed')"
	maxFailures = 500
)

// Entries returns the newest entries first, of which at most a quarter are
// failed attempts.
func (s *Service) Entries(ctx context.Context, limit int) ([]Entry, error) {
	rows, err := s.db.R.QueryContext(ctx,
		"SELECT at, event, address, device_name FROM ("+
			"SELECT * FROM (SELECT * FROM audit WHERE "+isFailure+" ORDER BY id DESC LIMIT ?1) UNION ALL "+
			"SELECT * FROM (SELECT * FROM audit WHERE NOT ("+isFailure+") ORDER BY id DESC LIMIT ?2)) ORDER BY id DESC",
		limit/4, limit-limit/4)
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
