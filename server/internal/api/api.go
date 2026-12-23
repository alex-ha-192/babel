// Package api serves /api/v1. Every route is declared in one table with who may
// call it; nothing else reaches a handler (S-7).
package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"babel/internal/auth"
	"babel/internal/covers"
	"babel/internal/details"
	"babel/internal/epub"
	"babel/internal/library"
	"babel/internal/plain"
	"babel/internal/reading"
	"babel/internal/store"
)

// caller is a set of credential types.
type caller uint8

const (
	anon caller = 1 << iota
	web
	phone
	kobo
)

// Scopes from contract.md, "Who can call what".
const (
	public       = anon | web | phone | kobo
	libraryRead  = web | phone | kobo
	syncScope    = phone | kobo
	selfScope    = phone | kobo
	settings     = web | phone
	libraryWrite = web
	admin        = web
	export       = web | phone
)

var deviceScopes = map[string][]string{
	"phone": {"library:read", "sync", "self", "settings", "export"},
	"kobo":  {"library:read", "sync", "self"},
}

const (
	cookieName = "__Host-babel"
	prefix     = "/api/v1"
	maxJSON    = 1 << 20
	// Anyone can send to the public routes, so what they may send is tiny.
	maxPublicJSON = 8 << 10
	// Unfinished public requests from one address, and how long they get to
	// send their body, so one machine can't take every connection.
	maxPublicPerAddress = 8
	publicBodyTime      = 5 * time.Second
)

type principal struct {
	kind    caller
	session auth.Session
	device  auth.Device
}

type handler func(http.ResponseWriter, *http.Request, principal) error

type route struct {
	method, path string
	allow        caller
	serve        handler
}

// Server holds what the handlers need.
type Server struct {
	db   *store.DB
	auth *auth.Service
	lib  *library.Library
	find *details.Finder
	read *reading.Service

	mu        sync.Mutex
	uploading map[string]bool // one upload at a time per session
	public    map[string]int  // unfinished public requests by address
	freeBytes func() (uint64, error)
}

// Reading is the service behind sync, for housekeeping.
func (s *Server) Reading() *reading.Service { return s.read }

// New returns a server. free reports the space left where uploads and books are written.
func New(db *store.DB, a *auth.Service, lib *library.Library, find *details.Finder, free func() (uint64, error)) *Server {
	return &Server{db: db, auth: a, lib: lib, find: find, read: reading.New(db, lib, a.Now), freeBytes: free, uploading: map[string]bool{}, public: map[string]int{}}
}

func (s *Server) routes() []route {
	return []route{
		{"GET", "/healthz", public, s.healthz},
		{"GET", "/setup", public, s.getSetup},
		{"POST", "/setup", public, s.postSetup},
		{"POST", "/session", public, s.signIn},
		{"GET", "/session", admin, s.getSession},
		{"DELETE", "/session", admin, s.signOut},
		{"POST", "/session/reauth", admin, s.reauth},
		{"POST", "/password", admin, s.password},
		{"POST", "/device-codes", admin, s.deviceCode},
		{"GET", "/devices", admin, s.devices},
		{"POST", "/devices", public, s.connect},
		{"GET", "/devices/self", selfScope, s.self},
		{"DELETE", "/devices/self", selfScope, s.removeSelf},
		{"DELETE", "/devices/{id}", admin, s.removeDevice},
		{"GET", "/audit", admin, s.audit},
		{"GET", "/settings", settings, s.getSettings},
		{"PATCH", "/settings", settings, s.patchSettings},
		{"POST", "/opds-password", settings, s.opdsPassword},
		{"GET", "/books", libraryRead, s.listBooks},
		{"POST", "/books", libraryWrite, s.upload},
		{"GET", "/books/{id}", libraryRead, s.getBook},
		{"PATCH", "/books/{id}", libraryWrite, s.editBook},
		{"DELETE", "/books/{id}", libraryWrite, s.removeBook},
		{"GET", "/books/{id}/file", libraryRead, s.bookFile},
		{"GET", "/books/{id}/cover/{variant}", libraryRead, s.cover},
		{"PUT", "/books/{id}/cover", libraryWrite, s.putCover},
		{"GET", "/books/{id}/matches", libraryWrite, s.matches},
		{"POST", "/books/{id}/match", libraryWrite, s.useMatch},
		{"GET", "/match-covers/{match_id}", libraryWrite, s.matchCover},
		{"GET", "/export/{what}", export, s.exportFile},
		{"POST", "/sync", syncScope, s.sync},
	}
}

type apiError struct {
	status  int
	code    string
	message string
	wait    time.Duration
	bookID  string
}

func (e *apiError) Error() string { return e.code }

func fail(status int, code, message string) *apiError {
	return &apiError{status: status, code: code, message: message}
}

var (
	errBadRequest   = fail(400, "bad_request", "The request is not valid.")
	errUnauthorized = fail(401, "unauthorized", "Sign in first.")
	errForbidden    = fail(403, "forbidden", "This device is not allowed to do that.")
	errCrossOrigin  = fail(403, "cross_origin", "Requests from other sites are refused.")
	errReauth       = fail(403, "reauth_required", "Enter your password again.")
	errNotFound     = fail(404, "not_found", "Not found.")
	errTooLarge     = fail(413, "too_large", "Too large.")
	errInternal     = fail(500, "internal", "Something went wrong.")
)

