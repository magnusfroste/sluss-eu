package lite

import (
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"time"

	"github.com/magnusfroste/sluss/internal/server"
)

// One small stylesheet and one layout. The pages are lists with a name, its
// facts and quiet buttons; they follow the browser's light or dark setting and
// fold to one column on a phone. The bar has the colours of the Sluss mark.
const layout = `{{define "top"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} · Sluss-lite</title>
{{favicon}}
<style>
:root{color-scheme:light;--bg:#f5f6f8;--card:#fff;--fg:#1b1f24;--muted:#5b6470;--line:#dfe3e8;--accent:#0b62bd;--on:#fff;--bar:#c5dbf3;--ok:#1a7f4b;--warn:#955200;--bad:#b42318}
@media (prefers-color-scheme:dark){:root{color-scheme:dark;--bg:#111418;--card:#1a1e24;--fg:#e6e9ed;--muted:#9fa9b6;--line:#2e353e;--accent:#6bb0f5;--on:#0c1a2a;--bar:#25435f;--ok:#55c08a;--warn:#e5a84b;--bad:#f28a7f}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif}
header{background:#081328;color:#fff}header>div{max-width:960px;margin:0 auto;padding:0 16px;display:flex;flex-wrap:wrap;align-items:center;gap:0 28px}
header b{display:flex;align-items:center;gap:8px;font-size:16px;padding:12px 0}
nav{display:flex;gap:20px}nav a{color:#c3cbdb;text-decoration:none;padding:12px 0 9px;border-bottom:3px solid transparent}
nav a:hover{color:#fff}nav a[aria-current]{color:#fff;font-weight:600;border-color:#fad100}
main{max-width:960px;margin:0 auto;padding:24px 16px 32px}footer{max-width:960px;margin:0 auto;padding:0 16px 32px;color:var(--muted);font-size:13px}
h1{font-size:24px;line-height:1.2;margin:0 0 6px}h2{font-size:18px;line-height:1.3;margin:36px 0 8px}h2+p.lead{margin-top:-4px}
p.lead{color:var(--muted);margin:0 0 14px;max-width:76ch}a{color:var(--accent)}
code{font:13px ui-monospace,SFMono-Regular,Menlo,monospace;overflow-wrap:anywhere}
.notice,.error{background:var(--card);border:1px solid var(--accent);border-radius:8px;padding:10px 14px;margin:0 0 18px;overflow-wrap:anywhere}
.notice.warn{border-color:var(--warn)}.error{border-color:var(--bad)}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;margin:0 0 12px;padding:0;list-style:none}
.row{display:flex;flex-wrap:wrap;align-items:center;gap:8px 20px;padding:12px 16px;border-top:1px solid var(--line)}.row:first-child{border-top:0}
.who{flex:1 1 250px;min-width:0}.who b,.who b code{font-weight:600}.who b code{font-size:14px}.sub{display:block;color:var(--muted);font-size:13px;overflow-wrap:anywhere}
.fact{flex:0 0 190px;font-size:14px}.do{display:flex;flex-wrap:wrap;gap:6px}.act{justify-content:flex-end;min-width:var(--act,80px)}.state{font-size:14px}
.place{flex:none;width:28px;height:28px;border-radius:50%;display:grid;place-items:center;font-weight:600;font-size:14px;border:1px solid var(--line);color:var(--muted)}
.first .place{background:var(--accent);border-color:var(--accent);color:var(--on)}
.state::before{content:"";display:inline-block;width:8px;height:8px;border-radius:50%;background:currentColor;margin-right:7px;vertical-align:1px}
.ok{color:var(--ok)}.warn{color:var(--warn)}.bad{color:var(--bad)}.muted{color:var(--muted)}
.tag{display:inline-block;font-size:12px;line-height:18px;padding:0 7px;border:1px solid var(--line);border-radius:9px;color:var(--muted);white-space:nowrap}
.foot{padding:12px 16px;border-top:1px solid var(--line);color:var(--muted);font-size:14px}
form{margin:0}form.add{display:flex;flex-wrap:wrap;gap:10px;align-items:end}label{display:flex;flex-direction:column;gap:3px;font-size:13px;color:var(--muted);flex:0 1 230px;min-width:0}label.wide{flex-basis:400px}
input,select{font:inherit;color:var(--fg);background:var(--card);border:1px solid var(--line);border-radius:7px;padding:6px 9px;min-height:36px;width:100%}
input.tokens{width:104px}button,a.button{font:inherit;font-size:14px;display:inline-block;min-height:36px;padding:6px 12px;border:1px solid var(--line);border-radius:7px;background:var(--card);color:var(--fg);text-decoration:none;cursor:pointer}
button:hover,a.button:hover{border-color:var(--muted)}button.primary{background:var(--accent);border-color:var(--accent);color:var(--on)}
button.quiet{border-color:transparent;background:none;color:var(--muted)}button.quiet:hover{color:var(--bad);border-color:var(--line)}
:focus-visible{outline:2px solid var(--accent);outline-offset:2px}header :focus-visible{outline-color:#fad100}
summary{cursor:pointer}summary u{color:var(--accent);text-decoration:none;margin-left:6px}.fact summary{list-style:none}.fact summary::-webkit-details-marker{display:none}
.fact form{display:flex;gap:6px;margin-top:6px}details.card>summary{padding:12px 16px}details.card>form{padding:4px 16px 16px}
table{width:100%;border-collapse:collapse}th,td{text-align:left;padding:9px 16px;border-top:1px solid var(--line);vertical-align:top}tr:first-child th{border-top:0}
th{color:var(--muted);font-weight:500;font-size:13px}.num{text-align:right;font-variant-numeric:tabular-nums;white-space:nowrap}
td.bar{width:34%}.meter{display:flex;align-items:center;gap:10px;font-variant-numeric:tabular-nums}.meter i{height:10px;min-width:2px;border-radius:0 3px 3px 0;background:var(--accent)}.meter span{flex:1;display:flex}.meter em{font-style:normal;min-width:44px;text-align:right}
.tabs{display:flex;gap:6px;margin:14px 0}.tabs a{padding:5px 13px;border:1px solid var(--line);border-radius:7px;text-decoration:none;color:var(--fg);background:var(--card);font-size:14px}.tabs a[aria-current]{background:var(--accent);border-color:var(--accent);color:var(--on)}
dl.sum{display:flex;flex-wrap:wrap;gap:8px 44px;margin:0;padding:14px 16px}dl.sum div{display:flex;flex-direction:column-reverse}dl.sum dt{color:var(--muted);font-size:13px}dl.sum dd{margin:0;font-size:26px;line-height:1.2;font-weight:600}
.key{font:15px ui-monospace,monospace;padding:14px 16px;word-break:break-all;user-select:all}
@media (max-width:600px){nav{gap:18px}header b{padding:12px 0 2px}.fact{flex:1 1 150px}.act{min-width:0}.numbered .fact,.numbered .act:has(form+form){margin-left:48px}.numbered .who{flex-basis:200px}label{flex:1 1 100%}table{font-size:13px}th{font-size:12px}td:first-child{overflow-wrap:anywhere}th,td{padding:9px 6px}th:first-child,td:first-child{padding-left:14px}th:last-child,td:last-child{padding-right:14px}.meter em{min-width:0}td.bar{width:auto}.meter span{display:none}}
</style></head><body>
<header><div><b>{{logo}}Sluss-lite</b><nav>{{$t := .Title}}{{range tabs}}<a href="{{.Path}}"{{if eq .Title $t}} aria-current="page"{{end}}>{{.Title}}</a>{{end}}</nav></div></header><main>
{{with .Data.Notice}}<div class="notice" role="status">{{.}}</div>{{end}}{{with .Data.Error}}<div class="error" role="alert">{{.}}</div>{{end}}
{{end}}
{{define "bottom"}}</main>{{with .Version}}<footer>Sluss-lite {{.}}</footer>{{end}}
<script>addEventListener("submit",function(e){var q=e.target.dataset.ask;if(q&&!confirm(q))e.preventDefault()})</script>
</body></html>{{end}}`

