package engine_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/magnusfroste/sluss/internal/engine"
	"github.com/magnusfroste/sluss/internal/health"
	"github.com/magnusfroste/sluss/internal/policy"
	"github.com/magnusfroste/sluss/internal/registry"
	"github.com/magnusfroste/sluss/internal/router"
)

// orderedEngine has three balanced models at three providers, named so that
// the order under test is not the alphabetical one, and one without a key.
func orderedEngine(t *testing.T, order ...string) *engine.Engine {
	t.Helper()
	def := registry.Definition{RegistryVersion: "test", CreatedAt: time.Now()}
	for _, id := range []string{"a", "b", "c", "nokey"} {
		def.Providers = append(def.Providers, registry.Provider{ID: id, Name: id, Status: registry.ProviderStatusActive, BaseURL: "http://" + id + "/v1"})
		def.Models = append(def.Models, registry.Model{ID: id + "-m", ProviderID: id, ProviderModelID: "m", Tier: registry.TierBalanced,
			Enabled: id != "nokey", Capabilities: registry.Capabilities{Chat: true}, ContextWindowTokens: 128000})
	}
	def.Models[0].ComplianceTags = []string{"local"}
	snap, err := registry.NewSnapshot(def)
	if err != nil {
		t.Fatal(err)
	}
	store, err := registry.NewStore(snap)
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(store)
	e.SetAutoOrder(order)
	return e
}

func chain(dec engine.RouteDecision) string {
	ids := []string{dec.SelectedModel}
	for _, fb := range dec.Fallbacks {
		ids = append(ids, fb.ModelID)
	}
	return strings.Join(ids, " ")
}

func TestAutoOrderIsFollowedWhole(t *testing.T) {
	e := orderedEngine(t, "c-m", "nokey-m", "a-m", "gone-m", "b-m")
	job := simpleJob(router.TaskSimpleChat, router.RiskLow)
	dec, err := e.Decide(job, nil, nil, false)
	if err != nil || chain(dec) != "c-m a-m b-m" || !dec.Ordered {
		t.Fatalf("chain %q ordered=%v err=%v", chain(dec), dec.Ordered, err)
	}
	// An agent that names its model still gets that one and no other.
	named := "b-m"
	job.ExplicitModel = &named
	if dec, _ = e.Decide(job, nil, nil, false); chain(dec) != "b-m" || dec.Ordered {
		t.Errorf("named model: %q ordered=%v", chain(dec), dec.Ordered)
	}
	job.ExplicitModel = nil
	e.SetAutoOrder(nil)
	if dec, _ = e.Decide(job, nil, nil, false); dec.Ordered {
		t.Error("an empty order must go back to scoring")
	}
}

// Scoring wants a premium model for a security review and one marked for
// vision when there is an image. The operator's order asks for neither.
func TestAutoOrderDoesNotGuessWhatAModelCanDo(t *testing.T) {
	job := simpleJob(router.TaskSecurityReview, router.RiskHigh)
	job.RequiresVision, job.RequiresToolUse, job.RequiresLargeContext = true, true, true
	if _, err := orderedEngine(t).Decide(job, nil, nil, true); !errors.Is(err, engine.ErrNoRoute) {
		t.Fatalf("scoring: %v, want no route (or this test shows nothing)", err)
	}
	dec, err := orderedEngine(t, "b-m", "a-m").Decide(job, nil, nil, true)
	if err != nil || chain(dec) != "b-m a-m" {
		t.Fatalf("chain %q err=%v", chain(dec), err)
	}
}

func TestAutoOrderRestsAFailingProviderAndTakesItBack(t *testing.T) {
	e := orderedEngine(t, "a-m", "b-m", "c-m")
	tr := health.NewWithConfig(5, 20*time.Millisecond)
	job := simpleJob(router.TaskSimpleChat, router.RiskLow)
	fail := func(p string) {
		for i := 0; i < 40; i++ { // long enough that its success rate is 0
			tr.RecordFailure(p)
		}
	}
	fail("a")
	if dec, _ := e.Decide(job, nil, tr, false); chain(dec) != "b-m c-m a-m" {
		t.Errorf("while resting: %q", chain(dec))
	}
	fail("b")
	fail("c")
	if dec, err := e.Decide(job, nil, tr, false); err != nil || chain(dec) != "a-m b-m c-m" {
		t.Errorf("all failing: %q %v, want all tried in order", chain(dec), err)
	}
	time.Sleep(30 * time.Millisecond)
	if dec, _ := e.Decide(job, nil, tr, false); chain(dec) != "a-m b-m c-m" {
		t.Errorf("after the rest: %q, the first must be tried again", chain(dec))
	}
}

// The order says what is preferred, the policy what is allowed.
func TestAutoOrderStaysInsideThePolicy(t *testing.T) {
	job := simpleJob(router.TaskSimpleChat, router.RiskLow)
	compile := func(route policy.Route) *policy.CompiledPolicy {
		return mustCompilePolicy(t, &policy.Policy{
			Version: "test",
			Rules:   []policy.Rule{{ID: "all", When: policy.When{Empty: true}, Route: route}},
		}, orderedEngine(t).Registry)
	}
	deny := compile(policy.Route{Constraints: &policy.Constraints{DeniedProviders: []string{"c"}}})
	if dec, _ := orderedEngine(t, "c-m", "b-m").Decide(job, deny, nil, false); chain(dec) != "b-m" {
		t.Errorf("denied provider: %q", chain(dec))
	}
	local := compile(policy.Route{Constraints: &policy.Constraints{RequireProviderTags: []string{"local"}}})
	if dec, _ := orderedEngine(t, "b-m", "a-m", "c-m").Decide(job, local, nil, false); chain(dec) != "a-m" {
		t.Errorf("local only: %q", chain(dec))
	}
	dec, err := orderedEngine(t, "b-m", "c-m").Decide(job, local, nil, false)
	if !errors.Is(err, engine.ErrBlocked) || !dec.Blocked {
		t.Errorf("no local model in the order: %v, want a policy block", err)
	}
}
