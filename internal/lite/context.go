package lite

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/magnusfroste/sluss/internal/providercfg"
)

// servedModel is one entry in a provider's own model list. Context is 0 when
// the provider does not say how many tokens the model takes.
type servedModel struct {
	ID      string
	Context int
}

// contextKeys are the names servers use for the window: OpenRouter, others,
// vLLM, LiteLLM. "max_tokens" is not one: it is the longest answer.
var contextKeys = []string{"context_length", "context_window", "max_model_len", "max_input_tokens"}

// maxContext is far above any model; a larger number is a mistake.
const maxContext = 100_000_000

func contextOf(entry map[string]any) int {
	for _, k := range contextKeys {
		if n, ok := entry[k].(float64); ok && n >= 1 && n <= maxContext {
			return int(n)
		}
	}
	return 0
}

// KeepReadingContexts asks the providers for the windows that are not known,
// now and then once every interval until ctx ends, and applies what they say:
// a provider that is down leaves its models out of its list. With every window
// known it asks nobody. A window that is already there is never changed.
func (o *Options) KeepReadingContexts(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	said := ""
	for {
		if o.readContext(ctx, "") {
			if err := o.reload(ctx); err != nil && o.Logger != nil {
				o.Logger.Warn("context windows are saved but apply after a restart", "err", err)
			}
		}
		// Said when it changes, not at every round.
		if unknown := strings.Join(o.unknownContexts(), ", "); unknown != said && o.Logger != nil {
			if said = unknown; unknown != "" {
				o.Logger.Warn("context window unknown: agents are not told how much these models take", "models", unknown, "asked_again_every", every.String())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// unknownContexts lists the models without a window.
func (o *Options) unknownContexts() (ids []string) {
	models, _ := o.History.LoadRosterModels()
	for _, m := range models {
		if m.ContextTokens == 0 {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// readContext does it for one model, or for all when id is empty, and reports
// whether any window was saved. A provider that does not answer or does not
// say leaves the window unknown.
func (o *Options) readContext(ctx context.Context, id string) (changed bool) {
	provs, _ := o.History.LoadRosterProviders()
	models, _ := o.History.LoadRosterModels()
	for _, p := range provs {
		var want []providercfg.Model
		for _, m := range models {
			if m.ProviderID == p.ID && m.ContextTokens == 0 && (id == "" || m.ID == id) {
				want = append(want, m)
			}
		}
		if len(want) == 0 {
			continue
		}
		served, err := o.fetchServed(ctx, p)
		if err != nil {
			continue // the caller says which windows are missing
		}
		window := map[string]int{}
		for _, s := range served {
			// Listed twice with different windows: the smaller one is safe.
			if have := window[s.ID]; s.Context > 0 && (have == 0 || s.Context < have) {
				window[s.ID] = s.Context
			}
		}
		for _, m := range want {
			if n := window[m.ProviderModelID]; n > 0 {
				ok, _ := o.History.SetRosterModelContext(m.ID, n, true)
				changed = changed || ok
			}
		}
	}
	return changed
}

// modelContext saves the window the operator wrote; empty reads it from the
// provider again.
func (o *Options) modelContext(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	raw := strings.TrimSpace(r.FormValue("tokens"))
	n := 0
	if raw != "" {
		var err error
		if n, err = strconv.Atoi(raw); err != nil || n < 1 || n > maxContext {
			back(w, r, "/models", "the context window is a number of tokens, such as 131072")
			return
		}
	}
	found, err := o.History.SetRosterModelContext(id, n, false)
	switch {
	case err != nil:
		back(w, r, "/models", "could not save: "+err.Error())
		return
	case !found:
		back(w, r, "/models", "no model "+id)
		return
	}
	notice := id + " takes " + group(int64(n)) + " tokens."
	if n == 0 {
		notice = "The provider does not say how much " + id + " takes right now. It is asked again by itself, or write the number."
		if o.readContext(r.Context(), id) {
			notice = "The context window of " + id + " is read from the provider."
		}
	}
	o.afterChange(w, r, "/models", notice)
}
