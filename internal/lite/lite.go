// Package lite is Sluss-lite's own surface: four plain pages (providers,
// keys, usage, health) and the key API, behind one admin key. It is mounted
// beside server.RegisterAPI by cmd/sluss-lite, and holds none of the console:
// no sign-in, no users, no policy or compliance pages, no audit export, no
// chat.
//
// Sluss-lite is made for a host of agents (an agent hotel): the host is the
// identity, each guest gets a key (its tenant), and the gateway passes each
// request to the model the guest asked for.
package lite

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/magnusfroste/sluss/internal/apikeys"
	"github.com/magnusfroste/sluss/internal/health"
	"github.com/magnusfroste/sluss/internal/history"
	"github.com/magnusfroste/sluss/internal/providercfg"
	"github.com/magnusfroste/sluss/internal/server"
)

// LocalTag is the compliance tag a policy pack requires before personal data
// may go to a provider. Sluss-lite only sets or clears it.
const LocalTag = "local"

// Options is what the pages read and change.
type Options struct {
	Logger     *slog.Logger
	AdminKey   string
	History    *history.Store
	KeyManager *apikeys.Manager
	Health     *health.Tracker
	Reloader   *server.RosterReloader
	Version    string
	// SetAutoOrder applies the order a bare "auto" follows (engine.SetAutoOrder).
	SetAutoOrder func(modelIDs []string)
	// AutoContext is the context window auto is listed with (engine.AutoContextWindow).
	AutoContext func() int
	// Getenv reads a provider's key from the environment (os.Getenv when nil).
	Getenv func(string) string
	// Client fetches a provider's own model list (a 10 s client when nil).
	Client *http.Client
}

func (o *Options) getenv(k string) string {
	if o.Getenv != nil {
		return o.Getenv(k)
	}
	return os.Getenv(k)
}

func (o *Options) client() *http.Client {
	if o.Client != nil {
		return o.Client
	}
	return &http.Client{Timeout: 10 * time.Second}
}

// Register mounts the pages and the key API on mux. Every route is behind the
// admin key.
func Register(mux *http.ServeMux, o Options) {
	g := func(h http.HandlerFunc) http.Handler { return adminOnly(o.AdminKey, h) }

	mux.Handle("GET /{$}", g(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/providers", http.StatusSeeOther)
	}))
	mux.Handle("GET /providers", g(o.providersPage))
	mux.Handle("POST /providers", g(o.providerAdd))
	mux.Handle("POST /providers/delete", g(o.providerDelete))
	mux.Handle("POST /providers/local", g(o.providerLocal))
	mux.Handle("GET /providers/served", g(o.servedPage))
	mux.Handle("POST /models", g(o.modelAdd))
	mux.Handle("POST /models/context", g(o.modelContext))
	mux.Handle("POST /models/delete", g(o.modelDelete))
	mux.Handle("POST /auto/add", g(o.autoAdd))
	mux.Handle("POST /auto/up", g(o.autoUp))
	mux.Handle("POST /auto/remove", g(o.autoRemove))
	mux.Handle("GET /keys", g(o.keysPage))
	mux.Handle("POST /keys", g(o.keyMint))
	mux.Handle("POST /keys/revoke", g(o.keyRevoke))
	mux.Handle("GET /usage", g(o.usagePage))
	mux.Handle("GET /health", g(o.healthPage))

	// The key API, at the same paths as full Sluss, so a host that binds
	// guests to a gateway talks to either the same way.
	if o.KeyManager != nil && o.KeyManager.Enabled() {
		mux.Handle("GET /router/keys/data", g(server.KeysListHandler(o.KeyManager)))
		mux.Handle("POST /router/keys/mint", g(guestDefaults(server.KeysMintHandler(o.KeyManager))))
		mux.Handle("DELETE /router/keys/{key_id}", g(server.KeysRevokeHandler(o.KeyManager)))
	}
}

