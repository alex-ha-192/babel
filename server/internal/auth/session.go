package auth

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Session is one signed-in browser.
type Session struct {
	Hash      []byte
	Username  string
	ExpiresAt time.Time
	ReauthAt  time.Time
}

func expiry(created, seen time.Time) time.Time {
	a, b := created.Add(SessionMax), seen.Add(SessionIdle)
	if a.Before(b) {
		return a
	}
	return b
}

// SignIn checks the password and returns a new session ID (S-9). old is the ID
// the browser already had, which stops working.
func (s *Service) SignIn(ctx context.Context, addr, username, password, old string) (string, Session, error) {
	right, err := s.limited(addr, func() (bool, error) { return s.checkPassword(ctx, username, password) })
	if err != nil {
		return "", Session{}, err
	}
	if !right {
		s.Audit(ctx, "sign_in_failed", addr, "")
		return "", Session{}, ErrWrongCredentials
	}
	s.Audit(ctx, "sign_in", addr, "")
	return s.newSession(ctx, old)
}

func (s *Service) newSession(ctx context.Context, old string) (string, Session, error) {
	name, _, err := s.owner(ctx)
	if err != nil {
		return "", Session{}, err
	}
	id, now := randomSecret(), s.now()
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if old != "" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE hash = ?", hashOf(old)); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE created < ? OR seen < ?",
			now.Add(-SessionMax).UnixMilli(), now.Add(-SessionIdle).UnixMilli()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM sessions WHERE hash NOT IN (SELECT hash FROM sessions ORDER BY seen DESC LIMIT ?)",
			maxSessions-1); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO sessions (hash, created, seen, reauth) VALUES (?, ?, ?, ?)",
			hashOf(id), now.UnixMilli(), now.UnixMilli(), now.UnixMilli())
		return err
	})
	if err != nil {
		return "", Session{}, err
	}
	return id, Session{Hash: hashOf(id), Username: name, ExpiresAt: expiry(now, now), ReauthAt: now}, nil
}

// Session looks up a cookie value. ok is false if it is unknown or expired.
func (s *Service) Session(ctx context.Context, id string) (Session, bool, error) {
	var created, seen, reauth int64
	var name string
	h := hashOf(id)
	err := s.db.R.QueryRowContext(ctx,
		"SELECT created, seen, reauth, username FROM sessions, owner WHERE hash = ?", h).
		Scan(&created, &seen, &reauth, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, false, nil
	}
	if err != nil {
		return Session{}, false, err
	}
	now, c, last := s.now(), time.UnixMilli(created), time.UnixMilli(seen)
	if !now.Before(expiry(c, last)) {
		return Session{}, false, nil
	}
	if now.Sub(last) > time.Minute {
		last = now
		if _, err := s.db.W.ExecContext(ctx, "UPDATE sessions SET seen = ? WHERE hash = ?", now.UnixMilli(), h); err != nil {
			return Session{}, false, err
		}
	}
	return Session{Hash: h, Username: name, ExpiresAt: expiry(c, last), ReauthAt: time.UnixMilli(reauth)}, true, nil
}

// Fresh reports whether the password was entered recently enough (S-11).
func (s *Service) Fresh(sess Session) bool { return s.now().Sub(sess.ReauthAt) < ReauthWindow }

// Reauth records that the signed-in owner typed the password again.
func (s *Service) Reauth(ctx context.Context, addr string, sess Session, password string) (Session, error) {
	right, err := s.limited(addr, func() (bool, error) { return s.checkPassword(ctx, sess.Username, password) })
	if err != nil {
		return sess, err
	}
	if !right {
		s.Audit(ctx, "sign_in_failed", addr, "")
		return sess, ErrWrongCredentials
	}
	sess.ReauthAt = s.now()
	_, err = s.db.W.ExecContext(ctx, "UPDATE sessions SET reauth = ? WHERE hash = ?", sess.ReauthAt.UnixMilli(), sess.Hash)
	return sess, err
}

// SignOut ends one session.
func (s *Service) SignOut(ctx context.Context, addr string, sess Session) error {
	s.Audit(ctx, "sign_out", addr, "")
	_, err := s.db.W.ExecContext(ctx, "DELETE FROM sessions WHERE hash = ?", sess.Hash)
	return err
}

// ChangePassword ends every other session and, if asked, removes all devices.
func (s *Service) ChangePassword(ctx context.Context, addr string, sess Session, password string, removeDevices bool) error {
	if !ValidPassword(password) {
		return ErrInvalid
	}
	hash, err := s.hasher.hash(ctx, password)
	if err != nil {
		return err
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE owner SET password = ? WHERE id = 1", hash); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE hash <> ?", sess.Hash); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM device_codes")
		return err
	})
	if err != nil {
		return err
	}
	s.Audit(ctx, "password_changed", addr, "")
	if !removeDevices {
		return nil
	}
	devices, err := s.Devices(ctx)
	if err != nil {
		return err
	}
	for _, d := range devices {
		if err := s.RemoveDevice(ctx, addr, d.ID); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}

// ResetPassword is for the command line. It ends all web sessions.
func (s *Service) ResetPassword(ctx context.Context, password string) error {
	if !ValidPassword(password) {
		return ErrInvalid
	}
	hash, err := s.hasher.hash(ctx, password)
	if err != nil {
		return err
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE owner SET password = ? WHERE id = 1", hash)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM device_codes")
		return err
	})
	if err == nil {
		s.Audit(ctx, "password_reset", "local", "")
	}
	return err
}
