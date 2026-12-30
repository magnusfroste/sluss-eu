package main

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/magnusfroste/sluss/internal/eventlog"
	"github.com/magnusfroste/sluss/internal/history"
)

// The icon is served without the key, and every page names it.
func TestTheIconNeedsNoKey(t *testing.T) {
	h, _ := newTestLite(t)
	rec := do(h, "GET", "/favicon.svg", "", "")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(rec.Body.String(), "<svg") {
		t.Errorf("favicon.svg = %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := do(h, "GET", "/favicon.ico", "", ""); rec.Header().Get("Location") != "/favicon.svg" {
		t.Errorf("favicon.ico = %d", rec.Code)
	}
	for _, p := range []string{"/models", "/providers", "/keys", "/usage"} {
		if !strings.Contains(do(h, "GET", p, testAdminKey, "").Body.String(), `rel="icon"`) {
			t.Errorf("%s has no icon", p)
		}
	}
}

// The start page is Models, and the old Health address leads to Providers.
func TestOldAddressesLeadSomewhere(t *testing.T) {
	h, _ := newTestLite(t)
	for from, to := range map[string]string{"/": "/models", "/health": "/providers"} {
		if rec := do(h, "GET", from, testAdminKey, ""); rec.Code != 303 || rec.Header().Get("Location") != to {
			t.Errorf("%s = %d to %q, want %s", from, rec.Code, rec.Header().Get("Location"), to)
		}
	}
}

// Everything that cannot be undone asks first, and says what it is about.
func TestRemovalsAskFirst(t *testing.T) {
	h, _ := newTestLite(t)
	post(t, h, "/auto/add", url.Values{"id": {"fake-m1"}})
	if rec := do(h, "POST", "/router/keys/mint", testAdminKey, `{"tenant_id":"magnus"}`); rec.Code != 201 {
		t.Fatalf("mint = %d", rec.Code)
	}
	for path, want := range map[string]string{
		"/models":    `action="/models/delete" data-ask="Remove fake-m1? An agent that asks for it gets an error. It is taken out of auto too."`,
		"/providers": `action="/providers/delete" data-ask="Remove fake and its models (2)?`,
		"/keys":      `action="/keys/revoke" data-ask="Revoke the key for magnus?`,
	} {
		page := do(h, "GET", path, testAdminKey, "").Body.String()
		if !strings.Contains(page, want) {
			t.Errorf("%s lacks %s", path, want)
		}
		if m := regexp.MustCompile(`action="[^"]*/(delete|revoke)">`).FindString(page); m != "" {
			t.Errorf("%s: %s does not ask", path, m)
		}
	}
}

// Usage counts the chosen period only, and names each guest's latest request.
func TestUsageCountsThePeriod(t *testing.T) {
	hs, err := history.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hs.Close() })
	t.Setenv("ROUTER_POLICY_PATH", "")
	now := time.Now()
	for _, r := range []struct {
		id, guest string
		age       time.Duration
	}{{"1", "fresh", 3 * time.Hour}, {"2", "fresh", 20 * 24 * time.Hour}, {"3", "week", 3 * 24 * time.Hour}, {"4", "old", 20 * 24 * time.Hour}} {
		hs.Handle(context.Background(), eventlog.Event{Type: eventlog.EventTypeDecision, Decision: &eventlog.DecisionEvent{
			RequestID: r.id, TenantID: r.guest, SelectedModel: "m", SelectedProvider: "p", DecidedAt: now.Add(-r.age)}})
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h, err := newHandler(ctx, hs, testAdminKey, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]struct {
		sum    string
		guests []string
	}{"": {"2", []string{"fresh", "week"}}, "?period=24h": {"1", []string{"fresh"}}, "?period=all": {"4", []string{"fresh", "week", "old"}}, "?period=x": {"2", []string{"fresh", "week"}}} {
		page := do(h, "GET", "/usage"+q, testAdminKey, "").Body.String()
		if !strings.Contains(page, "<dt>requests</dt><dd>"+want.sum+"</dd>") {
			t.Errorf("usage%s does not count %s", q, want.sum)
		}
		for _, g := range []string{"fresh", "week", "old"} {
			listed := false
			for _, w := range want.guests {
				listed = listed || w == g
			}
			if strings.Contains(page, "<td>"+g+"</td>") != listed {
				t.Errorf("usage%s: %s listed = %v", q, g, !listed)
			}
		}
		if !strings.Contains(page, "3 hours ago") {
			t.Errorf("usage%s does not say when fresh was last active", q)
		}
	}
}
