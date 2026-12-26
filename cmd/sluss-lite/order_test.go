package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/magnusfroste/sluss/internal/history"
)

// post sends a form the way the page does and returns the notice it lands on.
func post(t *testing.T, h http.Handler, path string, form url.Values) string {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth("admin", testAdminKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("POST %s = %d %s", path, rec.Code, rec.Body)
	}
	u, _ := url.Parse(rec.Header().Get("Location"))
	return u.Query().Get("notice")
}

// The order set on the page is what auto follows, at once and after a restart.
func TestAutoFollowsTheOrderOnThePage(t *testing.T) {
	hs, err := history.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hs.Close() })
	t.Setenv("ROUTER_POLICY_PATH", "")
	t.Setenv("K", "secret")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	start := func() http.Handler {
		h, err := newHandler(ctx, hs, testAdminKey, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := start()

	ups := map[string]*upstream{}
	down := map[string]*atomic.Bool{}
	for _, id := range []string{"one", "two", "three"} {
		up, off := &upstream{}, &atomic.Bool{}
		inner := up.handler()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if off.Load() {
				http.Error(w, `{"error":{"message":"down"}}`, http.StatusServiceUnavailable)
				return
			}
			inner.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		ups[id], down[id] = up, off
		post(t, h, "/providers", url.Values{"id": {id}, "base_url": {srv.URL + "/v1"}, "key_env": {"K"}})
		post(t, h, "/models", url.Values{"provider_id": {id}, "provider_model_id": {"m1"}})
	}
	answeredBy := func(h http.Handler) string {
		t.Helper()
		rec := do(h, "POST", "/v1/chat/completions", testAdminKey, chat("auto"))
		if rec.Code != 200 {
			t.Fatalf("auto = %d %s", rec.Code, rec.Body)
		}
		return rec.Header().Get("X-Router-Selected-Model")
	}

	for _, id := range []string{"one-m1", "two-m1", "three-m1"} {
		post(t, h, "/auto/add", url.Values{"id": {id}})
	}
	post(t, h, "/auto/up", url.Values{"id": {"two-m1"}}) // two, one, three
	if got := answeredBy(h); got != "two-m1" {
		t.Errorf("first in the order is two-m1, answered by %s", got)
	}
	down["two"].Store(true)
	down["one"].Store(true)
	if got := answeredBy(h); got != "three-m1" {
		t.Errorf("two and one are down, answered by %s", got)
	}
	down["two"].Store(false)
	if got := answeredBy(start()); got != "two-m1" {
		t.Errorf("after a restart answered by %s, want two-m1", got)
	}

	if n := post(t, h, "/auto/add", url.Values{"id": {"nope"}}); !strings.Contains(n, "no model") {
		t.Errorf("unknown model: notice %q", n)
	}
	// A provider that is removed leaves the order too.
	post(t, h, "/providers/delete", url.Values{"id": {"two"}})
	post(t, h, "/auto/remove", url.Values{"id": {"one-m1"}})
	page := do(h, "GET", "/providers", testAdminKey, "").Body.String()
	if strings.Contains(page, "two-m1") || !strings.Contains(page, `aria-label="Take three-m1 out of auto"`) || !strings.Contains(page, "<option>one-m1</option>") {
		t.Errorf("the page does not show the order three-m1 alone with one-m1 to add")
	}
	if got := answeredBy(h); got != "three-m1" {
		t.Errorf("answered by %s, want three-m1", got)
	}
}
