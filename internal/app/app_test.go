package app_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"shortener/internal/app"
)

func testApp(t *testing.T) http.Handler {
	t.Helper()
	handler, err := app.New("http://localhost:8080", [32]byte{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func request(handler http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil {
		req.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

func requireStatus(t *testing.T, response *httptest.ResponseRecorder, expected int) {
	t.Helper()
	if response.Code != expected {
		t.Fatalf("status %d, want %d; body %q", response.Code, expected, response.Body.String())
	}
}

func sessionCookie(t *testing.T, response *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "user_id" {
			return cookie
		}
	}
	t.Fatal("response does not contain a session cookie")
	return nil
}

func shortURL(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	parsed, err := url.Parse(body.Result)
	if err != nil || parsed.Host != "localhost:8080" || len(parsed.Path) < 2 {
		t.Fatalf("invalid result %q", body.Result)
	}
	return body.Result
}

func TestShortenRedirectAndUnknownID(t *testing.T) {
	handler := testApp(t)
	const original = "https://example.com/guide?q=hello#start"
	response := request(handler, http.MethodPost, "/api/shorten", `{"url":"`+original+`"}`, nil)
	requireStatus(t, response, http.StatusCreated)
	if cookie := sessionCookie(t, response); !cookie.HttpOnly || cookie.Path != "/" {
		t.Fatalf("unexpected cookie flags: %#v", cookie)
	}
	short := shortURL(t, response)
	redirect := request(handler, http.MethodGet, short, "", nil)
	requireStatus(t, redirect, http.StatusTemporaryRedirect)
	if got := redirect.Header().Get("Location"); got != original {
		t.Fatalf("Location %q, want %q", got, original)
	}
	requireStatus(t, request(handler, http.MethodGet, "/nonexistent", "", nil), http.StatusNotFound)
}

func TestInvalidInput(t *testing.T) {
	handler := testApp(t)
	for _, body := range []string{
		`{}`, `null`, `{"url":42}`, `{"url":"relative/path"}`, `{"url":"mailto:x@example.com"}`,
		`{"url":"https://example.com/"} {"url":"https://example.net/"}`, `{"url":`,
	} {
		t.Run(body, func(t *testing.T) {
			response := request(handler, http.MethodPost, "/api/shorten", body, nil)
			requireStatus(t, response, http.StatusBadRequest)
		})
	}
}

func TestListOnlyOwnerLinks(t *testing.T) {
	handler := testApp(t)
	first := request(handler, http.MethodPost, "/api/shorten", `{"url":"https://example.com/first"}`, nil)
	second := request(handler, http.MethodPost, "/api/shorten", `{"url":"https://example.com/second"}`, nil)
	requireStatus(t, first, http.StatusCreated)
	requireStatus(t, second, http.StatusCreated)
	firstID := sessionCookie(t, first)
	secondID := sessionCookie(t, second)
	if firstID.Value == secondID.Value {
		t.Fatal("different users received the same cookie")
	}

	list := request(handler, http.MethodGet, "/api/user/urls", "", firstID)
	requireStatus(t, list, http.StatusOK)
	var urls []map[string]string
	if err := json.Unmarshal(list.Body.Bytes(), &urls); err != nil {
		t.Fatal(err)
	}
	if len(urls) != 1 || urls[0]["original_url"] != "https://example.com/first" ||
		urls[0]["short_url"] != shortURL(t, first) {
		t.Fatalf("first user got %+v", urls)
	}
}

func TestEmptyListAndCookieErrors(t *testing.T) {
	handler := testApp(t)
	empty := request(handler, http.MethodGet, "/api/user/urls", "", nil)
	requireStatus(t, empty, http.StatusNoContent)
	if empty.Body.Len() != 0 {
		t.Fatal("204 response has a body")
	}
	cookie := sessionCookie(t, empty)
	bad := *cookie
	id, signature, found := strings.Cut(cookie.Value, ".")
	if !found || len(signature) == 0 {
		t.Fatalf("unexpected cookie value %q", cookie.Value)
	}
	replacement := "A"
	if signature[0] == 'A' {
		replacement = "B"
	}
	bad.Value = id + "." + replacement + signature[1:]
	tampered := request(handler, http.MethodGet, "/api/user/urls", "", &bad)
	requireStatus(t, tampered, http.StatusNoContent)
	if sessionCookie(t, tampered).Value == cookie.Value {
		t.Fatal("tampered cookie restored the original session")
	}

	for _, malformed := range []string{"", "nonsense", ".signature", "id."} {
		reqCookie := &http.Cookie{Name: "user_id", Value: malformed}
		requireStatus(t, request(handler, http.MethodGet, "/api/user/urls", "", reqCookie), http.StatusUnauthorized)
	}
}

func TestConcurrentShortening(t *testing.T) {
	handler := testApp(t)
	cookie := sessionCookie(t, request(handler, http.MethodGet, "/api/user/urls", "", nil))
	const requests = 12
	results := make(chan *httptest.ResponseRecorder, requests)
	var group sync.WaitGroup
	for range requests {
		group.Add(1)
		go func() {
			defer group.Done()
			results <- request(handler, http.MethodPost, "/api/shorten", `{"url":"https://example.com/"}`, cookie)
		}()
	}
	group.Wait()
	close(results)

	ids := make(map[string]bool)
	for response := range results {
		requireStatus(t, response, http.StatusCreated)
		short := shortURL(t, response)
		if ids[short] {
			t.Fatalf("duplicate short URL %s", short)
		}
		ids[short] = true
	}
	list := request(handler, http.MethodGet, "/api/user/urls", "", cookie)
	requireStatus(t, list, http.StatusOK)
	var urls []map[string]string
	if err := json.Unmarshal(list.Body.Bytes(), &urls); err != nil || len(urls) != requests {
		t.Fatalf("list has %d entries, want %d; decode error %v", len(urls), requests, err)
	}
}
