package lite

import (
	"encoding/json"
	"net/http"

	"github.com/magnusfroste/sluss/internal/history"
	"github.com/magnusfroste/sluss/internal/providercfg"
)

// autoOrderKey is where the order a bare "auto" follows is kept: a JSON list
// of model ids.
const autoOrderKey = "lite_auto_order"

// LoadAutoOrder reads the saved order; empty means scoring decides.
func LoadAutoOrder(hs *history.Store) []string {
	raw, ok := hs.KVGet(autoOrderKey)
	if !ok {
		return nil
	}
	var ids []string
	if json.Unmarshal([]byte(raw), &ids) != nil {
		return nil
	}
	return ids
}

// saveAuto keeps the order and applies it to the next request.
func (o *Options) saveAuto(ids []string) error {
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	if err := o.History.KVSet(autoOrderKey, string(raw)); err != nil {
		return err
	}
	if o.SetAutoOrder != nil {
		o.SetAutoOrder(ids)
	}
	return nil
}

func (o *Options) dropFromAuto(id string) error {
	order := LoadAutoOrder(o.History)
	kept := without(order, id)
	if len(kept) == len(order) {
		return nil
	}
	return o.saveAuto(kept)
}

func without(ids []string, id string) []string {
	out := make([]string, 0, len(ids))
	for _, x := range ids {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}

type autoRow struct {
	Place                   int
	ID, ProviderID          string
	Missing, NoKey, Resting bool
	// NoWindow: usable, but nobody knows how much it takes.
	NoWindow bool
}

// autoRows is the order as the page shows it, and the models not in it.
func (o *Options) autoRows(provs []providercfg.Provider, models []providercfg.Model) (rows []autoRow, rest []string) {
	keyed := map[string]bool{}
	for _, p := range provs {
		keyed[p.ID] = p.KeyEnv == "" || o.getenv(p.KeyEnv) != ""
	}
	byID := map[string]providercfg.Model{}
	for _, m := range models {
		byID[m.ID] = m
	}
	in := map[string]bool{}
	for i, id := range LoadAutoOrder(o.History) {
		in[id] = true
		m, ok := byID[id]
		rows = append(rows, autoRow{Place: i + 1, ID: id, ProviderID: m.ProviderID, Missing: !ok,
			NoWindow: ok && keyed[m.ProviderID] && m.ContextTokens == 0,
			NoKey:    !keyed[m.ProviderID], Resting: o.Health != nil && o.Health.CircuitOpen(m.ProviderID)})
	}
	for _, m := range models {
		if !in[m.ID] {
			rest = append(rest, m.ID)
		}
	}
	return rows, rest
}

func (o *Options) autoAdd(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	models, _ := o.History.LoadRosterModels()
	known := false
	for _, m := range models {
		known = known || m.ID == id
	}
	if !known {
		back(w, r, "/providers", "no model "+id)
		return
	}
	o.changeAuto(w, r, append(without(LoadAutoOrder(o.History), id), id), id+" added last to auto.")
}

func (o *Options) autoUp(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	order := LoadAutoOrder(o.History)
	for i := 1; i < len(order); i++ {
		if order[i] == id {
			order[i-1], order[i] = order[i], order[i-1]
			o.changeAuto(w, r, order, id+" moved up.")
			return
		}
	}
	back(w, r, "/providers", id+" cannot move up")
}

func (o *Options) autoRemove(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	o.changeAuto(w, r, without(LoadAutoOrder(o.History), id), id+" taken out of auto. Agents can still ask for it by its id.")
}

func (o *Options) changeAuto(w http.ResponseWriter, r *http.Request, ids []string, notice string) {
	if err := o.saveAuto(ids); err != nil {
		notice = "could not save: " + err.Error()
	}
	back(w, r, "/providers", notice)
}
