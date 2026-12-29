package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/magnusfroste/sluss/internal/history"
	"github.com/magnusfroste/sluss/internal/providercfg"
)

// windows is what an agent reads: context_length by model id.
func windows(t *testing.T, h http.Handler) map[string]int {
	t.Helper()
	rec := do(h, "GET", "/v1/models", testAdminKey, "")
	var v struct {
		Data []struct {
			ID            string `json:"id"`
			ContextLength *int   `json:"context_length"`
		} `json:"data"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil {
		t.Fatalf("/v1/models = %d %s", rec.Code, rec.Body)
	}
	out := map[string]int{}
	for _, m := range v.Data {
		out[m.ID] = -1 // listed without a window
		if m.ContextLength != nil {
			out[m.ID] = *m.ContextLength
		}
	}
	return out
}

// Agents are told how much each model takes: what the provider says, or what
// the operator wrote, and for auto the smallest in its order.
func TestAgentsAreToldTheContextWindow(t *testing.T) {
	hs, err := history.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hs.Close() })
	t.Setenv("ROUTER_POLICY_PATH", "")

	var off atomic.Bool
	big := 1048576
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if off.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		// Each server has its own name for it; "twice" is listed with two sizes.
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": "big", "max_input_tokens": big, "max_tokens": 4096},
			{"id": "small", "max_model_len": 131072},
			{"id": "twice", "context_length": 262144}, {"id": "twice", "context_length": 100000},
			{"id": "silent", "max_tokens": 4096}, {"id": "odd", "context_length": "lots"},
		}})
	}))
	t.Cleanup(srv.Close)

	// A roster from before windows were kept, with its provider up.
	if err := hs.UpsertRosterProvider(providercfg.Provider{ID: "p", Name: "p", BaseURL: srv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := hs.UpsertRosterModel(providercfg.Model{ID: "p-big", ProviderID: "p", ProviderModelID: "big", Tier: "balanced", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h, err := newHandler(ctx, hs, testAdminKey, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); windows(t, h)["p-big"] != big; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the old model never got its window: %v", windows(t, h))
		}
	}

	for _, m := range []string{"small", "twice", "silent", "odd"} {
		post(t, h, "/models", url.Values{"provider_id": {"p"}, "provider_model_id": {m}})
	}
	got := windows(t, h)
	for id, want := range map[string]int{"auto": -1, "p-big": big, "p-small": 131072, "p-twice": 100000, "p-silent": -1, "p-odd": -1} {
		if got[id] != want {
			t.Errorf("%s = %d, want %d", id, got[id], want)
		}
	}

	post(t, h, "/auto/add", url.Values{"id": {"p-big"}})
	post(t, h, "/auto/add", url.Values{"id": {"p-silent"}})
	if got := windows(t, h)["auto"]; got != big {
		t.Errorf("auto = %d, want %d", got, big)
	}
	post(t, h, "/auto/add", url.Values{"id": {"p-small"}})
	if got := windows(t, h)["auto"]; got != 131072 {
		t.Errorf("auto = %d, want the smallest in the order", got)
	}

	// The operator's number wins, also after the provider is asked again.
	set := func(id, tokens string) string {
		return post(t, h, "/models/context", url.Values{"id": {id}, "tokens": {tokens}})
	}
	set("p-small", " 64000 ")
	post(t, h, "/models", url.Values{"provider_id": {"p"}, "provider_model_id": {"another"}})
	if got := windows(t, h); got["p-small"] != 64000 || got["auto"] != 64000 {
		t.Errorf("after writing 64000: %v", got)
	}
	for _, bad := range []string{"0", "-5", "128k", "999999999999"} {
		if n := set("p-small", bad); !strings.Contains(n, "number of tokens") {
			t.Errorf("%q was taken: %q", bad, n)
		}
	}
	if n := set("nope", "5"); !strings.Contains(n, "no model") {
		t.Errorf("unknown model: %q", n)
	}
	page := do(h, "GET", "/providers", testAdminKey, "").Body.String()
	if !strings.Contains(page, `name="tokens" value="64000"`) || !strings.Contains(page, "takes 64000 tokens") {
		t.Error("the page does not show the window of the model and of auto")
	}

	// Saved empty it is read from the provider, or unknown if that is down.
	if n := set("p-small", ""); !strings.Contains(n, "read from the provider") || windows(t, h)["p-small"] != 131072 {
		t.Errorf("cleared: %q %v", n, windows(t, h))
	}
	off.Store(true)
	if n := set("p-small", ""); !strings.Contains(n, "does not say") || windows(t, h)["p-small"] != -1 {
		t.Errorf("cleared with the provider down: %q %v", n, windows(t, h))
	}
}

// A model whose machine is down is not in its provider's list. The page warns
// about it, and the window is read when the model is back.
func TestAnUnknownWindowIsWarnedAboutAndReadLater(t *testing.T) {
	hs, err := history.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hs.Close() })
	t.Setenv("ROUTER_POLICY_PATH", "")
	var back atomic.Bool
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		list := `{"id":"big","context_length":1048576}`
		if back.Load() {
			list += `,{"id":"glm","context_length":131072}`
		}
		_, _ = io.WriteString(w, `{"data":[`+list+`]}`)
	}))
	t.Cleanup(srv.Close)
	defer func(d time.Duration) { contextRetry = d }(contextRetry)
	contextRetry = 20 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h, err := newHandler(ctx, hs, testAdminKey, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	post(t, h, "/providers", url.Values{"id": {"p"}, "base_url": {srv.URL + "/v1"}})
	for _, m := range []string{"big", "glm"} {
		post(t, h, "/models", url.Values{"provider_id": {"p"}, "provider_model_id": {m}})
		post(t, h, "/auto/add", url.Values{"id": {"p-" + m}})
	}
	const warning = "Not known: how much <code>p-glm</code> takes"
	page := func() string { return do(h, "GET", "/providers", testAdminKey, "").Body.String() }
	if p := page(); !strings.Contains(p, warning) || strings.Count(p, "context window unknown") != 1 {
		t.Error("the page does not warn about p-glm alone")
	}

	back.Store(true)
	for end := time.Now().Add(5 * time.Second); windows(t, h)["auto"] != 131072; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the window was not read when the model came back: %v", windows(t, h))
		}
	}
	if strings.Contains(page(), warning) {
		t.Error("the warning stays although the window is known")
	}
	// Nothing left to ask for, so the provider is left alone.
	time.Sleep(2 * contextRetry)
	n := asked.Load()
	time.Sleep(5 * contextRetry)
	if got := asked.Load(); got != n {
		t.Errorf("asked %d more times with every window known", got-n)
	}
}
