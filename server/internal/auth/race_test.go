package auth

import (
	"context"
	"testing"

	"babel/internal/store"
)

// Each case changes the password at the worst moment: after the old one has
// been accepted and before anything has been written for it.
func TestPasswordChangeBeatsRequestsInFlight(t *testing.T) {
	const old, next = "the old passphrase", "a brand new passphrase"
	ctx := context.Background()
	for name, attack := range map[string]func(*Service, string, Session) error{
		"sign in": func(s *Service, _ string, _ Session) error {
			_, _, err := s.SignIn(ctx, "a", "owner", old, "")
			return err
		},
		"connect with password": func(s *Service, _ string, _ Session) error {
			_, _, err := s.Connect(ctx, "a", "owner", old, "phone", "p", "1")
			return err
		},
		"connect with code": func(s *Service, code string, _ Session) error {
			_, _, err := s.Connect(ctx, "a", "owner", code, "phone", "p", "1")
			return err
		},
		"reauthenticate": func(s *Service, _ string, sess Session) error {
			_, err := s.Reauth(ctx, "a", sess, old)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			db, err := store.Open(ctx, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			s, err := New(ctx, db, nil)
			if err != nil {
				t.Fatal(err)
			}
			setup, err := s.SetupCode(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, owner, err := s.Setup(ctx, "o", setup, "owner", old)
			if err != nil {
				t.Fatal(err)
			}
			_, attacker, err := s.SignIn(ctx, "a", "owner", old, "")
			if err != nil {
				t.Fatal(err)
			}
			code, _, err := s.Code(ctx, "o", owner)
			if err != nil {
				t.Fatal(err)
			}
			s.checked = func() {
				s.checked = nil
				if err := s.ChangePassword(ctx, "o", owner, next, true); err != nil {
					t.Error(err)
				}
			}
			if err := attack(s, code, attacker); err != ErrWrongCredentials {
				t.Error("request survived the change:", err)
			}
			var sessions, devices int
			db.R.QueryRow("SELECT count(*) FROM sessions").Scan(&sessions)
			db.R.QueryRow("SELECT count(*) FROM devices WHERE removed IS NULL").Scan(&devices)
			if sessions != 1 || devices != 0 {
				t.Error("left over:", sessions, "sessions,", devices, "devices")
			}
			if _, _, err := s.Code(ctx, "a", attacker); err != ErrSessionEnded {
				t.Error("an ended session made a code:", err)
			}
		})
	}
}
