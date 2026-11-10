package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/fsaint/justshare/internal/store"
)

type ctxKey int

const tokenKey ctxKey = 0

// auth requires a bearer token with scope. OPTIONS passes through (tus discovery).
func (s *server) auth(scope string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		ip := clientIP(r, s.cfg.TrustCF)
		if s.authLim != nil && s.authLim.blocked(ip) {
			tooMany(w, time.Minute)
			return
		}
		pt, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || pt == "" {
			writeErr(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		tok, err := s.st.TokenByPlaintext(r.Context(), pt)
		if errors.Is(err, store.ErrNotFound) {
			if s.authLim != nil {
				s.authLim.allow(ip) // charge the failure
			}
			writeErr(w, http.StatusUnauthorized, "invalid token")
			return
		} else if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !slices.Contains(tok.Scopes, scope) {
			writeErr(w, http.StatusForbidden, "token lacks scope "+scope)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tokenKey, tok)))
	})
}

func (s *server) authF(scope string, f http.HandlerFunc) http.Handler { return s.auth(scope, f) }

func tokenFrom(r *http.Request) store.Token { return r.Context().Value(tokenKey).(store.Token) }
