// Package auth holds the owner account, web sessions, devices, one-time codes
// and the audit log.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"babel/internal/store"
)

const (
	codeAlphabet = "ABCDEFGHJKMNPQRSTVWXYZ23456789"
	codeLen      = 10
	codeLife     = 10 * time.Minute

	SessionIdle   = 7 * 24 * time.Hour
	SessionMax    = 30 * 24 * time.Hour
	ReauthWindow  = 15 * time.Minute
	DeviceIdleMax = 180 * 24 * time.Hour
	TokenPrefix   = "bbl_"

	maxSessions = 50
	maxDevices  = 50
	maxAudit    = 5000
)

var (
	ErrWrongCredentials = errors.New("wrong credentials")
	ErrAlreadySetUp     = errors.New("already set up")
	ErrWrongSetupCode   = errors.New("wrong setup code")
	ErrInvalidToken     = errors.New("invalid token")
	ErrDeviceRemoved    = errors.New("device removed")
	ErrNotFound         = errors.New("not found")
	ErrSessionEnded     = errors.New("session ended")
	ErrInvalid          = errors.New("invalid value")
)

// TooMany is returned while an address has to wait.
type TooMany struct{ Wait time.Duration }

func (TooMany) Error() string { return "too many attempts" }

// Service is safe for concurrent use.
type Service struct {
	db      *store.DB
	now     func() time.Time
	hasher  *hasher
	limiter *limiter
	dummy   string // hash checked when there is no account yet

	mu        sync.Mutex
	setupCode string
	// watchers cancel a device's open requests when it is removed (S-8).
	watchers map[string]map[*context.CancelFunc]struct{}

	// checked, set by tests, runs after a secret has been accepted and before
	// anything is written for it.
	checked func()
}

// New prepares the service. now may be nil.
func New(ctx context.Context, db *store.DB, now func() time.Time) (*Service, error) {
	if now == nil {
		now = time.Now
	}
	s := &Service{db: db, now: now, hasher: newHasher(), limiter: newLimiter(now),
		watchers: map[string]map[*context.CancelFunc]struct{}{}}
	var err error
	if s.dummy, err = s.hasher.hash(ctx, rand.Text()); err != nil {
		return nil, err
	}
	return s, nil
}

func hashOf(secret string) []byte {
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

func randomSecret() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// NewID returns a random UUID.
func NewID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func newCode() string {
	out := make([]byte, 0, codeLen+1)
	b := make([]byte, 1)
	for len(out) < codeLen+1 {
		if len(out) == codeLen/2 {
			out = append(out, '-')
		}
		rand.Read(b)
		// Reject values that would favour the start of the alphabet.
		if int(b[0]) < 256-256%len(codeAlphabet) {
			out = append(out, codeAlphabet[int(b[0])%len(codeAlphabet)])
		}
	}
	return string(out)
}

// normalCode returns s without dash and in capitals if it looks like a code.
func normalCode(s string) (string, bool) {
	if len(s) == codeLen+1 && s[codeLen/2] == '-' {
		s = s[:codeLen/2] + s[codeLen/2+1:]
	}
	if len(s) != codeLen {
		return "", false
	}
	s = strings.ToUpper(s)
	for _, r := range s {
		if !strings.ContainsRune(codeAlphabet, r) {
			return "", false
		}
	}
	return s, true
}

// NeedsSetup reports whether there is no owner yet.
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, "SELECT count(*) FROM owner").Scan(&n)
	return n == 0, err
}

// SetupCode makes the code that first run asks for. It returns "" when the
// account already exists.
func (s *Service) SetupCode(ctx context.Context) (string, error) {
	need, err := s.NeedsSetup(ctx)
	if err != nil || !need {
		return "", err
	}
	code := newCode()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setupCode, _ = normalCode(code)
	return code, nil
}

// limited runs check under the sign-in limiter. check reports whether the
// secret was right.
func (s *Service) limited(addr string, check func() (bool, error)) (bool, error) {
	wait, ok := s.limiter.begin(addr)
	if !ok {
		return false, TooMany{wait}
	}
	o := abandoned
	defer func() { s.limiter.end(addr, o) }()
	right, err := check()
	switch {
	case err != nil:
		return false, err
	case right:
		o = succeeded
	default:
		o = failed
	}
	return right, nil
}

// Now is the service's clock.
func (s *Service) Now() time.Time { return s.now() }

// Limited is the same limiter for secrets checked outside this package.
func (s *Service) Limited(addr string, check func() bool) (bool, error) {
	return s.limited(addr, func() (bool, error) { return check(), nil })
}

// Setup creates the owner (S-5).
func (s *Service) Setup(ctx context.Context, addr, code, username, password string) (string, Session, error) {
	need, err := s.NeedsSetup(ctx)
	if err != nil {
		return "", Session{}, err
	}
	if !need {
		return "", Session{}, ErrAlreadySetUp
	}
	if !ValidName(username) || !ValidPassword(password) {
		return "", Session{}, ErrInvalid
	}
	right, err := s.limited(addr, func() (bool, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		given, ok := normalCode(code)
		return ok && s.setupCode != "" && subtle.ConstantTimeCompare([]byte(given), []byte(s.setupCode)) == 1, nil
	})
	if err != nil {
		return "", Session{}, err
	}
	if !right {
		s.Audit(ctx, "setup_failed", addr, "")
		return "", Session{}, ErrWrongSetupCode
	}
	hash, err := s.hasher.hash(ctx, password)
	if err != nil {
		return "", Session{}, err
	}
	res, err := s.db.W.ExecContext(ctx,
		"INSERT OR IGNORE INTO owner (id, username, password) VALUES (1, ?, ?)", username, hash)
	if err != nil {
		return "", Session{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", Session{}, ErrAlreadySetUp
	}
	s.mu.Lock()
	s.setupCode = ""
	s.mu.Unlock()
	s.Audit(ctx, "setup", addr, "")
	return s.newSession(ctx, "", 1)
}

type account struct {
	name, hash string
	version    int64
}

func (s *Service) owner(ctx context.Context) (account, error) {
	var a account
	err := s.db.R.QueryRowContext(ctx, "SELECT username, password, version FROM owner WHERE id = 1").Scan(&a.name, &a.hash, &a.version)
	if errors.Is(err, sql.ErrNoRows) {
		return account{}, nil
	}
	return a, err
}

// unchanged fails if the password has changed since version was read. Call it
// inside the transaction that writes what the password unlocked.
func unchanged(ctx context.Context, tx *sql.Tx, version int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM owner WHERE version = ?", version).Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		return ErrWrongCredentials
	}
	return nil
}

func (s *Service) afterCheck() {
	if s.checked != nil {
		s.checked()
	}
}

// checkPassword takes the same time whether or not the username exists (S-3).
// It returns the password version that was checked.
func (s *Service) checkPassword(ctx context.Context, username, password string) (bool, int64, error) {
	o, err := s.owner(ctx)
	if err != nil {
		return false, 0, err
	}
	known, hash := o.hash != "", o.hash
	if !known {
		hash = s.dummy
	}
	if len(password) > 4*MaxPassword {
		password = ""
	}
	ok, err := s.hasher.verify(ctx, hash, password)
	return ok && known && subtle.ConstantTimeCompare(hashOf(o.name), hashOf(username)) == 1, o.version, err
}
