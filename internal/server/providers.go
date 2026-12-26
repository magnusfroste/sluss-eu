package server

import (
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/magnusfroste/sluss/internal/audit"
	"github.com/magnusfroste/sluss/internal/engine"
	"github.com/magnusfroste/sluss/internal/health"
	"github.com/magnusfroste/sluss/internal/policy"
	"github.com/magnusfroste/sluss/internal/providercfg"
)

// ProvidersOptions configures the providers admin page and its CRUD endpoints.
// After ISSUE-072 the providers page is a slim connection layer (like LiteLLM's
// "LLM Credentials"): base_url + key_env only. Models live on the Models page.
type ProvidersOptions struct {
	Engine  *engine.Engine // for the active registry snapshot
	Health  *health.Tracker
	Logger  *slog.Logger
	Version string
	// Roster, when set (a data dir is configured), is the SQLite-backed source of
	// truth for provider connections (ISSUE-073). It enables add/delete of custom
	// providers. Nil (no data dir) → the providers page is read-only.
	Roster providercfg.RosterStore
	// Reloader applies edits live (ISSUE-115); nil → restart to apply.
	Reloader *RosterReloader
	// Cache supplies the active policy so the risk register (ISSUE-093) can show
	// which tags the policy requires — and warn when no provider carries one.
	Cache *policy.Cache
	// Auditor records tag changes (supply-chain facts policy routes on).
	Auditor audit.Sink
}

// riskRegisterTag is one entry of the curated supply-chain vocabulary
// (ISSUE-093 pt 4). Tags are facts the OPERATOR asserts about a provider —
// the router never claims them on its own — and policy rules require/deny them.
type riskRegisterTag struct{ Tag, Desc string }

var riskRegisterTags = []riskRegisterTag{
	{"local", "Stays in the house — on-prem/VPC endpoint, no external egress."},
	{"air-gapped", "No internet path at all — the strictest class."},
	{"eu-resident", "Processing inside the EU (residency / data-transfer posture)."},
	{"dpa-signed", "A signed data-processing agreement is on file."},
	{"iso27001", "Provider holds a current ISO 27001 certification."},
	{"soc2", "Provider holds a current SOC 2 report."},
	{"no-train", "Contract states your data is never used for model training."},
	{"subprocessors-vetted", "The provider's sub-processors are reviewed and listed."},
}

func isCuratedTag(tag string) bool {
	for _, t := range riskRegisterTags {
		if t.Tag == tag {
			return true
		}
	}
	return false
}

type providerView struct {
	ID        string
	Name      string
	BaseURL   string
	KeyEnv    string
	KeySet    bool
	Status    string
	Health    float64
	HasHealth bool
	Deletable bool
	Pending   bool
	Synced    bool     // prices for this connection's models are synced (openrouter)
	ModelN    int      // number of routable models referencing this connection
	Tags      []string // compliance/residency tags (ISSUE-078)
}

func (o ProvidersOptions) crudEnabled() bool { return o.Roster != nil }

// buildProviderViews assembles the live registry providers plus any config
// providers not yet applied (pending restart).
func (o ProvidersOptions) buildProviderViews() []providerView {
	custom := map[string]bool{}
	if o.Roster != nil {
		if cps, err := o.Roster.LoadRosterProviders(); err == nil {
			for _, c := range cps {
				custom[c.ID] = true
			}
		}
	}
	var healthMap map[string]float64
	if o.Health != nil {
		healthMap = o.Health.Providers()
	}
	inRegistry := map[string]bool{}
	var views []providerView
	if o.Engine != nil && o.Engine.Registry != nil {
		if snap, err := o.Engine.Registry.Active(); err == nil {
			for _, p := range snap.Providers() {
				inRegistry[p.ID] = true
				pv := providerView{
					ID: p.ID, Name: p.Name, BaseURL: p.BaseURL, KeyEnv: p.AuthSecretRef,
					Status: string(p.Status), Deletable: custom[p.ID], Synced: p.ID == "openrouter",
					ModelN: len(snap.ModelsForProvider(p.ID)),
					Tags:   p.ComplianceTags,
				}
				if p.AuthSecretRef != "" {
					pv.KeySet = os.Getenv(p.AuthSecretRef) != ""
				}
				if h, ok := healthMap[p.ID]; ok {
					pv.Health, pv.HasHealth = h, true
				}
				views = append(views, pv)
			}
		}
	}
	// Config providers not yet in the registry → pending restart.
	if o.Roster != nil {
		if cps, err := o.Roster.LoadRosterProviders(); err == nil {
			for _, c := range providercfg.SortByID(cps) {
				if inRegistry[c.ID] {
					continue
				}
				views = append(views, providerView{ID: c.ID, Name: c.Name, BaseURL: c.BaseURL, KeyEnv: c.KeyEnv,
					KeySet: strings.TrimSpace(os.Getenv(c.KeyEnv)) != "", Status: "pending", Deletable: true, Pending: true, Synced: c.ID == "openrouter",
					Tags: c.ComplianceTags})
			}
		}
	}
	return views
}