// guestDefaults fills what a host leaves out when it mints a key over the
// API: a guest key is a user key that may call models, in project "agents".
// Without it an empty role and scope set would mint an unrestricted key.
func guestDefaults(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, "the body must be a JSON object", http.StatusBadRequest)
			return
		}
		if s, _ := req["role"].(string); strings.TrimSpace(s) == "" {
			req["role"] = "user"
		}
		if s, _ := req["scopes"].([]any); len(s) == 0 {
			req["scopes"] = []string{"chat:completions"}
		}
		if s, _ := req["project_id"].(string); strings.TrimSpace(s) == "" {
			req["project_id"] = "agents"
		}
		body, _ := json.Marshal(req)
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		next(w, r)
	}
}

// adminOnly admits the admin key as a Bearer token, as X-Api-Key, or as the
// password of HTTP Basic auth (any user name), which is how a browser signs
// in. A form post must come from this site: Basic credentials are sent by the
// browser on its own, so a post from another site is refused.
func adminOnly(adminKey string, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !adminCredential(r, adminKey) {
			w.Header().Set("WWW-Authenticate", `Basic realm="Sluss-lite", charset="UTF-8"`)
			http.Error(w, "the admin key is required", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && crossSite(r) {
			http.Error(w, "a change must come from this site", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}

func adminCredential(r *http.Request, adminKey string) bool {
	if adminKey == "" {
		return false
	}
	got := ""
	if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		got = strings.TrimSpace(a[7:])
	} else if k := r.Header.Get("X-Api-Key"); k != "" {
		got = strings.TrimSpace(k)
	} else if _, pw, ok := r.BasicAuth(); ok {
		got = pw
	}
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(adminKey)) == 1
}

func crossSite(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return true
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return true
		}
	}
	return false
}

// ModelID is the id an agent sends for a provider's model: the provider and
// the model joined, in the roster's slug form ("liteit" + "qwen38-27b" →
// "liteit-qwen38-27b"). A bare "auto" is left to Sluss's own routing, so a
// provider's model called auto is "<provider>-auto".
func ModelID(providerID, providerModelID string) string {
	m := providercfg.Model{ID: providerID + "-" + strings.ReplaceAll(providerModelID, "/", "-"), ProviderID: providerID, ProviderModelID: providerModelID, Tier: "balanced"}
	_ = m.Validate()
	return m.ID
}

func (o *Options) reload(ctx context.Context) error {
	if o.Reloader == nil {
		return fmt.Errorf("the roster cannot be reloaded live")
	}
	_, err := o.Reloader.Reload(ctx, "admin")
	return err
}

func (o *Options) providersPage(w http.ResponseWriter, r *http.Request) {
	provs, _ := o.History.LoadRosterProviders()
	models, _ := o.History.LoadRosterModels()
	provs = providercfg.SortByID(provs)
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	type provRow struct {
		providercfg.Provider
		KeyPresent bool
		Local      bool
		Models     int
	}
	var rows []provRow
	for _, p := range provs {
		n := 0
		for _, m := range models {
			if m.ProviderID == p.ID {
				n++
			}
		}
		rows = append(rows, provRow{Provider: p, KeyPresent: p.KeyEnv == "" || o.getenv(p.KeyEnv) != "",
			Local: hasTag(p.ComplianceTags, LocalTag), Models: n})
	}
	auto, rest := o.autoRows(provs, models)
	var noWindow []string
	for _, a := range auto {
		if a.NoWindow {
			noWindow = append(noWindow, a.ID)
		}
	}
	autoContext := 0
	if o.AutoContext != nil {
		autoContext = o.AutoContext()
	}
	render(w, "providers", map[string]any{"AutoContext": autoContext, "NoWindow": noWindow, "Providers": rows, "Models": models, "Auto": auto, "Rest": rest, "Notice": r.URL.Query().Get("notice")})
}

