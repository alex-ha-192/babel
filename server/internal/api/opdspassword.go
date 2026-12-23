package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)

const opdsUser = "opds"

// opdsPassword makes a new 24 character password and keeps only its hash. A web
// session must have typed the account password recently (S-11).
func (s *Server) opdsPassword(w http.ResponseWriter, r *http.Request, p principal) error {
	if p.kind == web && !s.auth.Fresh(p.session) {
		return errReauth
	}
	password := strings.ToLower(rand.Text())[:24]
	sum := sha256.Sum256([]byte(password))
	if _, err := s.db.W.ExecContext(r.Context(), putSetting, "opds_password", hex.EncodeToString(sum[:])); err != nil {
		return err
	}
	s.auth.Audit(r.Context(), "opds_password_created", ClientAddress(r), p.device.Name)
	return writeJSON(w, 201, map[string]string{"url": "https://" + r.Host + "/opds", "username": opdsUser, "password": password})
}
