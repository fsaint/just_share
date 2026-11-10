package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// ticketTTL bounds how long a viewer page's asset URLs keep working.
const ticketTTL = 6 * time.Hour

// ticket signs (slug, version, expiry). Viewer pages put it on asset URLs so that
// loading the page's image/video/iframe does not consume extra views, and so the
// content host serves nothing that wasn't handed out by a viewer.
func (s *server) ticket(slug string, version int) string {
	exp := strconv.FormatInt(s.cfg.Now().Add(ticketTTL).Unix(), 36)
	return exp + "." + s.ticketMAC(slug, version, exp)
}

func (s *server) ticketMAC(slug string, version int, exp string) string {
	m := hmac.New(sha256.New, s.cfg.Secret)
	m.Write([]byte(slug + "|" + strconv.Itoa(version) + "|" + exp))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

func (s *server) validTicket(slug string, version int, t string) bool {
	exp, mac, ok := strings.Cut(t, ".")
	if !ok {
		return false
	}
	n, err := strconv.ParseInt(exp, 36, 64)
	if err != nil || s.cfg.Now().Unix() > n {
		return false
	}
	return hmac.Equal([]byte(mac), []byte(s.ticketMAC(slug, version, exp)))
}