// registerRow is one provider row in the risk-register matrix.
type registerRow struct {
	ID, Name string
	Has      map[string]bool // curated tag → asserted
	Extra    string          // non-curated tags, comma-joined (kept verbatim)
	Editable bool
}

// buildRiskRegister assembles the matrix (roster is the editable source of
// truth; registry-only providers show read-only), the set of tags the active
// policy requires, and the required tags no provider carries (fail-closed gap).
func (o ProvidersOptions) buildRiskRegister(views []providerView) (rows []registerRow, required map[string]bool, missing []string) {
	// The register edits the ROSTER (source of truth) — a just-saved tag shows
	// immediately even though routing picks it up on restart (the card says so).
	rosterTags := map[string][]string{}
	if o.Roster != nil {
		if ps, err := o.Roster.LoadRosterProviders(); err == nil {
			for _, p := range ps {
				rosterTags[p.ID] = p.ComplianceTags
			}
		}
	}
	covered := map[string]bool{}
	for _, v := range views {
		tags, inRoster := rosterTags[v.ID]
		if !inRoster {
			tags = v.Tags // registry-only provider: read-only live tags
		}
		row := registerRow{ID: v.ID, Name: v.Name, Has: map[string]bool{}, Editable: inRoster && o.crudEnabled()}
		var extra []string
		for _, t := range tags {
			covered[t] = true
			if isCuratedTag(t) {
				row.Has[t] = true
			} else {
				extra = append(extra, t)
			}
		}
		row.Extra = strings.Join(extra, ", ")
		rows = append(rows, row)
	}
	required = map[string]bool{}
	if o.Cache != nil {
		if p, ok := o.Cache.Active(policy.Scope{}); ok {
			for _, t := range p.RequiredProviderTags() {
				required[t] = true
				if !covered[t] {
					missing = append(missing, t)
				}
			}
		}
	}
	sort.Strings(missing)
	return rows, required, missing
}

// ProvidersPageHandler renders the providers admin page.
func ProvidersPageHandler(opts ProvidersOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		views := opts.buildProviderViews()
		rows, required, missing := opts.buildRiskRegister(views)
		data := struct {
			Version   string
			Providers []providerView
			CRUD      bool
			Notice    string
			Error     string
			RiskTags  []riskRegisterTag
			Register  []registerRow
			Required  map[string]bool
			Missing   []string
			Live      bool // edits apply without a restart (ISSUE-115)
		}{opts.Version, views, opts.crudEnabled(),
			r.URL.Query().Get("ok"), r.URL.Query().Get("err"),
			riskRegisterTags, rows, required, missing, opts.Reloader != nil}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := providersTmpl.Execute(w, data); err != nil {
			if opts.Logger != nil {
				opts.Logger.Error("providers page render failed", "err", err)
			}
			http.Error(w, "providers render error", http.StatusInternalServerError)
		}
	}
}

// RiskRegisterPageHandler renders the supply-chain risk register on its own
// page: curated compliance facts per provider (what the CISO asserts) and the
// tags the active policy requires. Connections stay on Providers — different
// question, different owner.
func RiskRegisterPageHandler(opts ProvidersOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		views := opts.buildProviderViews()
		rows, required, missing := opts.buildRiskRegister(views)
		data := struct {
			Notice   string
			Error    string
			RiskTags []riskRegisterTag
			Register []registerRow
			Required map[string]bool
			Missing  []string
			Live     bool
		}{r.URL.Query().Get("ok"), r.URL.Query().Get("err"),
			riskRegisterTags, rows, required, missing, opts.Reloader != nil}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := riskTmpl.Execute(w, data); err != nil {
			if opts.Logger != nil {
				opts.Logger.Error("risk register render failed", "err", err)
			}
			http.Error(w, "risk register render error", http.StatusInternalServerError)
		}
	}
}

