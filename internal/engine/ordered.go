package engine

import (
	"fmt"
	"strings"

	"github.com/magnusfroste/sluss/internal/policy"
	"github.com/magnusfroste/sluss/internal/registry"
	"github.com/magnusfroste/sluss/internal/router"
)

// circuitSource is a HealthSnapshot that can also say whether a provider is
// being rested after repeated failures (health.Tracker).
type circuitSource interface {
	CircuitOpen(providerID string) bool
}

// SetAutoOrder sets the models a request that names none is sent to: the first
// one, then the next when it does not answer, through the whole list. An empty
// list goes back to scoring. Safe for concurrent use.
func (e *Engine) SetAutoOrder(modelIDs []string) {
	order := append([]string(nil), modelIDs...)
	e.autoOrder.Store(&order)
}

// AutoOrder returns the operator's order, or nil when scoring decides.
func (e *Engine) AutoOrder() []string {
	if p := e.autoOrder.Load(); p != nil {
		return *p
	}
	return nil
}

// decideOrdered routes by the operator's list instead of by score. Policy
// still decides what is allowed. What scoring guesses at (the tier a task
// needs, what a model can do) is left out: the operator chose the models.
//
// A provider whose circuit is open goes last rather than away, so it is still
// tried when nothing else answers. Its past success rate is not looked at: a
// provider that was down for long would otherwise never be tried again.
func decideOrdered(
	order []string,
	job *router.JobDescriptor,
	pol *policy.CompiledPolicy,
	eval policy.Evaluation,
	snap *registry.Snapshot,
	health HealthSnapshot,
) (RouteDecision, error) {
	circuits, _ := health.(circuitSource)
	res := FilterResult{Excluded: make(map[string]string)}
	var ready, resting []registry.Model
	for _, id := range order {
		model, ok := snap.Model(id)
		if !ok || !model.Enabled {
			res.Excluded[id] = "not in the roster, or its provider has no key"
			continue
		}
		if reason, residency := hardFilter(model, job, eval.Route, FullyHealthy, registry.TierCheap); reason != "" {
			res.Excluded[id] = reason
			if residency {
				res.ResidencyExcluded = true
				res.ResidencyReasons = append(res.ResidencyReasons, reason)
			}
			continue
		}
		if circuits != nil && circuits.CircuitOpen(model.ProviderID) {
			resting = append(resting, model)
			continue
		}
		ready = append(ready, model)
	}
	chain := append(ready, resting...)
	if len(chain) == 0 {
		if res.ResidencyExcluded {
			return residencyBlock(eval, res)
		}
		return RouteDecision{}, fmt.Errorf("%w: none of the %d model(s) in the order for auto can be used", ErrNoRoute, len(order))
	}

	primary := chain[0]
	ids := []string{primary.ID}
	var fallbacks []FallbackEntry
	for _, m := range chain[1:] {
		if !validFallback(primary, m, job, eval.Route) {
			continue
		}
		fallbacks = append(fallbacks, FallbackEntry{ModelID: m.ID, ProviderID: m.ProviderID, ProviderModelID: m.ProviderModelID})
		ids = append(ids, m.ID)
	}
	reasons := append(eval.Explanations, "operator's order for auto: "+strings.Join(ids, " → "))
	for _, m := range resting {
		reasons = append(reasons, fmt.Sprintf("%s goes last: provider %s has failed repeatedly", m.ID, m.ProviderID))
	}
	return RouteDecision{
		RouteID:          routeID(job, primary.ID),
		SelectedModel:    primary.ID,
		SelectedProvider: primary.ProviderID,
		ProviderModelID:  primary.ProviderModelID,
		Fallbacks:        fallbacks,
		TimeoutMS:        resolveTimeout(pol, eval.Route, job),
		RequiresVerifier: resolveVerifier(job, eval.Route),
		DecisionReasons:  append(reasons, otherExclusions(res)...),
		PolicyVersion:    eval.PolicyVersion,
		EstimatedCostUSD: estimateCostMicroUSD(primary, job) / 1_000_000,
		Mask:             eval.Route.Mask,
		Ordered:          true,
	}, nil
}