var pages = map[string]string{
	"models": `{{template "top" .}}{{with .Data}}
<h1>What <code style="font-size:.9em">auto</code> uses</h1>
{{if .Auto}}<p class="lead">An agent that asks for <code>auto</code> gets the first model. If it does not answer, the next one takes over.</p>
{{if .NoWindow}}<div class="notice warn">Not known: how much {{range $i, $id := .NoWindow}}{{if $i}}, {{end}}<code>{{$id}}</code>{{end}} takes. A long conversation may not fit there when it has to take over. The provider is asked again every few minutes; it leaves out a model that is down. You can write the number in the list below.</div>{{end}}
<ol class="card numbered" style="--act:180px">{{range .Auto}}<li class="row{{if eq .Place 1}} first{{end}}"><span class="place">{{.Place}}</span>
<div class="who"><b><code>{{.ID}}</code></b><span class="sub">{{with .ProviderID}}{{.}} · {{end}}{{if eq .Place 1}}first choice{{else}}reserve{{end}}</span></div>
<div class="fact">{{if .Missing}}<span class="state bad">Not in the list below</span>{{else if .NoKey}}<span class="state bad">No key, skipped</span>{{else if .Resting}}<span class="state warn">Failing, tried last for now</span>{{else}}<span class="state ok">Ready</span>{{end}}{{if .NoWindow}}<span class="sub warn">context window unknown</span>{{end}}</div>
<div class="do act">{{if gt .Place 1}}<form method="post" action="/auto/up"><input type="hidden" name="id" value="{{.ID}}"><button aria-label="Move {{.ID}} up">Move up</button></form>{{end}}<form method="post" action="/auto/remove"><input type="hidden" name="id" value="{{.ID}}"><button class="quiet" aria-label="Take {{.ID}} out of auto">Take out</button></form></div></li>{{end}}
{{if .AutoContext}}<li class="foot">Agents are told that <code>auto</code> takes {{group .AutoContext}} tokens, the smallest known window here, so that a conversation fits every model. One that is too small for a request is tried last.</li>{{end}}</ol>
{{else}}<p class="lead">No order yet, so Sluss picks by its own scoring, which can miss. Add the models in the order they should be tried, usually one per provider.</p>{{end}}
{{if .Rest}}<form class="add" method="post" action="/auto/add"><label class="wide">Add a model last<select name="id">{{range .Rest}}<option>{{.}}</option>{{end}}</select></label><button>Add to auto</button></form>{{end}}

<h2>Models agents can use</h2>
<p class="lead">An agent that asks for a model by its id gets that model or an error, never another one. The context window is how many tokens a model takes; agents are told, so that they shorten a long conversation in time.</p>
<ul class="card">{{range .Models}}<li class="row"><div class="who"><b><code>{{.ID}}</code></b>{{if .Place}} <span class="tag">auto {{.Place}}</span>{{end}}<span class="sub">{{.ProviderID}} · {{.ProviderModelID}}</span></div>
<details class="fact"><summary aria-label="Context window of {{.ID}}: {{if .ContextTokens}}{{group .ContextTokens}} tokens{{else}}unknown{{end}}. Change">{{if .ContextTokens}}{{group .ContextTokens}} tokens{{else}}<span class="warn">Window unknown</span>{{end}}<u>Change</u></summary>
<form method="post" action="/models/context"><input type="hidden" name="id" value="{{.ID}}"><input class="tokens" type="text" inputmode="numeric" name="tokens" value="{{if .ContextTokens}}{{.ContextTokens}}{{end}}" placeholder="unknown" aria-label="Context window of {{.ID}}, in tokens"><button aria-label="Save the context window of {{.ID}}">Save</button></form><span class="sub">Save it empty to read it from the provider.</span></details>
<form method="post" action="/models/delete" data-ask="Remove {{.ID}}? An agent that asks for it gets an error.{{if .Place}} It is taken out of auto too.{{end}}"><input type="hidden" name="id" value="{{.ID}}"><button class="quiet" aria-label="Remove {{.ID}}">Remove</button></form></li>
{{else}}<li class="row muted">{{if .Providers}}None yet. Add them from a provider.{{else}}None yet. Start with a provider.{{end}}</li>{{end}}</ul>
<div class="do">{{range .Providers}}<a class="button" href="/providers/served?provider={{.ID}}">Add from {{.ID}}</a>{{else}}<a class="button" href="/providers">Add a provider</a>{{end}}</div>
{{end}}{{template "bottom" .}}`,

	"providers": `{{template "top" .}}{{with .Data}}
<h1>Providers</h1>
<p class="lead">Where the agents' requests are sent. Sluss-lite reads a provider's key from its own environment, by the name shown here.</p>
<ul class="card" style="--act:392px">{{range .Providers}}<li class="row"><div class="who"><b>{{.ID}}</b>{{if .Local}} <span class="tag" title="A policy that keeps personal data local lets it through">own hardware</span>{{end}}<span class="sub">{{.BaseURL}}</span>
<span class="sub"><a href="/providers/served?provider={{.ID}}">{{.Models}} {{if eq .Models 1}}model{{else}}models{{end}}</a> · {{if .KeyEnv}}key <code>{{.KeyEnv}}</code>{{else}}no key needed{{end}}</span></div>
<div class="fact">{{if not .KeyPresent}}<span class="state bad">Key not set</span>{{else if .Resting}}<span class="state warn">Failing, tried last for now</span>{{else if lt .Success 1.0}}<span class="state {{if lt .Success 0.9}}warn{{else}}ok{{end}}">{{pct .Success}} of recent requests worked</span>{{else}}<span class="state ok">Ready</span>{{end}}</div>
<div class="do act"><a class="button" href="/providers/served?provider={{.ID}}" aria-label="Add models from {{.ID}}">Add models</a>
<form method="post" action="/providers/local"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="local" value="{{if .Local}}off{{else}}on{{end}}"><button title="A policy that keeps personal data local lets a provider on your own hardware through">{{if .Local}}Unmark own hardware{{else}}Mark own hardware{{end}}</button></form>
<form method="post" action="/providers/delete" data-ask="Remove {{.ID}}{{if .Models}} and its models ({{.Models}}){{end}}? An agent that asks for them gets an error."><input type="hidden" name="id" value="{{.ID}}"><button class="quiet" aria-label="Remove {{.ID}}">Remove</button></form></div></li>
{{else}}<li class="row muted">No provider yet. Add one below.</li>{{end}}</ul>
<details class="card"{{if not .Providers}} open{{end}}><summary>Add a provider</summary>
<form class="add" method="post" action="/providers">
<label>Name<input type="text" name="id" placeholder="liteit" required></label>
<label>Address (OpenAI-compatible)<input type="text" name="base_url" placeholder="https://api.example.com/v1" required></label>
<label>Name of the key's variable<input type="text" name="key_env" placeholder="LITEIT_API_KEY"></label>
<button class="primary">Add</button></form></details>
{{end}}{{template "bottom" .}}`,

	"served": `{{template "top" .}}{{with .Data}}
<h1>Add models from {{.Provider.ID}}</h1>
<p class="lead">What <code>{{.Provider.BaseURL}}/models</code> lists. Add the ones agents may use.</p>
<ul class="card">{{$p := .Provider.ID}}{{range .Rows}}<li class="row"><div class="who"><b><code>{{.ProviderModelID}}</code></b><span class="sub">agents ask for <code>{{.ID}}</code></span></div>
<div class="fact">{{if .Context}}{{group .Context}} tokens{{else}}<span class="muted">window not given</span>{{end}}</div>
<div class="do act">{{if .Added}}<span class="state ok">Added</span>{{else}}<form method="post" action="/models"><input type="hidden" name="provider_id" value="{{$p}}"><input type="hidden" name="provider_model_id" value="{{.ProviderModelID}}"><button aria-label="Add {{.ProviderModelID}}">Add</button></form>{{end}}</div></li>
{{else}}<li class="row muted">No list from the provider.</li>{{end}}</ul>
<details class="card"{{if not .Rows}} open{{end}}><summary>Add one that is not in the list</summary>
<form class="add" method="post" action="/models"><input type="hidden" name="provider_id" value="{{.Provider.ID}}">
<label>The model's name at the provider<input type="text" name="provider_model_id" required></label><button class="primary">Add</button></form></details>
<div class="do"><a class="button" href="/models">See all models</a><a class="button" href="/providers">See providers</a></div>
{{end}}{{template "bottom" .}}`,

	"keys": `{{template "top" .}}{{with .Data}}
<h1>Keys</h1>
<p class="lead">One key per guest. Usage is counted by the guest's name. A key can call models and nothing else.</p>
<form class="add" method="post" action="/keys" style="margin-bottom:16px"><label>New key for<input type="text" name="guest" placeholder="the guest's name" required></label><button class="primary">Make a key</button></form>
<ul class="card">{{range .Active}}<li class="row"><div class="who"><b>{{.TenantID}}</b><span class="sub"><code>{{.KeyID}}</code> · made {{day .CreatedAt}}</span></div>
<div class="fact">{{if .LastActivity.IsZero}}<span class="muted">no requests yet</span>{{else}}<span title="{{stamp .LastActivity}}">active {{ago .LastActivity}}</span>{{end}}</div>
<form method="post" action="/keys/revoke" data-ask="Revoke the key for {{.TenantID}}? An agent that uses it stops working at once."><input type="hidden" name="key_id" value="{{.KeyID}}"><button class="quiet" aria-label="Revoke the key for {{.TenantID}}">Revoke</button></form></li>
{{else}}<li class="row muted">No keys yet.</li>{{end}}</ul>
{{if .Revoked}}<details class="card"><summary>Revoked keys ({{len .Revoked}})</summary>
{{range .Revoked}}<div class="row"><div class="who"><b>{{.TenantID}}</b><span class="sub"><code>{{.KeyID}}</code> · made {{day .CreatedAt}}</span></div><div class="fact muted">revoked {{day .RevokedAt}}</div></div>{{end}}</details>{{end}}
{{end}}{{template "bottom" .}}`,

	"minted": `{{template "top" .}}{{with .Data}}
<h1>Key for {{.Rec.TenantID}}</h1>
<p class="lead">Copy it now. It is shown once and never again; only its fingerprint is kept.</p>
<div class="card key">{{.Key}}</div>
<p><a class="button" href="/keys">Back to keys</a></p>
{{end}}{{template "bottom" .}}`,

	"usage": `{{template "top" .}}{{with .Data}}{{$cost := gt .Sum.CostUSD 0.0}}{{$topGuest := .TopGuest}}{{$topModel := .TopModel}}{{$period := .Period}}
<h1>Usage</h1>
<p class="lead">Only who, which model, tokens and cost are kept, never what was asked.</p>
<div class="tabs">{{range .Periods}}<a href="/usage?period={{.Key}}"{{if eq .Key $period}} aria-current="true"{{end}}>{{.Name}}</a>{{end}}</div>
<dl class="card sum"><div><dt>requests</dt><dd>{{group .Sum.Requests}}</dd></div><div><dt>tokens in</dt><dd title="{{group .Sum.InputTokens}}">{{short .Sum.InputTokens}}</dd></div><div><dt>tokens out</dt><dd title="{{group .Sum.OutputTokens}}">{{short .Sum.OutputTokens}}</dd></div>{{if $cost}}<div><dt>cost, USD</dt><dd>{{printf "%.2f" .Sum.CostUSD}}</dd></div>{{end}}</dl>
<h2>By guest</h2>
<div class="card"><table><tr><th>Guest</th><th>Requests</th><th class="num">Tokens in</th>{{if $cost}}<th class="num">USD</th>{{end}}<th class="num">Last active</th></tr>
{{range .Guests}}<tr><td>{{.TenantID}}</td><td class="bar"><div class="meter"><em>{{group .Requests}}</em><span><i style="width:{{share .Requests $topGuest}}%"></i></span></div></td><td class="num" title="{{group .InputTokens}}">{{short .InputTokens}}</td>{{if $cost}}<td class="num">{{printf "%.2f" .CostUSD}}</td>{{end}}<td class="num" title="{{stamp .LastActivity}}">{{ago .LastActivity}}</td></tr>
{{else}}<tr><td colspan="5" class="muted">Nothing in this period.</td></tr>{{end}}</table></div>
<h2>By model</h2>
<div class="card"><table><tr><th>Model</th><th>Requests</th><th class="num">Tokens in</th><th class="num">Tokens out</th>{{if $cost}}<th class="num">USD</th>{{end}}</tr>
{{range .Models}}<tr><td><code>{{.ModelID}}</code></td><td class="bar"><div class="meter"><em>{{group .Requests}}</em><span><i style="width:{{share .Requests $topModel}}%"></i></span></div></td><td class="num" title="{{group .InputTokens}}">{{short .InputTokens}}</td><td class="num" title="{{group .OutputTokens}}">{{short .OutputTokens}}</td>{{if $cost}}<td class="num">{{printf "%.2f" .CostUSD}}</td>{{end}}</tr>
{{else}}<tr><td colspan="5" class="muted">Nothing in this period.</td></tr>{{end}}</table></div>
{{end}}{{template "bottom" .}}`,
}

