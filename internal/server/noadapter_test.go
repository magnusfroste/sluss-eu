package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/magnusfroste/sluss/internal/decisioncache"
	"github.com/magnusfroste/sluss/internal/openai"
	"github.com/magnusfroste/sluss/internal/policy"
	"github.com/magnusfroste/sluss/internal/provider"
)

const localOnlyPolicy = `version: pv_local_only
metadata: {owner: t, description: t}
settings: {default_model_profile: balanced, conservative_unknowns: true, max_router_overhead_ms: 100, default_timeout_ms: 30000, default_retention: standard}
rules:
  - id: local_only
    when: {}
    route: {constraints: {require_provider_tags: [local]}}
`

// withoutAdapters is a handler over answeredBySetup's models where the named
// connections have no adapter: no key in the process, or a roster reload under
// way. It returns the default provider and the two models' adapters too.
func withoutAdapters(t *testing.T, order []string, rules string, tune func(*ChatOptions), missing ...string) (h http.Handler, def, own, far *echoAdapter) {
	t.Helper()
	def, own, far = &echoAdapter{name: "default"}, &echoAdapter{name: "own"}, &echoAdapter{name: "far"}
	var opts ChatOptions
	answeredBySetup(t, nil, order, func(o *ChatOptions) {
		o.Adapters = map[string]provider.Adapter{"own-conn": own, "far-conn": far}
		for _, id := range missing {
			delete(o.Adapters, id)
		}
		if rules != "" {
			snap, err := o.Engine.Registry.Active()
			if err != nil {
				t.Fatal(err)
			}
			doc, err := policy.Parse([]byte(rules))
			if err != nil {
				t.Fatal(err)
			}
			if o.PolicyCache, err = policy.NewCache([]policy.Source{{Policy: doc, Registry: snap}}); err != nil {
				t.Fatal(err)
			}
		}
		if tune != nil {
			tune(o)
		}
		opts = *o
	})
	return ChatCompletionsHandler(def, opts), def, own, far
}

// A rule keeps the question on own hardware and the local model has no
// adapter. The question must not go anywhere else, least of all to the default
// provider, which the policy was never asked about.
func TestNoAdapterIsRefused(t *testing.T) {
	bothWays(t, func(t *testing.T, stream bool) {
		h, def, _, far := withoutAdapters(t, nil, localOnlyPolicy, nil, "own-conn")
		rec := postChat(t, h, askMask(stream))
		if len(def.got)+len(far.got) != 0 {
			t.Errorf("the default provider got %v, the cloud model %v", def.got, far.got)
		}
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "no_route") {
			t.Errorf("%d %s, want 502 no_route", rec.Code, rec.Body)
		}
		wantHeaders(t, rec.Header(), "", "", "", "") // nothing was sent, nobody answered
	})
}

// A fallback the engine allowed answers when the chosen model has no adapter.
func TestNoAdapterGoesToAnAllowedFallback(t *testing.T) {
	bothWays(t, func(t *testing.T, stream bool) {
		h, def, _, far := withoutAdapters(t, []string{"own", "far"}, "", nil, "own-conn")
		rec := postChat(t, h, askMask(stream))
		if rec.Code != http.StatusOK || len(def.got) != 0 || len(far.got) != 1 {
			t.Fatalf("%d, default asked %d times, far %d: %s", rec.Code, len(def.got), len(far.got), rec.Body)
		}
		wantHeaders(t, rec.Header(), "far", "far-conn", "", "cloud")
	})
}

// A cached decision for a connection that a roster reload took away is made
// again, not refused until it expires.
func TestCachedDecisionWithoutAdapterIsMadeAgain(t *testing.T) {
	adapters := map[string]provider.Adapter{}
	var engineOrder func([]string)
	h, def, _, far := withoutAdapters(t, []string{"own"}, "", func(o *ChatOptions) {
		o.DecisionCache = decisioncache.New(time.Minute, 16)
		for id, a := range o.Adapters {
			adapters[id] = a
		}
		o.AdapterSource = func() map[string]provider.Adapter { return adapters }
		engineOrder = o.Engine.SetAutoOrder
	})
	ask := openai.ChatRequest{Model: "auto", Messages: []openai.Message{{Role: "user", Content: "write a git commit message for this diff"}}}
	for i, want := range []string{"miss", "hit"} {
		if rec := postChat(t, h, ask); rec.Header().Get("X-Router-Cache") != want || rec.Header().Get("X-Router-Selected-Model") != "own" {
			t.Fatalf("request %d: %v", i, rec.Header())
		}
	}
	delete(adapters, "own-conn")
	engineOrder([]string{"far"})
	rec := postChat(t, h, ask)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Router-Selected-Model") != "far" || len(def.got) != 0 || len(far.got) != 1 {
		t.Errorf("%d %s: %v", rec.Code, rec.Body, rec.Header())
	}
}

// Sluss-lite has no default provider: before a model is added there is nobody
// to ask, and the agent gets an error it can read.
func TestNoAdaptersAndNoDefaultProvider(t *testing.T) {
	bothWays(t, func(t *testing.T, stream bool) {
		var opts ChatOptions
		answeredBySetup(t, nil, nil, func(o *ChatOptions) { o.Adapters = map[string]provider.Adapter{}; opts = *o })
		rec := postChat(t, ChatCompletionsHandler(nil, opts), askMask(stream))
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "no_route") {
			t.Errorf("%d %s, want 502 no_route", rec.Code, rec.Body)
		}
	})
}
