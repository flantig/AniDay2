package intapi

import (
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"

	"github.com/flantig/AniDay2/submitapi"
)

// requireSecret gates internal GET handlers behind constant-time verification
// of HeaderInternalSecret. Fails closed with 401 when secret or header is empty.
func requireSecret(secret []byte, logger *log.Logger, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !verifyInternalSecret(secret, r.Header.Get(submitapi.HeaderInternalSecret)) {
			if logger != nil {
				logger.Printf("intapi: unauthorized %s %s", r.Method, r.URL.Path)
			}
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		next(w, r)
	})
}

func verifyInternalSecret(secret []byte, headerVal string) bool {
	if len(secret) == 0 || headerVal == "" {
		return false
	}

	return subtle.ConstantTimeCompare(secret, []byte(headerVal)) == 1
}

func writeJSON(w http.ResponseWriter, logger *log.Logger, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil && logger != nil {
		logger.Printf("intapi: encode json failed: %v", err)
	}
}