func redirectRisk(w http.ResponseWriter, r *http.Request, ok, errMsg string) {
	u := "/router/risk"
	if ok != "" {
		u += "?ok=" + urlQueryEscape(ok)
	} else if errMsg != "" {
		u += "?err=" + urlQueryEscape(errMsg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}

// ProvidersTagsHandler updates a provider's compliance tags from the risk
// register (curated checkboxes + free-text extras). Audited: the tags are
// supply-chain assertions policy routes on.
func ProvidersTagsHandler(opts ProvidersOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if opts.Roster == nil {
			redirectRisk(w, r, "", "roster is read-only (no data dir configured)")
			return
		}
		if err := r.ParseForm(); err != nil {
			redirectRisk(w, r, "", "invalid form")
			return
		}
		id := strings.TrimSpace(r.FormValue("id"))
		ps, err := opts.Roster.LoadRosterProviders()
		if err != nil {
			redirectRisk(w, r, "", "load roster: "+err.Error())
			return
		}
		var target *providercfg.Provider
		for i := range ps {
			if ps[i].ID == id {
				target = &ps[i]
				break
			}
		}
		if target == nil {
			redirectRisk(w, r, "", "unknown provider "+id)
			return
		}
		var tags []string
		for _, t := range r.Form["tag"] {
			if isCuratedTag(t) {
				tags = append(tags, t)
			}
		}
		tags = append(tags, providercfg.ParseTags(r.FormValue("extra_tags"))...)
		target.ComplianceTags = tags
		if err := opts.Roster.UpsertRosterProvider(*target); err != nil {
			redirectRisk(w, r, "", "save: "+err.Error())
			return
		}
		audit.Record(r.Context(), opts.Auditor, audit.Entry{
			Action: audit.ActionProviderTags,
			Actor:  AdminUserFromContext(r.Context()),
			Target: id,
			Reason: "compliance tags set to [" + strings.Join(tags, ", ") + "]",
		})
		okMsg, errMsg := applyRosterEdit(r.Context(), opts.Reloader, AdminUserFromContext(r.Context()), "Tags updated for "+id)
		redirectRisk(w, r, okMsg, errMsg)
	}
}

// ProvidersAddHandler upserts a provider connection from the add form.
func ProvidersAddHandler(opts ProvidersOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			redirectProviders(w, r, "", "invalid form")
			return
		}
		p := providercfg.Provider{
			ID:             r.FormValue("id"),
			Name:           r.FormValue("name"),
			BaseURL:        strings.TrimSpace(r.FormValue("base_url")),
			KeyEnv:         strings.TrimSpace(r.FormValue("key_env")),
			ComplianceTags: providercfg.ParseTags(r.FormValue("compliance_tags")),
		}
		if err := p.Validate(); err != nil {
			redirectProviders(w, r, "", err.Error())
			return
		}
		if opts.Roster == nil {
			redirectProviders(w, r, "", "roster is read-only (no data dir configured)")
			return
		}
		if err := opts.Roster.UpsertRosterProvider(p); err != nil {
			redirectProviders(w, r, "", "save: "+err.Error())
			return
		}
		okMsg, errMsg := applyRosterEdit(r.Context(), opts.Reloader, AdminUserFromContext(r.Context()), "Provider "+p.ID+" saved")
		redirectProviders(w, r, okMsg, errMsg)
	}
}

// ProvidersDeleteHandler removes a provider connection by id.
func ProvidersDeleteHandler(opts ProvidersOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		id := r.FormValue("id")
		if opts.Roster == nil {
			redirectProviders(w, r, "", "roster is read-only (no data dir configured)")
			return
		}
		if err := opts.Roster.DeleteRosterProvider(id); err != nil {
			redirectProviders(w, r, "", "save: "+err.Error())
			return
		}
		okMsg, errMsg := applyRosterEdit(r.Context(), opts.Reloader, AdminUserFromContext(r.Context()), "Provider "+id+" removed")
		redirectProviders(w, r, okMsg, errMsg)
	}
}

