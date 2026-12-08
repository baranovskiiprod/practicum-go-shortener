package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
)

const cookieName = "user_id"

func (s *service) signature(userID string) []byte {
	mac := hmac.New(sha256.New, s.secret[:])
	_, _ = mac.Write([]byte(userID))
	return mac.Sum(nil)
}

func (s *service) authenticate(w http.ResponseWriter, r *http.Request, requireID bool) (string, bool) {
	cookie, err := r.Cookie(cookieName)
	if err == nil {
		userID, signature, hasSeparator := strings.Cut(cookie.Value, ".")
		malformed := !hasSeparator || userID == "" || signature == "" || strings.Contains(signature, ".")
		if malformed && requireID {
			http.Error(w, "user cookie has no valid identifier", http.StatusUnauthorized)
			return "", false
		}
		decoded, decodeErr := base64.RawURLEncoding.DecodeString(signature)
		if !malformed && decodeErr == nil && hmac.Equal(decoded, s.signature(userID)) {
			return userID, true
		}
	} else if !errors.Is(err, http.ErrNoCookie) {
		http.Error(w, "could not read user cookie", http.StatusBadRequest)
		return "", false
	}

	userID, err := randomID(16)
	if err != nil {
		http.Error(w, "could not create user session", http.StatusInternalServerError)
		return "", false
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    userID + "." + base64.RawURLEncoding.EncodeToString(s.signature(userID)),
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
	})
	return userID, true
}
