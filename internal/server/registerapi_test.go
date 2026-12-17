package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/magnusfroste/sluss/internal/auth"
)

// RegisterAPI alone is the data plane and nothing else: a program that mounts
// only it (Sluss-lite) serves no console page, no login and no landing page.
func TestRegisterAPIMountsNoConsole(t *testing.T) {
	mux := http.NewServeMux()
	RegisterAPI(mux, Config{KeyStore: auth.NewInMemoryKeyStore(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	h := Wrap(mux, slog.New(slog.NewTextHandler(io.Discard, nil)))

	cases := []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/healthz", http.StatusOK},
		{http.MethodGet, "/version", http.StatusOK},
		// The API is there, behind a key.
		{http.MethodPost, "/v1/chat/completions", http.StatusUnauthorized},
		{http.MethodPost, "/v1/messages", http.StatusUnauthorized},
		// The console is not.
		{http.MethodGet, "/", http.StatusNotFound},
		{http.MethodGet, "/router/login", http.StatusNotFound},
		{http.MethodGet, "/router/dashboard", http.StatusNotFound},
		{http.MethodGet, "/router/keys", http.StatusNotFound},
		{http.MethodGet, "/manual", http.StatusNotFound},
		{http.MethodGet, "/chat", http.StatusNotFound},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.want {
			t.Errorf("%s %s = %d, want %d", c.method, c.path, rec.Code, c.want)
		}
	}
}

// New still serves both halves.
func TestNewMountsAPIAndConsole(t *testing.T) {
	h := New(Config{KeyStore: auth.NewInMemoryKeyStore(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	for path, want := range map[string]int{"/healthz": http.StatusOK, "/": http.StatusOK} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
}
