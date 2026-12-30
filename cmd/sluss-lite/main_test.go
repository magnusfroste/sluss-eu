package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/magnusfroste/sluss/internal/history"
	"github.com/magnusfroste/sluss/internal/lite"
	"github.com/magnusfroste/sluss/internal/providercfg"
)

const testAdminKey = "test-admin-key-0123456789"

// upstream is a fake OpenAI-compatible provider that records the model each
// request asked for.
type upstream struct {
	mu     sync.Mutex
	models []string
	auth   []string
}

func (u *upstream) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		u.mu.Lock()
		u.models = append(u.models, req.Model)
		u.auth = append(u.auth, r.Header.Get("Authorization"))
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c1","object":"chat.completion","created":1,"model":"`+req.Model+`",
			"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"m1"},{"id":"auto"},{"id":"org/m2"}]}`)
	})
	return mux
}

func (u *upstream) last() (model, auth string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.models) == 0 {
		return "", ""
	}
	return u.models[len(u.models)-1], u.auth[len(u.auth)-1]
}

// newTestLite starts Sluss-lite on a fresh data dir with one provider ("fake",
// keyed by FAKE_API_KEY) and its models m1 and auto in the roster.
func newTestLite(t *testing.T) (http.Handler, *upstream) {
	t.Helper()
	up := &upstream{}
	srv := httptest.NewServer(up.handler())
	t.Cleanup(srv.Close)
	t.Setenv("FAKE_API_KEY", "upstream-secret")
	t.Setenv("ROUTER_POLICY_PATH", "")

	hs, err := history.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hs.Close() })
	if err := hs.UpsertRosterProvider(providercfg.Provider{ID: "fake", Name: "fake", BaseURL: srv.URL + "/v1", KeyEnv: "FAKE_API_KEY"}); err != nil {
		t.Fatal(err)
	}
	for _, pm := range []string{"m1", "auto"} {
		m := providercfg.Model{ID: lite.ModelID("fake", pm), ProviderID: "fake", ProviderModelID: pm, Tier: "balanced", Enabled: true}
		if err := hs.UpsertRosterModel(m); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h, err := newHandler(ctx, hs, testAdminKey, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return h, up
}

func do(h http.Handler, method, path, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func chat(model string) string {
	return `{"model":"` + model + `","messages":[{"role":"user","content":"Say hello"}]}`
}

// The admin key alone is enough to run the API: no user, no session, no OIDC.
func TestAPIWorksWithOnlyTheAdminKey(t *testing.T) {
	h, up := newTestLite(t)
	if rec := do(h, "GET", "/healthz", "", ""); rec.Code != 200 {
		t.Fatalf("healthz = %d", rec.Code)
	}
	if rec := do(h, "POST", "/v1/chat/completions", "", chat("fake-m1")); rec.Code != 401 {
		t.Fatalf("chat without a key = %d, want 401", rec.Code)
	}
	rec := do(h, "POST", "/v1/chat/completions", testAdminKey, chat("fake-m1"))
	if rec.Code != 200 {
		t.Fatalf("chat with the admin key = %d: %s", rec.Code, rec.Body)
	}
	if _, auth := up.last(); auth != "Bearer upstream-secret" {
		t.Errorf("the provider's key from the environment was not sent")
	}
	if rec := do(h, "GET", "/v1/models", testAdminKey, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "fake-m1") {
		t.Errorf("models = %d %s", rec.Code, rec.Body)
	}
}

// The default policy honours an explicit model: the request reaches that
// model at its provider, by either name an agent may use.
func TestDefaultPolicyPassesAnExplicitModelThrough(t *testing.T) {
	h, up := newTestLite(t)
	for model, want := range map[string]string{"fake-m1": "m1", "m1": "m1", "fake-auto": "auto"} {
		rec := do(h, "POST", "/v1/chat/completions", testAdminKey, chat(model))
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", model, rec.Code, rec.Body)
		}
		if got, _ := up.last(); got != want {
			t.Errorf("%s reached the provider as %q, want %q", model, got, want)
		}
		if rm := rec.Header().Get("x-router-route-reason"); strings.Contains(rm, "blocked") {
			t.Errorf("%s: route reason %q", model, rm)
		}
	}
	// A bare "auto" is Sluss's own routing, not the provider's model of that
	// name; it still lands on one of the roster's models.
	if rec := do(h, "POST", "/v1/chat/completions", testAdminKey, chat("auto")); rec.Code != 200 {
		t.Fatalf("auto: %d %s", rec.Code, rec.Body)
	}
}

// None of the console is there: no landing page, sign-in, dashboard, policy
// or compliance pages, audit, manual, chat or MCP, with or without the key.
func TestConsoleRoutesAreAbsent(t *testing.T) {
	h, _ := newTestLite(t)
	for _, p := range []string{
		"/router/login", "/router/dashboard", "/router/policy", "/router/audit", "/router/compliance",
		"/router/models", "/router/providers", "/router/keys", "/manual", "/connect", "/chat", "/mcp", "/metrics",
	} {
		if rec := do(h, "GET", p, testAdminKey, ""); rec.Code != 404 {
			t.Errorf("GET %s = %d, want 404", p, rec.Code)
		}
	}
}

// A host mints a guest key over the API with the admin key; the guest key
// calls models and nothing else.
func TestGuestKeyMintedOverTheAPI(t *testing.T) {
	h, _ := newTestLite(t)
	rec := do(h, "POST", "/router/keys/mint", testAdminKey, `{"tenant_id":"magnus"}`)
	if rec.Code != 201 {
		t.Fatalf("mint = %d %s", rec.Code, rec.Body)
	}
	var minted struct {
		KeyID  string   `json:"key_id"`
		Key    string   `json:"key"`
		Role   string   `json:"role"`
		Scopes []string `json:"scopes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &minted)
	if minted.Role != "user" || len(minted.Scopes) != 1 || minted.Scopes[0] != "chat:completions" {
		t.Errorf("a guest key must be a user key for models only, got role %q scopes %v", minted.Role, minted.Scopes)
	}
	if rec := do(h, "POST", "/v1/chat/completions", minted.Key, chat("fake-m1")); rec.Code != 200 {
		t.Fatalf("guest chat = %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{"/models", "/providers", "/keys", "/usage", "/health", "/router/keys/data"} {
		if rec := do(h, "GET", p, minted.Key, ""); rec.Code != 401 {
			t.Errorf("guest key on %s = %d, want 401", p, rec.Code)
		}
	}
	if rec := do(h, "POST", "/router/keys/mint", minted.Key, `{"tenant_id":"x"}`); rec.Code != 401 {
		t.Errorf("a guest key minted a key: %d", rec.Code)
	}
	if rec := do(h, "DELETE", "/router/keys/"+minted.KeyID, testAdminKey, ""); rec.Code != 200 && rec.Code != 204 {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/v1/chat/completions", minted.Key, chat("fake-m1")); rec.Code != 401 {
		t.Errorf("a revoked key still works: %d", rec.Code)
	}
}

// The four pages open with the admin key (a browser sends it as the Basic
// password), and a change from another site is refused.
func TestPagesBehindTheAdminKey(t *testing.T) {
	h, _ := newTestLite(t)
	for _, p := range []string{"/models", "/providers", "/keys", "/usage", "/providers/served?provider=fake"} {
		req := httptest.NewRequest("GET", p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("GET %s without the key = %d", p, rec.Code)
		}
		req = httptest.NewRequest("GET", p, nil)
		req.SetBasicAuth("admin", testAdminKey)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Errorf("GET %s with the key = %d %s", p, rec.Code, rec.Body)
		}
	}

	// The served list shows the provider's models under the ids agents send.
	req := httptest.NewRequest("GET", "/providers/served?provider=fake", nil)
	req.SetBasicAuth("admin", testAdminKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	for _, want := range []string{"fake-m1", "fake-auto", "fake-org-m2"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("served page lacks %s", want)
		}
	}

	req = httptest.NewRequest("POST", "/keys", strings.NewReader("guest=evil"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://elsewhere.example")
	req.SetBasicAuth("admin", testAdminKey)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("cross-site mint = %d, want 403", rec.Code)
	}
}

// Adding a model on the page makes it routable at once, without a restart.
func TestAddedModelIsRoutableLive(t *testing.T) {
	h, up := newTestLite(t)
	if rec := do(h, "POST", "/v1/chat/completions", testAdminKey, chat("fake-org-m2")); rec.Code == 200 {
		t.Fatalf("fake-org-m2 routed before it was added")
	}
	req := httptest.NewRequest("POST", "/models", strings.NewReader("provider_id=fake&provider_model_id=org%2Fm2"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth("admin", testAdminKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 303 || strings.Contains(rec.Header().Get("Location"), "restart") {
		t.Fatalf("add model = %d, location %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do(h, "POST", "/v1/chat/completions", testAdminKey, chat("fake-org-m2")); rec.Code != 200 {
		t.Fatalf("fake-org-m2 after adding = %d %s", rec.Code, rec.Body)
	}
	if got, _ := up.last(); got != "org/m2" {
		t.Errorf("reached the provider as %q, want org/m2", got)
	}
}
