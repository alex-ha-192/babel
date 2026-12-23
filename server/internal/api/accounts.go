package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"babel/internal/auth"
)

func (s *Server) healthz(w http.ResponseWriter, r *http.Request, _ principal) error {
	return writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *Server) getSetup(w http.ResponseWriter, r *http.Request, _ principal) error {
	need, err := s.auth.NeedsSetup(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]bool{"needs_setup": need})
}

type sessionJSON struct {
	Username string `json:"username"`
	Expires  string `json:"expires_at"`
	Reauth   string `json:"reauthenticated_at"`
}

func sessionBody(s auth.Session) sessionJSON {
	return sessionJSON{s.Username, stamp(s.ExpiresAt), stamp(s.ReauthAt)}
}

func setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func oldSession(r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil {
		return c.Value
	}
	return ""
}

func (s *Server) postSetup(w http.ResponseWriter, r *http.Request, _ principal) error {
	var in struct {
		SetupCode string `json:"setup_code"`
		Username  string `json:"username"`
		Password  string `json:"password"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	id, sess, err := s.auth.Setup(r.Context(), ClientAddress(r), in.SetupCode, in.Username, in.Password)
	if err != nil {
		return err
	}
	setCookie(w, id, int(auth.SessionMax.Seconds()))
	return writeJSON(w, 201, sessionBody(sess))
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, _ principal) error {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Username == "" || in.Password == "" {
		return errBadRequest
	}
	id, sess, err := s.auth.SignIn(r.Context(), ClientAddress(r), in.Username, in.Password, oldSession(r))
	if err != nil {
		return err
	}
	setCookie(w, id, int(auth.SessionMax.Seconds()))
	return writeJSON(w, 201, sessionBody(sess))
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request, p principal) error {
	return writeJSON(w, 200, sessionBody(p.session))
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request, p principal) error {
	if err := s.auth.SignOut(r.Context(), ClientAddress(r), p.session); err != nil {
		return err
	}
	setCookie(w, "", -1)
	w.WriteHeader(204)
	return nil
}

func (s *Server) reauth(w http.ResponseWriter, r *http.Request, p principal) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	sess, err := s.auth.Reauth(r.Context(), ClientAddress(r), p.session, in.Password)
	if err != nil {
		return err
	}
	return writeJSON(w, 200, sessionBody(sess))
}

func (s *Server) password(w http.ResponseWriter, r *http.Request, p principal) error {
	if !s.auth.Fresh(p.session) {
		return errReauth
	}
	var in struct {
		NewPassword   string `json:"new_password"`
		RemoveDevices bool   `json:"remove_devices"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := s.auth.ChangePassword(r.Context(), ClientAddress(r), p.session, in.NewPassword, in.RemoveDevices); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) deviceCode(w http.ResponseWriter, r *http.Request, p principal) error {
	if !s.auth.Fresh(p.session) {
		return errReauth
	}
	code, expires, err := s.auth.Code(r.Context(), ClientAddress(r), p.session)
	if err != nil {
		return err
	}
	return writeJSON(w, 201, map[string]string{"code": code, "expires_at": stamp(expires)})
}

type deviceJSON struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	ClientVersion string   `json:"client_version"`
	CreatedAt     string   `json:"created_at"`
	LastSeenAt    string   `json:"last_seen_at"`
	Scopes        []string `json:"scopes"`
}

func deviceBody(d auth.Device) deviceJSON {
	return deviceJSON{d.ID, d.Kind, d.Name, d.ClientVersion, stamp(d.CreatedAt), stamp(d.LastSeenAt), deviceScopes[d.Kind]}
}

func (s *Server) devices(w http.ResponseWriter, r *http.Request, _ principal) error {
	list, err := s.auth.Devices(r.Context())
	if err != nil {
		return err
	}
	out := make([]deviceJSON, len(list))
	for i, d := range list {
		out[i] = deviceBody(d)
	}
	return writeJSON(w, 200, map[string]any{"devices": out})
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request, _ principal) error {
	var in struct {
		Username      string `json:"username"`
		Secret        string `json:"secret"`
		Kind          string `json:"kind"`
		Name          string `json:"name"`
		ClientVersion string `json:"client_version"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Username == "" || in.Secret == "" {
		return errBadRequest
	}
	d, token, err := s.auth.Connect(r.Context(), ClientAddress(r), in.Username, in.Secret, in.Kind, in.Name, in.ClientVersion)
	if err != nil {
		return err
	}
	return writeJSON(w, 201, map[string]any{"device": deviceBody(d), "token": token})
}

func (s *Server) self(w http.ResponseWriter, r *http.Request, p principal) error {
	return writeJSON(w, 200, deviceBody(p.device))
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request, id string) error {
	if err := s.auth.RemoveDevice(r.Context(), ClientAddress(r), id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) removeSelf(w http.ResponseWriter, r *http.Request, p principal) error {
	return s.remove(w, r, p.device.ID)
}

func (s *Server) removeDevice(w http.ResponseWriter, r *http.Request, _ principal) error {
	return s.remove(w, r, r.PathValue("id"))
}

func (s *Server) audit(w http.ResponseWriter, r *http.Request, _ principal) error {
	list, err := s.auth.Entries(r.Context(), 200)
	if err != nil {
		return err
	}
	type entry struct {
		At      string `json:"at"`
		Event   string `json:"event"`
		Address string `json:"address,omitempty"`
		Device  string `json:"device_name,omitempty"`
	}
	out := make([]entry, len(list))
	for i, e := range list {
		out[i] = entry{stamp(e.At), e.Event, e.Address, e.DeviceName}
	}
	return writeJSON(w, 200, map[string]any{"entries": out})
}

// Settings are the two switches.
type Settings struct {
	OPDS         bool `json:"opds"`
	KOReaderSync bool `json:"koreader_sync"`
}

// ReadSettings returns the switches, with their defaults.
func (s *Server) ReadSettings(ctx context.Context) (Settings, error) {
	out := Settings{KOReaderSync: true}
	var err error
	if v, e := s.setting(ctx, "opds"); e == nil {
		out.OPDS = v == "1"
	} else {
		err = e
	}
	if v, e := s.setting(ctx, "koreader_sync"); e == nil {
		out.KOReaderSync = v != "0"
	} else {
		err = e
	}
	return out, err
}

func (s *Server) setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.R.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

const putSetting = "INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value"

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request, _ principal) error {
	out, err := s.ReadSettings(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, 200, out)
}

func (s *Server) patchSettings(w http.ResponseWriter, r *http.Request, p principal) error {
	var in struct {
		OPDS         *bool `json:"opds"`
		KOReaderSync *bool `json:"koreader_sync"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	for key, v := range map[string]*bool{"opds": in.OPDS, "koreader_sync": in.KOReaderSync} {
		if v == nil {
			continue
		}
		value := "0"
		if *v {
			value = "1"
		}
		if _, err := s.db.W.ExecContext(r.Context(), putSetting, key, value); err != nil {
			return err
		}
	}
	s.auth.Audit(r.Context(), "settings_changed", ClientAddress(r), p.device.Name)
	return s.getSettings(w, r, p)
}