func (o *Options) providerAdd(w http.ResponseWriter, r *http.Request) {
	p := providercfg.Provider{
		ID:      r.FormValue("id"),
		Name:    strings.TrimSpace(r.FormValue("name")),
		BaseURL: strings.TrimRight(strings.TrimSpace(r.FormValue("base_url")), "/"),
		KeyEnv:  strings.TrimSpace(r.FormValue("key_env")),
	}
	if err := p.Validate(); err != nil {
		back(w, r, "/providers", err.Error())
		return
	}
	if existing, _ := o.History.LoadRosterProviders(); existing != nil {
		for _, e := range existing {
			if e.ID == p.ID {
				p.ComplianceTags = e.ComplianceTags
			}
		}
	}
	if err := o.History.UpsertRosterProvider(p); err != nil {
		back(w, r, "/providers", "could not save: "+err.Error())
		return
	}
	o.afterChange(w, r, "/providers/served?provider="+url.QueryEscape(p.ID), "Provider "+p.ID+" saved. Add the models agents may use.")
}

func (o *Options) providerDelete(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	models, _ := o.History.LoadRosterModels()
	for _, m := range models {
		if m.ProviderID == id {
			_ = o.History.DeleteRosterModel(m.ID)
			_ = o.dropFromAuto(m.ID)
		}
	}
	if err := o.History.DeleteRosterProvider(id); err != nil {
		back(w, r, "/providers", "could not delete: "+err.Error())
		return
	}
	o.afterChange(w, r, "/providers", "Provider "+id+" and its models removed.")
}

func (o *Options) providerLocal(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	on := r.FormValue("local") == "on"
	provs, _ := o.History.LoadRosterProviders()
	for _, p := range provs {
		if p.ID != id {
			continue
		}
		var tags []string
		for _, t := range p.ComplianceTags {
			if t != LocalTag {
				tags = append(tags, t)
			}
		}
		if on {
			tags = append(tags, LocalTag)
		}
		p.ComplianceTags = tags
		if err := o.History.UpsertRosterProvider(p); err != nil {
			back(w, r, "/providers", "could not save: "+err.Error())
			return
		}
		o.afterChange(w, r, "/providers", "Provider "+id+" updated.")
		return
	}
	back(w, r, "/providers", "no provider "+id)
}

// servedPage lists the models a provider says it serves, each with a button
// that makes it routable under ModelID.
func (o *Options) servedPage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("provider")
	var prov *providercfg.Provider
	provs, _ := o.History.LoadRosterProviders()
	for i := range provs {
		if provs[i].ID == id {
			prov = &provs[i]
		}
	}
	if prov == nil {
		back(w, r, "/providers", "no provider "+id)
		return
	}
	have := map[string]bool{}
	models, _ := o.History.LoadRosterModels()
	for _, m := range models {
		have[m.ID] = true
	}
	served, err := o.fetchServed(r.Context(), *prov)
	type row struct {
		ProviderModelID, ID string
		Context             int
		Added               bool
	}
	var rows []row
	for _, s := range served {
		mid := ModelID(prov.ID, s.ID)
		rows = append(rows, row{ProviderModelID: s.ID, ID: mid, Context: s.Context, Added: have[mid]})
	}
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	render(w, "served", map[string]any{"Provider": prov, "Rows": rows, "Error": errText, "Notice": r.URL.Query().Get("notice")})
}

