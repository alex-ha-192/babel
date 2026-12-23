package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Device is a connected phone or Kobo.
type Device struct {
	ID, Kind, Name, ClientVersion string
	CreatedAt, LastSeenAt         time.Time
}

// Code makes a one-time code. It replaces any earlier one.
func (s *Service) Code(ctx context.Context, addr string, sess Session) (string, time.Time, error) {
	code, expires := newCode(), s.now().Add(codeLife)
	plain, _ := normalCode(code)
	err := s.WhileSignedIn(ctx, sess, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM device_codes"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO device_codes (hash, expires) VALUES (?, ?)",
			hashOf(plain), expires.UnixMilli())
		return err
	})
	if err != nil {
		return "", time.Time{}, err
	}
	s.Audit(ctx, "device_code_created", addr, "")
	return code, expires, nil
}

// useCode consumes the live code if secret matches it.
func (s *Service) useCode(ctx context.Context, secret string) (bool, error) {
	plain, ok := normalCode(secret)
	if !ok {
		return false, nil
	}
	res, err := s.db.W.ExecContext(ctx, "DELETE FROM device_codes WHERE hash = ? AND expires > ?",
		hashOf(plain), s.now().UnixMilli())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// validVersion allows the short plain strings that clients send (S-19).
func validVersion(v string) bool {
	return utf8.RuneCountInString(v) <= 32 && (v == "" || ValidName(v))
}

// Connect makes a device and its token. secret is a one-time code or the
// password.
func (s *Service) Connect(ctx context.Context, addr, username, secret, kind, name, version string) (Device, string, error) {
	if (kind != "phone" && kind != "kobo") || !ValidName(name) || !validVersion(version) {
		return Device{}, "", ErrInvalid
	}
	var passwordVersion int64
	right, err := s.limited(addr, func() (ok bool, err error) {
		o, err := s.owner(ctx)
		if err != nil {
			return false, err
		}
		passwordVersion = o.version
		if o.name != "" && o.name == username {
			if ok, err := s.useCode(ctx, secret); ok || err != nil {
				return ok, err
			}
		}
		ok, passwordVersion, err = s.checkPassword(ctx, username, secret)
		return ok, err
	})
	if err != nil {
		return Device{}, "", err
	}
	if !right {
		s.Audit(ctx, "sign_in_failed", addr, "")
		return Device{}, "", ErrWrongCredentials
	}
	s.afterCheck()
	token, now := TokenPrefix+randomSecret(), s.now()
	d := Device{ID: NewID(), Kind: kind, Name: name, ClientVersion: version, CreatedAt: now, LastSeenAt: now}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := unchanged(ctx, tx, passwordVersion); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM devices WHERE removed IS NULL AND seen > ?",
			now.Add(-DeviceIdleMax).UnixMilli()).Scan(&n); err != nil {
			return err
		}
		if n >= maxDevices {
			return ErrInvalid
		}
		_, err := tx.ExecContext(ctx,
			"INSERT INTO devices (id, kind, name, client_version, token_hash, created, seen) VALUES (?, ?, ?, ?, ?, ?, ?)",
			d.ID, d.Kind, d.Name, d.ClientVersion, hashOf(token), now.UnixMilli(), now.UnixMilli())
		return err
	})
	if err != nil {
		return Device{}, "", err
	}
	s.Audit(ctx, "device_added", addr, name)
	return d, token, nil
}

const deviceColumns = "id, kind, name, client_version, created, seen"

func scanDevice(row interface{ Scan(...any) error }, more ...any) (Device, error) {
	var d Device
	var created, seen int64
	err := row.Scan(append([]any{&d.ID, &d.Kind, &d.Name, &d.ClientVersion, &created, &seen}, more...)...)
	d.CreatedAt, d.LastSeenAt = time.UnixMilli(created), time.UnixMilli(seen)
	return d, err
}

// Authenticate looks up a bearer token.
func (s *Service) Authenticate(ctx context.Context, token string) (Device, error) {
	if !strings.HasPrefix(token, TokenPrefix) || len(token) != len(TokenPrefix)+43 {
		return Device{}, ErrInvalidToken
	}
	var removed sql.NullInt64
	d, err := scanDevice(s.db.R.QueryRowContext(ctx,
		"SELECT "+deviceColumns+", removed FROM devices WHERE token_hash = ?", hashOf(token)), &removed)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrInvalidToken
	}
	if err != nil {
		return Device{}, err
	}
	now := s.now()
	if removed.Valid || now.Sub(d.LastSeenAt) > DeviceIdleMax {
		return Device{}, ErrDeviceRemoved
	}
	if now.Sub(d.LastSeenAt) > time.Minute {
		d.LastSeenAt = now
		if _, err := s.db.W.ExecContext(ctx, "UPDATE devices SET seen = ? WHERE id = ?", now.UnixMilli(), d.ID); err != nil {
			return Device{}, err
		}
	}
	return d, nil
}

// Devices lists those still connected.
func (s *Service) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.R.QueryContext(ctx,
		"SELECT "+deviceColumns+" FROM devices WHERE removed IS NULL AND seen > ? ORDER BY created, id",
		s.now().Add(-DeviceIdleMax).UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

type removedDevice struct{ id, name string }

// markRemoved removes one device, or all of them when id is "".
func (s *Service) markRemoved(ctx context.Context, tx *sql.Tx, id string) ([]removedDevice, error) {
	rows, err := tx.QueryContext(ctx,
		"UPDATE devices SET removed = ? WHERE removed IS NULL AND (? = '' OR id = ?) RETURNING id, name",
		s.now().UnixMilli(), id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []removedDevice
	for rows.Next() {
		var d removedDevice
		if err := rows.Scan(&d.id, &d.name); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// cutOff ends the open requests of removed devices (S-8).
func (s *Service) cutOff(ctx context.Context, addr string, removed []removedDevice) {
	for _, d := range removed {
		s.mu.Lock()
		for cancel := range s.watchers[d.id] {
			(*cancel)()
		}
		delete(s.watchers, d.id)
		s.mu.Unlock()
		s.Audit(ctx, "device_removed", addr, d.name)
	}
}

// RemoveDevice ends a device's token and its open requests.
func (s *Service) RemoveDevice(ctx context.Context, addr, id string) error {
	if id == "" {
		return ErrNotFound
	}
	var removed []removedDevice
	err := s.db.Tx(ctx, func(tx *sql.Tx) (err error) {
		removed, err = s.markRemoved(ctx, tx, id)
		return err
	})
	if err != nil {
		return err
	}
	if len(removed) == 0 {
		return ErrNotFound
	}
	s.cutOff(ctx, addr, removed)
	return nil
}

// Watch returns a context that ends when the device is removed. Call done when
// the request finishes.
func (s *Service) Watch(ctx context.Context, id string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	key := &cancel
	s.mu.Lock()
	if s.watchers[id] == nil {
		s.watchers[id] = map[*context.CancelFunc]struct{}{}
	}
	s.watchers[id][key] = struct{}{}
	s.mu.Unlock()
	// The device may have been removed between authentication and here.
	var n int
	if err := s.db.R.QueryRowContext(ctx, "SELECT count(*) FROM devices WHERE id = ? AND removed IS NULL", id).Scan(&n); err != nil || n == 0 {
		cancel()
	}
	return ctx, func() {
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.watchers[id], key)
		if len(s.watchers[id]) == 0 {
			delete(s.watchers, id)
		}
	}
}