func translate(err error) *apiError {
	var ae *apiError
	var tm auth.TooMany
	var refused *epub.Error
	var dup library.Duplicate
	switch {
	case errors.As(err, &refused):
		return fail(422, refused.Code, "The book was refused: "+refused.Reason+".")
	case errors.As(err, &dup):
		e := fail(409, "duplicate_book", "This book is already in the library.")
		e.bookID = dup.ID
		return e
	case errors.Is(err, reading.ErrExpired):
		return fail(409, "cursor_expired", "Sync again from the start.")
	case errors.Is(err, covers.ErrBadImage):
		return fail(422, "bad_image", "That is not a usable picture.")
	case errors.Is(err, library.ErrNotFound), errors.Is(err, details.ErrNoMatch):
		return errNotFound
	case errors.As(err, &ae):
		return ae
	case errors.As(err, &tm):
		e := fail(429, "too_many_attempts", "Too many attempts. Wait and try again.")
		e.wait = tm.Wait
		return e
	case errors.Is(err, auth.ErrBusy):
		e := fail(503, "busy", "The server is busy. Try again.")
		e.wait = 5 * time.Second
		return e
	case errors.Is(err, auth.ErrWrongCredentials):
		return fail(401, "wrong_credentials", "Wrong username or password.")
	case errors.Is(err, auth.ErrInvalidToken):
		return fail(401, "invalid_token", "Connect this device again.")
	case errors.Is(err, auth.ErrDeviceRemoved):
		return fail(401, "device_removed", "This device was removed. Connect it again.")
	case errors.Is(err, auth.ErrAlreadySetUp):
		return fail(409, "already_set_up", "Babel is already set up.")
	case errors.Is(err, auth.ErrWrongSetupCode):
		return fail(403, "wrong_setup_code", "Wrong setup code. It is in the server log.")
	case errors.Is(err, auth.ErrSessionEnded):
		return errUnauthorized
	case errors.Is(err, auth.ErrNotFound):
		return errNotFound
	case errors.Is(err, auth.ErrInvalid):
		return errBadRequest
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	w.Write(b)
	return nil
}

func writeError(w http.ResponseWriter, e *apiError) {
	// A refused request must not hold its connection while a body trickles in.
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Second))
	if e.wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(e.wait.Seconds()))))
	}
	body := map[string]string{"code": e.code, "message": e.message}
	if e.bookID != "" {
		body["book_id"] = e.bookID
	}
	writeJSON(w, e.status, map[string]any{"error": body})
}

// readJSON reads one JSON object, refusing unknown, repeated or wrongly cased
// fields (S-25).
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSON))
	if err != nil {
		var mb *http.MaxBytesError
		if errors.As(err, &mb) {
			return errTooLarge
		}
		return errBadRequest
	}
	if t := bytes.TrimLeft(b, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return errBadRequest
	}
	if err := json.Unmarshal(b, v, json.RejectUnknownMembers(true), jsontext.AllowInvalidUTF8(false)); err != nil {
		return errBadRequest
	}
	return nil
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// ClientAddress trusts X-Forwarded-For only from this machine, where the TLS
// proxy runs (S-26).
func ClientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remote, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if remote.Unmap().IsLoopback() {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			// The proxy appends, so only the last entry is its own.
			parts := strings.Split(values[len(values)-1], ",")
			if a, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
				return a.Unmap().String()
			}
		}
	}
	return remote.Unmap().String()
}

// authenticate applies one route's row of the table to the credentials sent.
// An Authorization header wins over a cookie, and each is only looked at on
// routes that accept that kind (S-10).
func (s *Server) authenticate(ctx context.Context, r *http.Request, allow caller) (principal, error) {
	if allow&anon != 0 {
		return principal{kind: anon}, nil
	}
	if h := r.Header.Get("Authorization"); h != "" {
		token, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			return principal{}, errUnauthorized
		}
		d, err := s.auth.Authenticate(ctx, token)
		if err != nil {
			return principal{}, err
		}
		p := principal{kind: kobo, device: d}
		if d.Kind == "phone" {
			p.kind = phone
		}
		if allow&p.kind == 0 {
			return principal{}, errForbidden
		}
		return p, nil
	}
	if allow&web != 0 {
		if c, err := r.Cookie(cookieName); err == nil {
			sess, ok, err := s.auth.Session(ctx, c.Value)
			if err != nil {
				return principal{}, err
			}
			if ok {
				return principal{kind: web, session: sess}, nil
			}
		}
	}
	return principal{}, errUnauthorized
}

// enterPublic takes one of an address's slots.
func (s *Server) enterPublic(addr string) (done func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.public[addr] >= maxPublicPerAddress {
		return nil, false
	}
	s.public[addr]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.public[addr]--; s.public[addr] == 0 {
			delete(s.public, addr)
		}
	}, true
}

func (s *Server) wrap(rt route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rt.allow&anon != 0 {
			done, ok := s.enterPublic(ClientAddress(r))
			if !ok {
				writeError(w, translate(auth.ErrBusy))
				return
			}
			defer done()
			http.NewResponseController(w).SetReadDeadline(time.Now().Add(publicBodyTime))
			r.Body = http.MaxBytesReader(w, r.Body, maxPublicJSON)
		}
		p, err := s.authenticate(r.Context(), r, rt.allow)
		if err == nil {
			err = rt.serve(w, r, p)
		}
		if err == nil {
			return
		}
		s.failed(w, rt, err)
	})
}

func (s *Server) failed(w http.ResponseWriter, rt route, err error) {
	e := translate(err)
	if e == nil {
		slog.Error("request failed", "route", rt.method+" "+rt.path, "error", plain.Cause(err))
		e = errInternal
	}
	writeError(w, e)
}

// Handler returns the API with cross-site protection. Mount it at /api/.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.routes() {
		mux.Handle(rt.method+" "+prefix+rt.path, s.wrap(rt))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { writeError(w, errNotFound) })
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { writeError(w, errCrossOrigin) }))
	return cop.Handler(mux)
}
