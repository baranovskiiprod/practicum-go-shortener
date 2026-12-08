package app

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const maxRequestBody = 64 << 10

type userURL struct {
	ShortURL    string `json:"short_url"`
	OriginalURL string `json:"original_url"`
}

type service struct {
	base    string
	secure  bool
	secret  [32]byte
	mu      sync.RWMutex
	targets map[string]string
	users   map[string][]userURL
}

// New registers handlers for the in-memory service.
func New(baseURL string, secret [32]byte) (http.Handler, error) {
	base, err := url.Parse(baseURL)
	if err != nil || !isHTTPURL(base) || base.User != nil || base.RawQuery != "" ||
		base.ForceQuery || base.Fragment != "" || (base.Path != "" && base.Path != "/") {
		return nil, errors.New("base URL must be an HTTP(S) origin")
	}

	s := &service{
		base:    strings.TrimSuffix(base.String(), "/"),
		secure:  base.Scheme == "https",
		secret:  secret,
		targets: make(map[string]string),
		users:   make(map[string][]userURL),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/shorten", s.shorten)
	mux.HandleFunc("GET /api/user/urls", s.list)
	mux.HandleFunc("GET /{id}", s.redirect)
	return mux, nil
}

func isHTTPURL(target *url.URL) bool {
	return target != nil && (target.Scheme == "http" || target.Scheme == "https") &&
		target.Hostname() != ""
}

func randomID(size int) (string, error) {
	bytes := make([]byte, size)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func (s *service) put(userID, original string) (string, error) {
	for {
		id, err := randomID(6)
		if err != nil {
			return "", err
		}
		shortURL := s.base + "/" + id
		s.mu.Lock()
		if _, exists := s.targets[id]; !exists {
			s.targets[id] = original
			s.users[userID] = append(s.users[userID], userURL{shortURL, original})
			s.mu.Unlock()
			return shortURL, nil
		}
		s.mu.Unlock()
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		http.Error(w, "could not encode response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func (s *service) shorten(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL string `json:"url"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "expected a JSON object with an HTTP(S) URL", http.StatusBadRequest)
		return
	}
	original := strings.TrimSpace(input.URL)
	target, err := url.Parse(original)
	if err != nil || !isHTTPURL(target) {
		http.Error(w, "invalid target URL", http.StatusBadRequest)
		return
	}
	userID, ok := s.authenticate(w, r, false)
	if !ok {
		return
	}
	shortURL, err := s.put(userID, original)
	if err != nil {
		http.Error(w, "could not create short URL", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Result string `json:"result"`
	}{shortURL})
}

func (s *service) redirect(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	target, found := s.targets[r.PathValue("id")]
	s.mu.RUnlock()
	if !found {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, target, http.StatusTemporaryRedirect)
}

func (s *service) list(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	s.mu.RLock()
	urls := append([]userURL(nil), s.users[userID]...)
	s.mu.RUnlock()
	if len(urls) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, urls)
}
