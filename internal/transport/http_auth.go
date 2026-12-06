package transport

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

func requireBearerToken(w http.ResponseWriter, r *http.Request, token string) bool {
	if token == "" {
		http.Error(w, "billing HTTP access is not configured", http.StatusServiceUnavailable)
		return false
	}
	scheme, provided, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || provided == "" ||
		subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}