func redirectProviders(w http.ResponseWriter, r *http.Request, ok, errMsg string) {
	u := "/router/providers"
	if ok != "" {
		u += "?ok=" + urlQueryEscape(ok)
	} else if errMsg != "" {
		u += "?err=" + urlQueryEscape(errMsg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}

func urlQueryEscape(s string) string {
	return strings.NewReplacer(" ", "%20", "&", "%26", "?", "%3F", "\n", " ", "\"", "%22", "<", "", ">", "").Replace(s)
}

var providersTmpl = template.Must(template.New("providers").Funcs(template.FuncMap{
	"adminCSS":  adminCSSFunc,
	"adminNav":  adminNavFunc,
	"dsHead":    dsHeadFunc,
	"healthPct": func(v float64) string { return fmt.Sprintf("%.0f%%", v*100) },
	"advJS":     advancedScriptFunc,
}).Parse(providersHTML))

const providersHTML = `<!doctype html>
<html lang="en"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sluss — Providers</title>
<style>
  {{adminCSS}}
  *,*::before,*::after{box-sizing:border-box}
  body{margin:0;background:#081328;color:#e8eef7;font-family:"IBM Plex Sans",system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
  header{padding:20px 26px;border-bottom:1px solid #22324f}
  h1{font-size:1.3rem;margin:0}
  .sub{color:#8fa1bf;font-size:.85rem;margin-top:4px}
  .wrap{padding:26px 32px;display:flex;flex-direction:column;gap:18px}
  .card{background:#101c34;border:1px solid #22324f;border-radius:12px;overflow:hidden}
  .card.pending{border-color:#4a3a12}
  .chead{display:flex;align-items:center;gap:12px;flex-wrap:wrap;padding:16px 20px}
  .pname{font-weight:700;font-size:1.05rem}
  .purl{font-family:ui-monospace,Menlo,monospace;color:#8fa1bf;font-size:12.5px}
  .spacer{flex:1}
  .tag{font-size:12px;font-weight:600;padding:3px 10px;border-radius:999px;font-family:ui-monospace,Menlo,monospace}
  .tag.ok{background:#13351f;color:#4fd08a}.tag.bad{background:#361525;color:#f07ab0}
  .tag.warn{background:#33290f;color:#f4b740}.tag.neutral{background:#16233c;color:#9db4dc}
  a.tag.neutral{text-decoration:none}
  .note{color:#8fa1bf;font-size:13px;line-height:1.6;background:#101c34;border:1px dashed #22324f;border-radius:10px;padding:16px 20px}
  .note b{color:#e8eef7}
  .banner{padding:12px 18px;border-radius:10px;font-size:13.5px}
  .banner.ok{background:#13351f;color:#8ff0bf;border:1px solid #1f5c38}
  .banner.err{background:#361525;color:#ffb4d4;border:1px solid #5c1f3a}
  .empty{color:#64748b;padding:1.2rem 20px;text-align:center}
  form.addf{background:#101c34;border:1px solid #22324f;border-radius:12px;padding:20px;max-width:1100px}
  form.addf h2{margin:0 0 14px;font-size:1rem}
  .grid{display:grid;grid-template-columns:1fr 1fr;gap:12px}
  label{display:block;font-size:12px;color:#8fa1bf;margin-bottom:5px}
  input{width:100%;background:#081328;border:1px solid #22324f;color:#e8eef7;border-radius:8px;
    padding:10px 12px;font-size:13.5px;font-family:inherit;outline:none}
  input:focus{border-color:#fad100}
  .full{grid-column:1 / -1}
  .btn{background:#fad100;color:#081328;border:0;border-radius:8px;padding:10px 18px;font-weight:700;font-size:14px;cursor:pointer}
  .btn.del{background:transparent;color:#f07ab0;border:1px solid #4a1c33;padding:5px 12px;font-size:12px}
  .btn.sm{padding:5px 14px;font-size:12px}
  .pacts{display:inline-flex;gap:8px;align-items:center;white-space:nowrap}
  .btn.del:hover{background:#2a1424}
  .rcard{background:#101c34;border:1px solid #22324f;border-radius:12px;padding:18px 20px}
  .rnote{color:#8fa1bf;font-size:13px;line-height:1.6;margin-bottom:10px}
  .rnote b{color:#e8eef7}
  .rwarn{background:#33270e;border:1px solid #7a5a1f;color:#f4d38a;border-radius:10px;padding:11px 14px;font-size:13px;margin-bottom:12px}
  .rtab{border-collapse:collapse;font-size:13px;min-width:100%}
  .rtab th{color:#8fa1bf;font-size:10.5px;letter-spacing:.03em;text-transform:uppercase;font-weight:600;
    padding:8px 6px;text-align:center;border-bottom:1px solid #22324f;cursor:help;vertical-align:bottom}
  .rtab td{padding:8px 6px;text-align:center;border-bottom:1px solid #17253f}
  .rtab tbody tr:last-child td{border-bottom:none}
  .rtab .req{color:#f4b740;font-size:10px;letter-spacing:.03em;margin-top:2px}
.phead{display:flex;gap:16px;align-items:center;justify-content:space-between;flex-wrap:wrap;margin-bottom:14px}
.psub{color:#b7c4dc;font-size:.92rem;line-height:1.55;max-width:70ch}
.btn.ghost{background:transparent;color:#e8eef7;border:1px solid #2c4066}
.mono{font-family:ui-monospace,Menlo,monospace;font-size:.88em}
.ptest{margin-top:10px;padding:10px 12px;background:#0b1528;border:1px solid #22324f;border-radius:8px;font-size:.84rem;line-height:1.55}
.ptest .ok{color:#4ade80}.ptest .bad{color:#f87171}.ptest .warn{color:#f4b740}.ptest .mono{font-family:ui-monospace,Menlo,monospace}
</style></head>
<body>
<div class="tk-shell">
{{adminNav "providers"}}
<div class="tk-main">
{{dsHead "providers" "Providers" "The services and servers your models run on. Test a connection, or add one."}}
<div class="wrap">
  {{if .Notice}}<div class="banner ok">{{.Notice}}</div>{{end}}
  {{if .Error}}<div class="banner err">{{.Error}}</div>{{end}}
  <div class="phead">
    <div class="psub">A provider is a connection to a service or to a server of your own. A server you tag <b>local</b> counts as your own hardware, and rules can keep data there.</div>
    {{if .CRUD}}<button class="btn" type="button" style="margin:0" onclick="openProvider()">Add a connection</button>{{end}}
  </div>
  {{range .Providers}}
  <div class="card{{if .Pending}} pending{{end}}">
    <div class="chead">
      <span class="pname">{{.Name}}</span>
      <span class="purl">{{.BaseURL}}</span>
      <span class="spacer"></span>
      {{if .Pending}}<span class="tag warn" title="This connection is saved and starts working at the next restart.">Starts at next restart</span>{{end}}
      {{if .KeyEnv}}
        {{if .KeySet}}<span class="tag ok" title="The key is read from {{.KeyEnv}} in the server's environment.">Key in place</span>
        {{else}}<span class="tag bad" title="Whoever runs the server sets {{.KeyEnv}} in its environment and restarts.">No key yet</span>{{end}}
      {{else}}<span class="tag neutral">No key needed</span>{{end}}
      {{if .HasHealth}}<span class="tag {{if ge .Health 0.9}}ok{{else if ge .Health 0.5}}warn{{else}}bad{{end}}" title="Share of successful calls in recent live traffic — passive. Press Test for a live check now.">{{healthPct .Health}} of recent calls worked</span>{{end}}
      {{range .Tags}}<span class="tag neutral">{{.}}</span>{{end}}
      <a class="tag neutral" href="/router/models">{{.ModelN}} {{if eq .ModelN 1}}model{{else}}models{{end}}</a>
      <button class="btn sm" type="button" style="margin:0" onclick="testProvider(this)" data-id="{{.ID}}" title="Ask this provider which models it serves, then send each model routed to it a 1-token request — the same call a real request makes.">Test</button>
      {{if and .Deletable $.CRUD}}
      <span class="pacts">
      <button class="btn sm" type="button" style="margin:0" onclick="editProvider(this)" data-id="{{.ID}}" data-name="{{.Name}}" data-url="{{.BaseURL}}" data-key="{{.KeyEnv}}" data-tags="{{range $i, $t := .Tags}}{{if $i}}, {{end}}{{$t}}{{end}}">Edit</button>
      <form method="post" action="/router/providers/delete" onsubmit="return confirm('Remove {{.ID}}?')" style="margin:0">
        <input type="hidden" name="id" value="{{.ID}}">
        <button class="btn del" type="submit">Remove</button>
      </form>
      </span>
      {{end}}
    </div>
    <div class="ptest" id="pt-{{.ID}}" hidden></div>
  </div>
  {{else}}
  <div class="empty">No providers configured.</div>
  {{end}}

  {{if .Missing}}<div class="rwarn">Your rules require {{range $i, $t := .Missing}}{{if $i}}, {{end}}<b>{{$t}}</b>{{end}}, and no provider has {{if eq (len .Missing) 1}}it{{else}}them{{end}}. Questions those rules match are refused until a provider is given the tag on the <a href="/router/risk" style="color:#f4d38a">Risk register</a>.</div>{{end}}

  <details class="ds-adv" data-adv="providers">
    <summary>Advanced <small>where keys come from, prices, tags</small></summary>
    <div class="ds-adv-body">
      <div class="card">
        <h2 style="margin:0 0 8px;font-size:1rem">Where each key comes from</h2>
        <div class="psub" style="margin-bottom:10px">Keys are never typed here and never stored by Sluss. Whoever runs the server puts each key in the server's environment, under the name below{{if .Live}}; a new key needs a restart, because the environment is read at start. Addresses, tags and models apply at once.{{else}}, and restarts.{{end}}</div>
        <table class="rtab" style="text-align:left">
          <thead><tr><th style="text-align:left">Provider</th><th style="text-align:left">Address</th><th style="text-align:left">Key is read from</th><th style="text-align:left">Prices</th><th style="text-align:left">State</th></tr></thead>
          <tbody>
          {{range .Providers}}<tr><td style="text-align:left">{{.Name}}</td><td style="text-align:left" class="mono">{{.BaseURL}}</td><td style="text-align:left" class="mono">{{if .KeyEnv}}{{.KeyEnv}}{{else}}—{{end}}</td><td style="text-align:left">{{if .Synced}}fetched from the provider{{else}}set by hand{{end}}</td><td style="text-align:left">{{.Status}}</td></tr>
          {{end}}</tbody>
        </table>
      </div>
      <div class="card">
        <h2 style="margin:0 0 8px;font-size:1rem">A model of your own</h2>
        <div class="psub">Add its address like any provider and give it the tag <span class="mono">local</span> (<span class="mono">private</span>, <span class="mono">on-prem</span>, <span class="mono">self-hosted</span> and <span class="mono">air-gapped</span> count the same). Then add the model on <a href="/router/models" style="color:#7fd3ff">Models</a>. What you state about each provider, such as a signed agreement or where it stores data, is kept on the <a href="/router/risk" style="color:#7fd3ff">Risk register</a>, and rules can require those tags.</div>
      </div>
    </div>
  </details>

  {{if .CRUD}}
  <dialog class="ds-dialog" id="provdlg" style="max-width:640px">
  <form method="post" action="/router/providers" id="provform">
    <h2 id="provh">Add a connection</h2>
    <p id="provhint" style="display:none;font-size:.82rem;color:#8fa1bf;margin:4px 0 10px">Saving replaces this connection's address, key name and tags. {{if .Live}}It applies at once.{{else}}It applies at the next restart.{{end}}</p>
    <div class="grid" style="margin-top:12px">
      <div><label>Short name (a–z, 0–9)</label><input name="id" id="prov_id" placeholder="zai" required></div>
      <div><label>Name shown</label><input name="name" id="prov_name" placeholder="Z.ai"></div>
      <div class="full"><label>Address (OpenAI-compatible)</label><input name="base_url" id="prov_url" placeholder="https://api.z.ai/api/coding/paas/v4" required></div>
      <div class="full"><label>Name of the environment variable that holds the key. Leave empty for a server that needs no key.</label><input name="key_env" id="prov_key" placeholder="ZAI_API_KEY"></div>
      <div class="full"><label>Tags, comma-separated. <b>local</b> for a server of your own; others such as eu-resident or dpa-signed if your rules use them.</label><input name="compliance_tags" id="prov_tags" placeholder="local"></div>
    </div>
    <div style="margin-top:16px;display:flex;gap:10px;justify-content:flex-end"><button class="btn ghost" type="button" style="margin:0" onclick="closeProvider()">Cancel</button><button class="btn" type="submit" id="provsave" style="margin:0">Save connection</button></div>
  </form>
  </dialog>
  <script>
  function useSlug(b,pid){b.disabled=true;b.textContent='Switching…';
    fetch('/router/models/slug',{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/x-www-form-urlencoded'},body:'id='+encodeURIComponent(b.dataset.model)+'&slug='+encodeURIComponent(b.dataset.slug)})
    .then(function(r){return r.json()}).then(function(j){if(j.error){b.textContent=j.error;return}
      var t=document.querySelector('button[data-id="'+pid+'"][onclick^="testProvider"]');if(t)testProvider(t);});}
  function testProvider(b){var id=b.dataset.id,box=document.getElementById('pt-'+id);box.hidden=false;box.textContent='Testing '+id+'…';b.disabled=true;
    fetch('/router/providers/test',{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/x-www-form-urlencoded'},body:'id='+encodeURIComponent(id)})
    .then(function(r){return r.json()}).then(function(j){var h='';
      var e=function(s){return String(s==null?'':s).replace(/[&<>"]/g,function(c){return{'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]})};
      var routed=(j.models||[]).map(function(m){return m.model_id});
      if(j.served_error){h+='<div class="warn">Model list: '+e(j.served_error)+'</div>'}
      else if(j.served){h+='<div>Serves:</div>';j.served.forEach(function(s){var inuse=(j.models||[]).some(function(m){return m.slug===s});
        h+='<div style="margin-left:12px"><span class="mono">'+e(s)+'</span>'+(inuse?' <span class="ok">in use</span>':(routed.length===1?' <button class="btn sm" type="button" style="margin:0 0 0 6px" data-model="'+e(routed[0])+'" data-slug="'+e(s)+'" onclick="useSlug(this,\''+e(id)+'\')">Use this for '+e(routed[0])+'</button>':''))+'</div>'});}
      (j.models||[]).forEach(function(m){h+='<div>'+(m.ok?'<span class="ok">✓</span>':'<span class="bad">✗</span>')+' <b>'+e(m.model_id)+'</b> <span class="mono">'+e(m.slug)+'</span> · '+e(m.latency_ms)+' ms'+(m.ok?'':' — '+e(m.status||'')+' '+e(m.diagnosis||m.error||''))+'</div>'});
      if(!(j.models||[]).length){h+='<div class="warn">No models are routed to this provider.</div>'}
      if((j.missing||[]).length){h+='<div class="bad">Registered here but not served there: <span class="mono">'+e(j.missing.join(', '))+'</span> — the model was renamed or unloaded on the provider. Update the model\'s slug on <a href="/router/models" style="color:#7fd3ff">Models</a>.</div>'}
      box.innerHTML=h;}).catch(function(err){box.textContent='Test failed: '+err}).finally(function(){b.disabled=false});}
  function openProvider(){resetProvider();document.getElementById('provdlg').showModal();document.getElementById('prov_id').focus();}
  function closeProvider(){document.getElementById('provdlg').close();resetProvider();}
  function editProvider(b){var d=b.dataset;
    document.getElementById('prov_id').value=d.id;document.getElementById('prov_id').readOnly=true;
    document.getElementById('prov_name').value=d.name;document.getElementById('prov_url').value=d.url;
    document.getElementById('prov_key').value=d.key;document.getElementById('prov_tags').value=d.tags;
    document.getElementById('provh').textContent='Edit '+d.name;document.getElementById('provsave').textContent='Save changes';
    document.getElementById('provhint').style.display='';
    document.getElementById('provdlg').showModal();document.getElementById('prov_url').focus();}
  function resetProvider(){var f=document.getElementById('provform');f.reset();document.getElementById('prov_id').readOnly=false;
    document.getElementById('provh').textContent='Add a connection';document.getElementById('provsave').textContent='Save connection';
    document.getElementById('provhint').style.display='none';}
  </script>
  {{end}}
</div>
</div>
</div>
{{advJS}}
</body></html>`

var riskTmpl = template.Must(template.New("risk").Funcs(template.FuncMap{
	"adminCSS": adminCSSFunc,
	"adminNav": adminNavFunc,
	"dsHead":   dsHeadFunc,
}).Parse(riskHTML))

const riskHTML = `<!doctype html>
<html lang="en"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sluss — Risk register</title>
<style>
  {{adminCSS}}
  *,*::before,*::after{box-sizing:border-box}
  body{margin:0;background:#081328;color:#e8eef7;font-family:"IBM Plex Sans",system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
  header{padding:20px 26px;border-bottom:1px solid #22324f}
  h1{font-size:1.3rem;margin:0}
  .sub{color:#8fa1bf;font-size:.85rem;margin-top:4px}
  .wrap{padding:26px 32px;display:flex;flex-direction:column;gap:18px}
  .card{background:#101c34;border:1px solid #22324f;border-radius:12px;overflow:hidden}
  .card.pending{border-color:#4a3a12}
  .chead{display:flex;align-items:center;gap:12px;flex-wrap:wrap;padding:16px 20px}
  .pname{font-weight:700;font-size:1.05rem}
  .purl{font-family:ui-monospace,Menlo,monospace;color:#8fa1bf;font-size:12.5px}
  .spacer{flex:1}
  .tag{font-size:12px;font-weight:600;padding:3px 10px;border-radius:999px;font-family:ui-monospace,Menlo,monospace}
  .tag.ok{background:#13351f;color:#4fd08a}.tag.bad{background:#361525;color:#f07ab0}
  .tag.warn{background:#33290f;color:#f4b740}.tag.neutral{background:#16233c;color:#9db4dc}
  a.tag.neutral{text-decoration:none}
  .note{color:#8fa1bf;font-size:13px;line-height:1.6;background:#101c34;border:1px dashed #22324f;border-radius:10px;padding:16px 20px}
  .note b{color:#e8eef7}
  .banner{padding:12px 18px;border-radius:10px;font-size:13.5px}
  .banner.ok{background:#13351f;color:#8ff0bf;border:1px solid #1f5c38}
  .banner.err{background:#361525;color:#ffb4d4;border:1px solid #5c1f3a}
  .empty{color:#64748b;padding:1.2rem 20px;text-align:center}
  form.addf{background:#101c34;border:1px solid #22324f;border-radius:12px;padding:20px;max-width:1100px}
  form.addf h2{margin:0 0 14px;font-size:1rem}
  .grid{display:grid;grid-template-columns:1fr 1fr;gap:12px}
  label{display:block;font-size:12px;color:#8fa1bf;margin-bottom:5px}
  input{width:100%;background:#081328;border:1px solid #22324f;color:#e8eef7;border-radius:8px;
    padding:10px 12px;font-size:13.5px;font-family:inherit;outline:none}
  input:focus{border-color:#fad100}
  .full{grid-column:1 / -1}
  .btn{background:#fad100;color:#081328;border:0;border-radius:8px;padding:10px 18px;font-weight:700;font-size:14px;cursor:pointer}
  .btn.del{background:transparent;color:#f07ab0;border:1px solid #4a1c33;padding:5px 12px;font-size:12px}
  .btn.del:hover{background:#2a1424}
  .rcard{background:#101c34;border:1px solid #22324f;border-radius:12px;padding:18px 20px}
  .rnote{color:#8fa1bf;font-size:13px;line-height:1.6;margin-bottom:10px}
  .rnote b{color:#e8eef7}
  .rwarn{background:#33270e;border:1px solid #7a5a1f;color:#f4d38a;border-radius:10px;padding:11px 14px;font-size:13px;margin-bottom:12px}
  .rtab{border-collapse:collapse;font-size:13px;min-width:100%}
  .rtab th{color:#8fa1bf;font-size:11px;letter-spacing:.04em;text-transform:uppercase;font-weight:600;
    padding:8px 10px;text-align:center;border-bottom:1px solid #22324f;cursor:help}
  .rtab td{padding:8px 10px;text-align:center;border-bottom:1px solid #17253f}
  .rtab tbody tr:last-child td{border-bottom:none}
  .rtab .req{color:#f4b740;font-size:10px;letter-spacing:.03em;margin-top:2px}
</style></head>
<body>
<div class="tk-shell">
{{adminNav "risk"}}
<div class="tk-main">
{{dsHead "risk" "Risk register" "What you have stated about each provider, for an auditor to read and for rules to require."}}
<div class="wrap">
  {{if .Notice}}<div class="banner ok">{{.Notice}}</div>{{end}}
  {{if .Error}}<div class="banner err">{{.Error}}</div>{{end}}
  <div class="rcard">
    <div class="rnote">What <b>you</b> have stated about each provider: a signed agreement, a certification, where data is stored. Sluss does not check these statements; it records them, and your rules can require them. A change here is written to the audit log and applies {{if .Live}}at once{{else}}at the next restart{{end}}.</div>
    {{if .Missing}}<div class="rwarn">Your rules require {{range $i, $t := .Missing}}{{if $i}}, {{end}}<b>{{$t}}</b>{{end}}, and no provider has {{if eq (len .Missing) 1}}it{{else}}them{{end}}. Questions those rules match are refused until a provider is given the tag.</div>{{end}}
    <div style="overflow-x:auto">
    <table class="rtab">
      <thead><tr><th style="text-align:left">Provider</th>
      {{range .RiskTags}}<th title="{{.Desc}}">{{.Tag}}{{if index $.Required .Tag}}<div class="req">required</div>{{end}}</th>{{end}}
      <th style="text-align:left">other tags</th><th></th></tr></thead>
      <tbody>
      {{range .Register}}
      <tr>
        {{if .Editable}}
        <td style="text-align:left;white-space:nowrap">{{.Name}}</td>
        {{$row := .}}{{range $.RiskTags}}<td><input form="tags-{{$row.ID}}" type="checkbox" name="tag" value="{{.Tag}}"{{if index $row.Has .Tag}} checked{{end}}></td>{{end}}
        <td><input form="tags-{{.ID}}" name="extra_tags" value="{{.Extra}}" placeholder="e.g. dev-only" style="width:110px;background:#081328;border:1px solid #22324f;color:#e8eef7;border-radius:6px;padding:4px 7px;font-size:12px"></td>
        <td><button form="tags-{{.ID}}" class="btn" style="padding:4px 12px;font-size:12px" type="submit">Save</button></td>
        {{else}}
        <td style="text-align:left;white-space:nowrap">{{.Name}} <span class="tag neutral">read-only</span></td>
        {{$row := .}}{{range $.RiskTags}}<td>{{if index $row.Has .Tag}}✓{{else}}—{{end}}</td>{{end}}
        <td>{{.Extra}}</td><td></td>
        {{end}}
      </tr>
      {{end}}
      </tbody>
    </table>
    </div>
    {{range .Register}}{{if .Editable}}<form id="tags-{{.ID}}" method="post" action="/router/providers/tags"><input type="hidden" name="id" value="{{.ID}}"></form>{{end}}{{end}}
  </div>

  <div class="note">Point at a column heading to see what it states. <b>local</b>, and <b>air-gapped</b> with it, mean the provider is your own hardware: rules that say <i>keep on own hardware</i> allow only those. A row marked read-only is set where the server is configured. Connections themselves are on <a href="/router/providers" style="color:#7fd3ff">Providers</a>.</div>
</div></div></div>
</body></html>`