func (o *Options) fetchServed(ctx context.Context, p providercfg.Provider) ([]servedModel, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	if p.KeyEnv != "" {
		key := o.getenv(p.KeyEnv)
		if key == "" {
			return nil, fmt.Errorf("%s is not set in this server's environment", p.KeyEnv)
		}
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := o.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach %s: %w", p.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s/models answered %d", p.BaseURL, resp.StatusCode)
	}
	var v struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&v); err != nil {
		return nil, fmt.Errorf("the model list could not be read: %w", err)
	}
	var out []servedModel
	for _, d := range v.Data {
		if id, _ := d["id"].(string); id != "" {
			out = append(out, servedModel{ID: id, Context: contextOf(d)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (o *Options) modelAdd(w http.ResponseWriter, r *http.Request) {
	pid := strings.TrimSpace(r.FormValue("provider_id"))
	pmid := strings.TrimSpace(r.FormValue("provider_model_id"))
	m := providercfg.Model{ID: ModelID(pid, pmid), ProviderID: pid, ProviderModelID: pmid, Tier: "balanced", Enabled: true}
	if err := m.Validate(); err != nil {
		back(w, r, "/providers/served?provider="+url.QueryEscape(pid), err.Error())
		return
	}
	if err := o.History.UpsertRosterModel(m); err != nil {
		back(w, r, "/providers/served?provider="+url.QueryEscape(pid), "could not save: "+err.Error())
		return
	}
	o.readContext(r.Context(), m.ID)
	o.afterChange(w, r, "/providers/served?provider="+url.QueryEscape(pid), "Agents can now use "+m.ID+".")
}

func (o *Options) modelDelete(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	if err := o.History.DeleteRosterModel(id); err != nil {
		back(w, r, "/providers", "could not delete: "+err.Error())
		return
	}
	_ = o.dropFromAuto(id)
	o.afterChange(w, r, "/providers", "Model "+id+" removed.")
}

// afterChange applies a roster change live, then goes to next.
func (o *Options) afterChange(w http.ResponseWriter, r *http.Request, next, notice string) {
	if err := o.reload(r.Context()); err != nil {
		notice += " It applies after a restart: " + err.Error()
	}
	back(w, r, next, notice)
}

func (o *Options) keysPage(w http.ResponseWriter, r *http.Request) {
	keys, err := o.KeyManager.List()
	sort.Slice(keys, func(i, j int) bool { return keys[i].CreatedAt.After(keys[j].CreatedAt) })
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	render(w, "keys", map[string]any{"Keys": keys, "Error": errText, "Notice": r.URL.Query().Get("notice")})
}

// keyMint gives a guest a key. The guest's name is the tenant, which is what
// usage is counted by. The key can call models and nothing else.
func (o *Options) keyMint(w http.ResponseWriter, r *http.Request) {
	guest := strings.TrimSpace(r.FormValue("guest"))
	plaintext, rec, err := o.KeyManager.Mint(apikeys.MintRequest{
		TenantID: guest, ProjectID: "agents", Role: "user",
		Scopes: []string{"chat:completions"}, Actor: "admin",
	})
	if err != nil {
		back(w, r, "/keys", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "minted", map[string]any{"Key": plaintext, "Rec": rec})
}

func (o *Options) keyRevoke(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("key_id")
	ok, err := o.KeyManager.Revoke(id, "admin")
	switch {
	case err != nil:
		back(w, r, "/keys", err.Error())
	case !ok:
		back(w, r, "/keys", "no active key "+id)
	default:
		back(w, r, "/keys", "Key "+id+" revoked. It stops working at once.")
	}
}

func (o *Options) usagePage(w http.ResponseWriter, r *http.Request) {
	render(w, "usage", map[string]any{
		"Tenants": o.History.ByTenant(),
		"Models":  o.History.ByModel(),
		"Total":   o.History.TotalRequests(),
	})
}

func (o *Options) healthPage(w http.ResponseWriter, r *http.Request) {
	provs, _ := o.History.LoadRosterProviders()
	models, _ := o.History.LoadRosterModels()
	type row struct {
		ID          string
		Health      float64
		CircuitOpen bool
		KeyPresent  bool
	}
	var rows []row
	scores := map[string]float64{}
	if o.Health != nil {
		scores = o.Health.Providers()
	}
	for _, p := range providercfg.SortByID(provs) {
		h, seen := scores[p.ID]
		if !seen {
			h = 1
		}
		open := o.Health != nil && o.Health.CircuitOpen(p.ID)
		rows = append(rows, row{ID: p.ID, Health: h, CircuitOpen: open, KeyPresent: p.KeyEnv == "" || o.getenv(p.KeyEnv) != ""})
	}
	render(w, "health", map[string]any{"Version": o.Version, "Providers": rows, "Models": len(models), "Requests": o.History.TotalRequests()})
}

func hasTag(tags []string, t string) bool {
	for _, x := range tags {
		if x == t {
			return true
		}
	}
	return false
}

func back(w http.ResponseWriter, r *http.Request, path, notice string) {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	http.Redirect(w, r, path+sep+"notice="+url.QueryEscape(notice), http.StatusSeeOther)
}