type tab struct{ Title, Path string }

var tabs = []tab{{"Models", "/models"}, {"Providers", "/providers"}, {"Keys", "/keys"}, {"Usage", "/usage"}}

var titles = map[string]string{"models": "Models", "providers": "Providers", "served": "Providers", "keys": "Keys", "minted": "Keys", "usage": "Usage"}

var funcs = template.FuncMap{
	"favicon": server.FaviconLinks,
	"logo":    server.Logo,
	"tabs":    func() []tab { return tabs },
	"day":     func(t time.Time) string { return when(t, "2006-01-02") },
	"stamp":   func(t time.Time) string { return when(t, "2006-01-02 15:04 UTC") },
	"ago":     func(t time.Time) string { return ago(time.Since(t)) },
	"pct":     percent,
	"group": func(n any) string {
		if i, ok := n.(int); ok {
			return group(int64(i))
		}
		return group(n.(int64))
	},
	"short": short,
	"share": func(n, top int64) int64 { return n * 100 / max(top, 1) },
}

func when(t time.Time, layout string) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(layout)
}

// ago says a time as a distance, so nobody has to know the server's clock.
func ago(d time.Duration) string {
	n, unit := 0, ""
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		n, unit = int(d.Hours()), "hour"
	default:
		n, unit = int(d.Hours()/24), "day"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s ago", n, unit)
}

// percent rounds down, so that 100% means every one.
func percent(f float64) string { return fmt.Sprintf("%d%%", int(f*100+1e-9)) }

// group writes 1048576 as 1,048,576.
func group(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// short writes a large count to be read at a glance: 9,105, 127k, 397M.
func short(n int64) string {
	switch {
	case n < 10_000:
		return group(n)
	case n < 999_500:
		return fmt.Sprintf("%dk", (n+500)/1000)
	case n < 9_950_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	default:
		return group((n+500_000)/1_000_000) + "M"
	}
}

var tmpl = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for name, body := range pages {
		out[name] = template.Must(template.New(name).Funcs(funcs).Parse(layout + body))
	}
	return out
}()

func (o *Options) render(w http.ResponseWriter, name string, data map[string]any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl[name].Execute(w, map[string]any{"Title": titles[name], "Version": o.Version, "Data": data}); err != nil {
		http.Error(w, "the page could not be drawn", http.StatusInternalServerError)
	}
}
