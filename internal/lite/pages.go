package lite

import (
	"html/template"
	"net/http"
	"time"
)

// One small stylesheet and one layout: the pages are forms and tables, and
// they follow the browser's light or dark setting.
const layout = `{{define "top"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} · Sluss-lite</title>
<style>
:root{--bg:#fff;--fg:#1b1f24;--muted:#5b6470;--line:#d9dee4;--accent:#0b6bcb;--warn:#a15c00;--bad:#b42318}
@media (prefers-color-scheme:dark){:root{--bg:#14171b;--fg:#e6e9ed;--muted:#9aa4b1;--line:#2c323a;--accent:#5aa7f0;--warn:#e0a040;--bad:#f07a6e}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif}
header{display:flex;flex-wrap:wrap;gap:4px 20px;align-items:baseline;padding:14px 16px;border-bottom:1px solid var(--line)}
header b{font-size:17px}nav a{margin-right:14px;color:var(--fg);text-decoration:none}nav a.on{color:var(--accent);font-weight:600}
main{max-width:960px;margin:0 auto;padding:16px}h1{font-size:20px;margin:8px 0 4px}h2{font-size:16px;margin:24px 0 8px}
p.lead{color:var(--muted);margin:0 0 16px}.notice.warn{border-color:var(--warn)}.notice{border-left:3px solid var(--accent);padding:6px 10px;margin:0 0 16px}
.error{border-left:3px solid var(--bad);padding:6px 10px;margin:0 0 16px}
table{width:100%;border-collapse:collapse;margin:4px 0 8px}th,td{text-align:left;padding:6px 8px;border-bottom:1px solid var(--line);vertical-align:top}
th{color:var(--muted);font-weight:500;font-size:13px}td.num,th.num{text-align:right;font-variant-numeric:tabular-nums}
code{font:13px ui-monospace,SFMono-Regular,Menlo,monospace}.muted{color:var(--muted)}.warn{color:var(--warn)}.bad{color:var(--bad)}
form.inline{display:inline}form.add{display:flex;flex-wrap:wrap;gap:8px;align-items:end}
label{display:flex;flex-direction:column;font-size:13px;color:var(--muted)}input[type=text],select{font:inherit;padding:6px 8px;border:1px solid var(--line);border-radius:6px;background:var(--bg);color:var(--fg);min-width:200px}
button{font:inherit;padding:6px 12px;border:1px solid var(--line);border-radius:6px;background:var(--bg);color:var(--fg);cursor:pointer}button.primary{background:var(--accent);border-color:var(--accent);color:#fff}
input.tokens{min-width:0;width:100px}.scroll{overflow-x:auto}.key{font:15px ui-monospace,monospace;padding:10px;border:1px solid var(--line);border-radius:6px;word-break:break-all;user-select:all}
</style></head><body>
<header><b>Sluss-lite</b><nav>
<a href="/providers" {{if eq .Title "Providers"}}class="on"{{end}}>Providers</a>
<a href="/keys" {{if eq .Title "Keys"}}class="on"{{end}}>Keys</a>
<a href="/usage" {{if eq .Title "Usage"}}class="on"{{end}}>Usage</a>
<a href="/health" {{if eq .Title "Health"}}class="on"{{end}}>Health</a></nav></header><main>
{{with .Data.Notice}}<div class="notice">{{.}}</div>{{end}}{{with .Data.Error}}<div class="error">{{.}}</div>{{end}}
{{end}}
{{define "bottom"}}</main></body></html>{{end}}`

