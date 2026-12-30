# Sluss-lite

Sluss-lite is a second program built from the same core as Sluss. It serves the same API: the OpenAI and Anthropic wire formats, model discovery, the routing engine, provider health and the request history. Instead of the console it has four plain pages. It is made for a **host of agents**, such as an agent hotel, where the host is the identity and every guest agent needs a key and a model.

| | Sluss (`cmd/router`) | Sluss-lite (`cmd/sluss-lite`) |
|---|---|---|
| API (`/v1/*`, `/v1/models`, `/healthz`, `/readyz`, `/version`) | yes | yes, the same code (`server.RegisterAPI`) |
| Routing engine, provider adapters, health, fallbacks | yes | yes |
| Policy | a pack (the hotel template uses `builtin:nis2-baseline`) | the built-in default, which passes an explicit model through; `ROUTER_POLICY_PATH` can still name a pack |
| Sign-in | named users, roles, OIDC/Entra, break-glass | one admin key |
| Keys | console page and key API | Keys page and the same key API |
| Pages | the full console: dashboard, policy, compliance, audit, models, providers, rollout, chat, manual, MCP | models, providers, keys, usage |
| Audit | hash-chained, exportable, verifiable | the log only |
| NIS2/DORA reports, incident export, GDPR erasure | yes | no |

## Running it

Both programs are in the same image. `SLUSS_EDITION` picks which one runs:

```bash
docker run -p 8080:8080 -v sluss-lite-data:/data \
  -e SLUSS_EDITION=lite \
  -e SLUSS_ADMIN_KEY=<a long random secret> \
  -e LITEIT_API_KEY=<the provider's key> \
  ghcr.io/magnusfroste/sluss-eu:<version>
```

`docker run IMAGE lite` does the same as `SLUSS_EDITION=lite`. The default is `full`, so an existing deployment keeps running the router. Outside Docker, build it with `go build ./cmd/sluss-lite`.

| Setting | |
|---|---|
| `SLUSS_ADMIN_KEY` | Required, at least 16 characters. Opens the pages and the key API. It may also call models, so the operator can try one. |
| `ROUTER_DATA_DIR` | Required; the image sets `/data`. Keys (as hashes), providers, models and the request history live in SQLite there. |
| `ROUTER_ADDR` | Listen address, default `:8080`. |
| `ROUTER_POLICY_PATH` | Empty by default: the built-in pass-through policy. Set a pack such as `builtin:pii-local` to make Sluss-lite block or reroute personal data. |
| `ROUTER_RETENTION_DAYS` | How long the request history is kept. |
| `<KEY_ENV>` | Each provider's key, under the variable named on its row on the Providers page. |

## The pages

Every page asks for the admin key. A browser asks for it as a password; any user name works. A script sends it as `Authorization: Bearer`.

- **Models.** The first page. At the top is what a bare `auto` uses, in order, with the state of each model; see [below](#the-order-auto-follows). Under it are the models agents can ask for by id, each with its context window, which you can change.
- **Providers.** Each connection with its address, whether its key is set, and whether it answers. Add an OpenAI-compatible endpoint (a name, its address, and the name of the variable holding its key). Mark a provider *local* if it runs on your own hardware, so a policy that keeps personal data local lets it through. Remove a provider together with its models. *Add models* opens the provider's own model list (`<address>/models`), where each model is one click away from being routable. Changes apply at once, with no restart.
- **Keys.** Make a key for a guest. The guest's name becomes the key's tenant, which usage is counted by. A guest key can call models and nothing else. Revoke a key and it stops working at once. The page shows when each guest last sent a request; revoked keys are folded away at the bottom.
- **Usage.** Requests and tokens per guest and per model for the last 7 days, 24 hours or all of the history, and the cost when prices are set. Only who, which model, tokens and cost are kept, never what was asked.

The version is at the bottom of every page. Removing a provider or a model, and revoking a key, asks first.

## Keys from a host

A host that sets up guests mints their keys over the same API as full Sluss:

```bash
curl -X POST http://sluss-lite:8080/router/keys/mint \
  -H "Authorization: Bearer $SLUSS_ADMIN_KEY" \
  -d '{"tenant_id":"magnus"}'
# → 201 {"key_id":"…","key":"tk_…","tenant_id":"magnus","role":"user","scopes":["chat:completions"],…}

curl -X DELETE http://sluss-lite:8080/router/keys/<key_id> -H "Authorization: Bearer $SLUSS_ADMIN_KEY"
curl http://sluss-lite:8080/router/keys/data -H "Authorization: Bearer $SLUSS_ADMIN_KEY"
```

`tenant_id` is the guest's name. If the request leaves out the role, scopes or project, Sluss-lite fills in `user`, `["chat:completions"]` and `agents`. Without these defaults an empty role and scope set would make an unrestricted key. The key is shown once; only its hash is stored.

## Naming models, and the `auto` clash

An agent asks for a model by its **id**, which is the provider's name and the model's name joined with a dash, as Sluss writes ids:

| Provider | Model at the provider | The agent sends |
|---|---|---|
| `liteit` | `qwen38-27b` | `liteit-qwen38-27b` |
| `liteit` | `auto` | `liteit-auto` |
| `openrouter` | `anthropic/claude-sonnet-4.5` | `openrouter-anthropic-claude-sonnet-4-5` |

The provider's own model name also works (`qwen38-27b`) as long as only one provider has a model by that name. The prefixed id is never ambiguous, so hosts should configure agents with it.

**`auto` is the exception.** To Sluss, a bare `auto` means *let Sluss choose*: it follows the order on the Models page, or Sluss's own scoring when there is none. That is not the same as a provider's model called `auto`, such as liteit's router model. To use the provider's `auto`, send `liteit-auto`. A host that wants every guest on one provider's router should configure `liteit-auto`, not `auto`.

## The order `auto` follows

An agent that names a model gets that model or an error; Sluss-lite never swaps it for another. An agent that sends `auto` gets the first model under *What `auto` uses* on the Models page. When that one does not answer, the next gets the request, through the whole list. One model per provider is usually right, with the outside provider last.

- **When it moves on.** On any error from the provider, a refused connection, or no first token within 60 seconds of the request. The last model in the list has no such limit. Once the first token is sent the answer is not moved. A request that does not stream is only bound by the provider timeout of ten minutes, because a long answer cannot be told from a silent provider.
- **A provider that keeps failing** (five times in a row) is tried last for 30 seconds, then first again.
- **A prompt too long for one model** (a 400) goes on to the next. If every model fails and one of them answered 400, the agent gets the 400, so it can shorten the conversation. A 400 does not count against a provider's health.
- **A policy still decides what is allowed.** A model the policy denies is skipped, and a request that may only go to a local model is blocked when the list has none.
- **What a model can do is not checked.** Put only models that read images in the list if the agents send images.

With an empty list `auto` uses the scoring in full Sluss. That is a poor fit here: every model added on the page has the same level, so ties fall in alphabetical order, at most three models are tried, and a question that calls for a premium model or for vision finds none.

## Open questions

- **A provider's key lives in the environment.** Sluss never stores provider keys in its database, so a provider added on the page routes only once its key variable is set in the container, which means a redeploy. On a host that injects provider keys into the container, this happens on the next deploy.
- **Cost is zero until a price is set.** Models added from a provider's list have no price, so Usage counts requests and tokens but shows no cost. Setting prices is not on the lite pages.
- **Tier.** Every model added on the page is `balanced`. That matters only for a bare `auto` with no order set, where Sluss's scoring picks by tier.