var pages = map[string]string{
	"providers": `{{template "top" .}}{{with .Data}}
<h1>Providers</h1>
<p class="lead">The endpoints agents' requests go to. A provider's key is read from this server's environment, by the variable named here; the host passes it in.</p>
<div class="scroll"><table><tr><th>Provider</th><th>Address</th><th>Key</th><th>Models</th><th>Personal data</th><th></th></tr>
{{range .Providers}}<tr><td><b>{{.ID}}</b></td><td><code>{{.BaseURL}}</code></td>
<td>{{if .KeyEnv}}<code>{{.KeyEnv}}</code> {{if .KeyPresent}}<span class="muted">set</span>{{else}}<span class="bad">not set</span>{{end}}{{else}}<span class="muted">none needed</span>{{end}}</td>
<td><a href="/providers/served?provider={{.ID}}">{{.Models}}</a></td>
<td><form class="inline" method="post" action="/providers/local"><input type="hidden" name="id" value="{{.ID}}">
{{if .Local}}<input type="hidden" name="local" value="off"><button title="Marked local: a policy that keeps personal data local lets it through">local ✓</button>{{else}}<input type="hidden" name="local" value="on"><button title="Mark as running on your own hardware">mark local</button>{{end}}</form></td>
<td><form class="inline" method="post" action="/providers/delete"><input type="hidden" name="id" value="{{.ID}}"><button>Remove</button></form></td></tr>
{{else}}<tr><td colspan="6" class="muted">No provider yet. Add one below.</td></tr>{{end}}</table></div>
<h2>Add a provider</h2>
<form class="add" method="post" action="/providers">
<label>Name<input type="text" name="id" placeholder="liteit" required></label>
<label>Address (OpenAI-compatible)<input type="text" name="base_url" placeholder="https://api.example.com/v1" required></label>
<label>Key variable<input type="text" name="key_env" placeholder="LITEIT_API_KEY"></label>
<button class="primary">Add</button></form>
<h2>Models agents can use</h2>
<p class="lead">An agent sends the model's id, and gets that model or an error. To get another one when a provider is down, it sends <code>auto</code>. The context window is how many tokens the model takes: agents are told, and shorten a long conversation in time. It is read from the provider. Write another number to change it, or save it empty to read it again.</p>
<div class="scroll"><table><tr><th>Model id</th><th>Provider</th><th>At the provider</th><th>Context window</th><th></th></tr>
{{range .Models}}<tr><td><code>{{.ID}}</code></td><td>{{.ProviderID}}</td><td><code>{{.ProviderModelID}}</code></td>
<td><form class="inline" method="post" action="/models/context"><input type="hidden" name="id" value="{{.ID}}"><input class="tokens" type="text" inputmode="numeric" name="tokens" value="{{if .ContextTokens}}{{.ContextTokens}}{{end}}" placeholder="unknown" aria-label="Context window of {{.ID}}, in tokens"> <button aria-label="Save the context window of {{.ID}}">Save</button></form></td>
<td><form class="inline" method="post" action="/models/delete"><input type="hidden" name="id" value="{{.ID}}"><button>Remove</button></form></td></tr>
{{else}}<tr><td colspan="5" class="muted">None yet. Open a provider's model count to add its models.</td></tr>{{end}}</table></div>
<h2>What <code>auto</code> tries</h2>
{{if .Auto}}<p class="lead">From the top. When a model does not answer, the next one gets the request. A model that is too small for a request is tried last.{{if .AutoContext}} Agents are told that <code>auto</code> takes {{.AutoContext}} tokens, the smallest known window in the list, so that a conversation fits the others too.{{end}}</p>
{{if .NoWindow}}<div class="notice warn">Not known: how much {{range $i, $id := .NoWindow}}{{if $i}}, {{end}}<code>{{$id}}</code>{{end}} takes. A long conversation may not fit there when it has to take over. The provider is asked again every few minutes; it leaves out a model that is down. You can write the number in the list above.</div>{{end}}
<div class="scroll"><table><tr><th class="num">Order</th><th>Model id</th><th>Provider</th><th>State</th><th></th></tr>
{{range .Auto}}<tr><td class="num">{{.Place}}</td><td><code>{{.ID}}</code></td><td>{{.ProviderID}}</td>
<td>{{if .Missing}}<span class="bad">not in the list above</span>{{else if .NoKey}}<span class="bad">no key, skipped</span>{{else if .Resting}}<span class="warn">failing, tried last for now</span>{{else}}<span class="muted">ready</span>{{end}}{{if .NoWindow}}<br><span class="warn">context window unknown</span>{{end}}</td>
<td>{{if gt .Place 1}}<form class="inline" method="post" action="/auto/up"><input type="hidden" name="id" value="{{.ID}}"><button aria-label="Move {{.ID}} up">Move up</button></form> {{end}}<form class="inline" method="post" action="/auto/remove"><input type="hidden" name="id" value="{{.ID}}"><button aria-label="Take {{.ID}} out of auto">Take out</button></form></td></tr>{{end}}</table></div>
{{else}}<p class="lead">No order yet, so Sluss picks by its own scoring, which can miss. Add the models in the order they should be tried, usually one per provider.</p>{{end}}
{{if .Rest}}<form class="add" method="post" action="/auto/add"><label>Add last<select name="id">{{range .Rest}}<option>{{.}}</option>{{end}}</select></label><button class="primary">Add to auto</button></form>{{end}}
{{end}}{{template "bottom" .}}`,

	"served": `{{template "top" .}}{{with .Data}}
<h1>{{.Provider.ID}}: its models</h1>
<p class="lead">What <code>{{.Provider.BaseURL}}/models</code> lists. Add the ones agents may use.</p>
<div class="scroll"><table><tr><th>At the provider</th><th>Agents send</th><th class="num">Context window</th><th></th></tr>
{{$p := .Provider.ID}}{{range .Rows}}<tr><td><code>{{.ProviderModelID}}</code></td><td><code>{{.ID}}</code></td><td class="num">{{if .Context}}{{.Context}}{{else}}<span class="muted">not given</span>{{end}}</td>
<td>{{if .Added}}<span class="muted">added</span>{{else}}<form class="inline" method="post" action="/models"><input type="hidden" name="provider_id" value="{{$p}}"><input type="hidden" name="provider_model_id" value="{{.ProviderModelID}}"><button>Add</button></form>{{end}}</td></tr>
{{else}}<tr><td colspan="4" class="muted">No list from the provider.</td></tr>{{end}}</table></div>
<h2>Add by name</h2>
<form class="add" method="post" action="/models"><input type="hidden" name="provider_id" value="{{.Provider.ID}}">
<label>Model at the provider<input type="text" name="provider_model_id" required></label><button class="primary">Add</button></form>
<p><a href="/providers">Back to providers</a></p>
{{end}}{{template "bottom" .}}`,

	"keys": `{{template "top" .}}{{with .Data}}
<h1>Keys</h1>
<p class="lead">One key per guest. The guest's name is what usage is counted by. A key can call models and nothing else.</p>
<form class="add" method="post" action="/keys"><label>Guest<input type="text" name="guest" placeholder="magnus" required></label><button class="primary">Make a key</button></form>
<div class="scroll"><table><tr><th>Guest</th><th>Key id</th><th>Made</th><th>State</th><th></th></tr>
{{range .Keys}}<tr><td><b>{{.TenantID}}</b></td><td><code>{{.KeyID}}</code></td><td>{{day .CreatedAt}}</td>
<td>{{if .Revoked}}<span class="muted">revoked {{day .RevokedAt}}</span>{{else}}active{{end}}</td>
<td>{{if not .Revoked}}<form class="inline" method="post" action="/keys/revoke"><input type="hidden" name="key_id" value="{{.KeyID}}"><button>Revoke</button></form>{{end}}</td></tr>
{{else}}<tr><td colspan="5" class="muted">No keys yet.</td></tr>{{end}}</table></div>
{{end}}{{template "bottom" .}}`,

	"minted": `{{template "top" .}}{{with .Data}}
<h1>Key for {{.Rec.TenantID}}</h1>
<p class="lead">Copy it now. It is shown once and never again; only its fingerprint is kept.</p>
<div class="key">{{.Key}}</div>
<p><a href="/keys">Back to keys</a></p>
{{end}}{{template "bottom" .}}`,

	"usage": `{{template "top" .}}{{with .Data}}
<h1>Usage</h1>
<p class="lead">{{.Total}} requests in the history. Only who, which model, tokens and cost are kept, never what was asked.</p>
<h2>By guest</h2>
<div class="scroll"><table><tr><th>Guest</th><th class="num">Requests</th><th class="num">Cost (USD)</th></tr>
{{range .Tenants}}<tr><td>{{.TenantID}}</td><td class="num">{{.Requests}}</td><td class="num">{{printf "%.4f" .CostUSD}}</td></tr>
{{else}}<tr><td colspan="3" class="muted">Nothing yet.</td></tr>{{end}}</table></div>
<h2>By model</h2>
<div class="scroll"><table><tr><th>Model</th><th>Provider</th><th class="num">Requests</th><th class="num">Tokens in</th><th class="num">Tokens out</th><th class="num">Cost (USD)</th></tr>
{{range .Models}}<tr><td><code>{{.ModelID}}</code></td><td>{{.ProviderID}}</td><td class="num">{{.Requests}}</td><td class="num">{{.InputTokens}}</td><td class="num">{{.OutputTokens}}</td><td class="num">{{printf "%.4f" .CostUSD}}</td></tr>
{{else}}<tr><td colspan="6" class="muted">Nothing yet.</td></tr>{{end}}</table></div>
{{end}}{{template "bottom" .}}`,

	"health": `{{template "top" .}}{{with .Data}}
<h1>Health</h1>
<p class="lead">Sluss-lite {{.Version}} · {{.Models}} models · {{.Requests}} requests in the history.</p>
<div class="scroll"><table><tr><th>Provider</th><th class="num">Recent success</th><th>Circuit</th><th>Key</th></tr>
{{range .Providers}}<tr><td>{{.ID}}</td><td class="num">{{printf "%.0f%%" (pct .Health)}}</td>
<td>{{if .CircuitOpen}}<span class="bad">open: skipped for now</span>{{else}}closed{{end}}</td>
<td>{{if .KeyPresent}}set{{else}}<span class="bad">not set</span>{{end}}</td></tr>
{{else}}<tr><td colspan="4" class="muted">No provider yet.</td></tr>{{end}}</table></div>
{{end}}{{template "bottom" .}}`,
}

var funcs = template.FuncMap{
	"day": func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("2006-01-02")
	},
	"pct": func(f float64) float64 { return f * 100 },
}

var tmpl = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for name, body := range pages {
		out[name] = template.Must(template.New(name).Funcs(funcs).Parse(layout + body))
	}
	return out
}()

var titles = map[string]string{"providers": "Providers", "served": "Providers", "keys": "Keys", "minted": "Keys", "usage": "Usage", "health": "Health"}

func render(w http.ResponseWriter, name string, data map[string]any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl[name].Execute(w, map[string]any{"Title": titles[name], "Data": data}); err != nil {
		http.Error(w, "the page could not be drawn", http.StatusInternalServerError)
	}
}
