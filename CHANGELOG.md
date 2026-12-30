# Changelog

All notable changes to Sluss. Versions follow [semantic versioning](https://semver.org): a patch release fixes, a minor release adds, a major release may change how you configure or run Sluss.

Releases are published from this file by the `release` workflow (Actions → release → Run workflow). Every release is a container image you can pin:

```
ghcr.io/magnusfroste/sluss-eu:v1.11.1  # this release
ghcr.io/magnusfroste/sluss-eu:1.11     # the newest 1.11.x
ghcr.io/magnusfroste/sluss-eu:latest   # main, for trying things out
```

## Unreleased

### Protection
- **Mask and send now holds for every model that is tried, not only the first.** When a rule said *mask and send* and the first model was local, a cloud model that took over after it failed got the question with the personal identifiers in it. The council mode and the default provider (used when the chosen provider has no adapter) had the same fault. Now each attempt is judged by itself: a local model gets the question as it is, any other gets placeholders, and the values are put back in the answer, streamed or not. If you have a rule that masks and both local and cloud models, upgrade.
- `X-Router-Masked` and the audit entry `request.masked` are written when placeholders are sent to a model, one audit entry for each such model, and the dry-run says when a cloud model may take over from a local one.

### Sluss-lite
- **You decide what `auto` tries.** The Models page has a list, *What `auto` uses*: the first model gets the request, and the next one when it does not answer. Without a list, `auto` works as before.
- **Agents are told how much each model takes.** `GET /v1/models` gives `context_length` for every model whose window is known, so an agent shortens a long conversation in time instead of guessing. Sluss-lite reads the window from the provider's own model list, also for models you added earlier, and you can write another number on the Models page. `auto` is listed with the smallest known window in its order, so that a conversation also fits the model that takes over.
- A context window that is not known is asked for again every five minutes, because a provider leaves a model that is down out of its list. Until then the Models page warns when the model is one `auto` tries, and the log names it.
- A prompt that is larger than a model in the order takes goes to the others first. The model that is too small is tried last.
- **The pages are easier to read, and have an icon.** The first page is now *Models*, with what `auto` uses at the top. Providers shows whether each one answers, which was the Health page (its address leads there). Usage can be seen for 7 days, 24 hours or everything, with tokens and the latest request per guest. Keys shows the ones in use first. All pages fit a phone, and removing or revoking asks first.

### Routing
- When every streaming attempt fails, the client gets the provider's error (429, 400, 504 …) instead of a general 502, as it already did without streaming. A 400 is shown before the others, because the client can act on it.
- **A prompt that is too long is said to be too long.** The client got `provider_bad_request` with only the provider's status. It now gets OpenAI's code `context_length_exceeded` and the model's limit when the provider gives it, so an agent shortens the conversation and tries again. The rest of the provider's text is still left out, because it can quote the prompt.
- A request that a provider rejects as invalid (400) no longer counts against the provider's health, and neither does a client that hangs up on a streamed request before the provider has answered.
- **The answer says who gave it and where the question went, also after a fallback.** When a local model failed and a cloud model answered, `X-Router-Egress` still said `local` and the chat showed *stayed local*. `X-Router-Selected-Provider` and `X-Router-Selected-Tags` now describe the model that answered. `X-Router-Egress` is `local` only when every model that was sent the question is local, council members included, so it says `cloud` when a cloud model failed and a local one answered. The audit entry `response.flagged` names the model that answered, for streamed answers too.
- **A question is refused when no allowed model is connected.** When the chosen provider had no connection in the running process, the question went to the default provider (OpenRouter when its key is set), which the policy was never asked about, so a rule that keeps data on your own hardware was not kept. Now an allowed fallback answers, and without one the client gets `no_route` (502) and nothing is sent. It took a narrow case to get there: a key variable with only spaces in it, or a provider removed while its routing decision was cached. Both are closed too: such a key counts as missing, and the decision is made again.
- Sluss-lite answers `no_route` (502) until a provider is added; the request used to crash.

## v1.11.1 — 2026-11-11

A release reaches the instance that follows `latest` with its version on it, and places named after people are not personal data.

### Protection
- A street, a square or a school named after a person is a place, not a person: *Karl Johans gate*, *Gustav Adolfs torg*, *Anna Whitlocks gymnasium* are no longer personal data.

### Releases
- An instance that follows `latest` now gets the image stamped with the release: the build for a release tag deploys too, and waits until the instance reports the tag. Before, the instance could keep the image built for main a moment earlier, and `/version` showed no release.
- The release workflow tags the newest main and waits for the release notes to be there, so a run started right after a merge no longer fails on the commit before it.

## v1.11.0 — 2026-11-11

The console shows the essential first: Policy, Providers and Models each fit on one screen, and everything else is one click away.

### Console
- **The essential first, the rest folded away.** Policy, Providers and Models each fit on one screen. What is needed every day is visible; everything else is under one *Advanced* section at the bottom that remembers whether you left it open.
  - **Policy:** *Your rules* is one list in plain words (*data is personal data → Keep on own hardware*), with *Remove* on the rules added in the console. *Add a rule* is a dialog: the kind of data, then one of the three outcomes. *Test a sentence* answers in plain words, with the reasons under *Details*. Conditions on task, risk and an agent's tools, rule packs, retention and erasure are under *Advanced*.
  - **Providers:** the list, *Test*, and *Add a connection* behind a button. Where each key is read from, prices and state are under *Advanced*.
  - **Models:** the list says where each model runs (own hardware or cloud), its level and whether it is ready. Prices, the provider's names for the models and adding a model by hand are under *Advanced*.
  - **Risk register:** the same table, with the text written for an auditor.
- Codes are replaced by words on these pages (*Personal data* for `pii`, *No key yet* for `key missing`); the code stays in tooltips, exports, the audit log and the API.
- A rule that masks is now listed as *Mask and send*; it used to read *route by scoring*.

Nothing changes in what Sluss does, only in what is shown first.

## v1.10.2 — 2026-11-11

A question about a person from history is a question about history.

### Protection
- **People from history are not personal data.** The name rule now skips a list of about 250 people who are no longer alive: authors, scientists, artists, statesmen. A question about Astrid Lindgren, Charles Darwin or Olof Palme may go to the cloud like any other general question. A living public figure is still a living person and is still found, and a name on the list is skipped only as a name: an identifier, an address or a health term in the same text still counts.

## v1.10.1 — 2026-11-11

A fix in Go's standard library, and a page for the audit log with a button that seals it.

### Security
- **Go 1.26.11.** It fixes a vulnerability in the standard library's `net/http` (GO-2026-6859) that the build's own check, `govulncheck`, found the day it was published. Images from v1.10.0 and earlier are built with Go 1.26.10; upgrade to this release.

### Console
- **A page for the audit log**, under *Activity*: how many records it holds, the file in use, the sealed files with their SHA-256, the download of the whole log, and one button, *Seal now*, that closes the file in use and continues the log in a new one. The seal records who pressed it. There is no way to delete anything from the page.

## v1.10.0 — 2026-11-10

The audit log can be closed and continued as one chain, with nothing deleted.

### Evidence
- **The audit log can be closed and continued, without deleting anything.** With `ROUTER_AUDIT_ROTATE_MB` set, the file is sealed at that size: it gets a last record, moves to `audit-archive` in the data directory, read-only, and the log continues in a new file as the same chain. The first record of the new file continues the numbering, links to the sealed file's last record and holds the SHA-256 of the whole sealed file. The export is still the whole log from the first record, and anchors work as before. `audit-verify` takes several files in order and checks each sealed file against the hash inside the chain. `GET /router/audit/segments` lists the sealed files; `POST /router/audit/rotate` seals by hand. Off unless the size is set.

## v1.9.2 — 2026-11-10

The local second opinion is measured with every change, and the chat inspector names the new kinds of personal data in words.

### Evidence
- **The local second opinion is measured with every change.** Its answers to the 444 benchmark questions are recorded (`benchmark/second-opinion.jsonl`, with the model, the date and a fingerprint of its instruction) and replayed in CI on top of today's rules, held to a floor. A recording that no longer matches the questions or the instruction is refused, so it cannot go stale unnoticed. `benchmark record` makes a new one against a running instance.

### Console
- The chat inspector says *a person's name*, *identity number*, *date of birth*, *passport number* and *vehicle registration* in words, where it showed the internal type.

## v1.9.1 — 2026-11-10

How a critical facility is protected is caught without a marking, and the local second opinion flags fewer harmless questions.

### Protection
- **How a critical facility is protected, with no marking.** A facility (a waterworks, a substation, a control room, a dispatch centre, a fuel depot) and a protection word (perimeter, weaknesses, guard rota, backup site, sabotage) in the same text is security-classified. Either alone is not: a study visit to the waterworks is a study visit. On the benchmark, security-classified questions found go from 67 % to 92 %.
- **The local second opinion is told more precisely what counts.** A request to write a commit message, with no code in it, is not source code; a general question with no person or document in it holds no data; and how critical infrastructure is protected is security-classified.
- A Finnish identity number is no longer also reported as a phone number, so *mask and send* replaces it once.

### Evidence
- The benchmark has four more kinds of question (two sensitive that the new rule does not catch, two look-alikes). Rules only: 84 % of sensitive questions flagged, 8 % of harmless ones; the manual explains why the second number is the set and not the rules. With the local second opinion on the demo's model: 97 % and 10 %, and the six requests for a commit message it used to read as code are left alone.

## v1.9.0 — 2026-11-10

A much broader classifier: names, more identity numbers and key formats, and word lists as wide as a DLP product's. Still rules you can read.

### Protection
- **A much broader classifier**, still rules you can read, still the same answer every time.
  - **Names in free text.** A given name from a fixed list followed by a family name (*Karl Öberg*, *Anna Maria Lind*, *Carl von Essen*) is personal data, and so are later mentions of that given or family name. *Mask and send* replaces them with `[NAME_1]` and puts them back. The rule cannot tell a customer from an author, so a question about Astrid Lindgren is kept on your own models too; `ROUTER_NAME_DETECTION=off` turns it off. A name in an answer is not flagged by the answer check.
  - **More identity numbers:** Finnish and Norwegian (check digits), US social security and UK national insurance numbers (format rules), a Danish CPR number next to the word; a passport number, a vehicle registration and a date of birth next to the word that says what it is.
  - **More key formats:** Stripe, GitLab, npm, Hugging Face, SendGrid, Twilio, DigitalOcean, Shopify, Azure storage keys, and Slack, Discord and Teams webhook addresses; and the words *lösenord*, *credentials*, *passphrase*, *connection string*.
  - **Larger word lists**, the way a DLP product's dictionaries are broad: conditions, care and the papers around them; deals, market-sensitive information, credit and tax; courts, parties and the documents a lawyer handles; registers of people, records an employer keeps and the special categories of the GDPR; critical infrastructure and total defence without a stamp.
  - **A general question is not data.** *What is an IBAN?* or *how should passwords be stored?* no longer gets a class from a word alone. It stops applying when the question refers to material of your own, names a person, or holds a value, a marking or code.
- This changes routing: more questions are kept on your own models (a full name is enough), and a general question about passwords, IBANs or diagnoses may now go to the cloud. Check with the dry-run.

### Evidence
- The benchmark got harder with the rules: new sensitive questions for what is new, and look-alikes written to trip it (famous people, *what is an IPO?*, a poster for diabetes awareness week). Rules only: 81 % of sensitive questions flagged (was 74 %), every identifier, term and name; 14 % of harmless ones (was 10 %, on an easier set). With the local second opinion on the demo's model: 95 % and 18 %. Presidio on the same set: 69 % and 24 %. The manual page shows all three versions side by side.

## v1.8.1 — 2026-11-10

The benchmark's first findings, fixed: fewer false alarms, every identifier found.

### Protection
- **Five faults the benchmark found, fixed.** A password label behind an underscore (`db_password=…`) is now seen as a secret. An address with the street in two words (*Lilla torget 47*) is found. One complete SQL statement without a code fence is code. The words *email*, *phone* and *address* alone no longer make a question personal data; the values still do. A word about a code topic (*invoice*, *subscription*, *checkout*) makes a question source code only when the task is a code task, so an invoice reminder is a letter. On the benchmark: harmless questions flagged 18 % → 10 %, identifiers and keys found 90 % → 100 %.
- This changes routing for some questions: a letter that mentions an invoice or an e-mail, with no values in it, was kept on your own models by a rule on *source code* or *personal data* and may now go to the cloud. Check with the dry-run if you relied on it.

### Evidence
- `benchmark run -url` retries a dropped connection or a 5xx, so one network hiccup does not end a long run.
- The benchmark set is regenerated with a new seed after the fixes, and each fix is tested on examples that are not in the set. Nothing in the set belongs to anyone: personal identity numbers come from Skatteverket's list of test numbers and phone numbers from the range reserved for fiction. The manual page shows before and after. With the local second opinion on the demo's model: 92 % of sensitive questions flagged (rules only 74 %), 13 % of harmless ones (rules only 10 %).

## v1.8.0 — 2026-11-09

A benchmark anyone can run: what Sluss catches, what it flags by mistake, what a local model adds, and how to score any other gateway on the same questions.

### Evidence
- **Benchmark.** 444 labelled synthetic questions in Swedish and English (`benchmark/`), from a generator with a fixed seed, scored by `cmd/benchmark`: the share of sensitive questions flagged, the share of harmless ones flagged, results per kind (identifier, term, meaning only, look-alike) and per class, latency and whether the answer is the same every run. Rules only: 71 % of sensitive questions flagged, 18 % of harmless ones, 0.08 ms per question. With the local second opinion on the demo's model: 93 % and 23 %, and questions that are sensitive only by meaning go from 7 % to 74 %. Shown beside Microsoft Presidio on the same questions, and `benchmark export` writes the questions and a template so any other gateway can be scored the same way. `make benchmark` runs in CI. New manual page *Benchmark*.

## v1.7.0 — 2026-11-09

How Sluss decides, provably: rules only by default, a local second opinion if you choose, and the mode recorded for every period. Plus the one idea most people miss: Sluss is an address, not a proxy.

### Evidence
- **Which way Sluss decided is visible and recorded.** The start banner, `GET /version` (`decisions`: `rules-only` or `rules+second-opinion`) and the Version page say whether a model takes part in decisions, and every start writes a `router.started` record with the mode to the audit log. An organisation that wants no AI in the decision can show, for any period, that there was none.

### Documentation
- **One address, closed doors**, a new manual page: Sluss is an address your tools are given, not a proxy in the network, and Entra ID, Intune and the DNS filter close the other doors. Linked first from the manual, the README and the architecture overview, which now calls the entry point an API ingress instead of a proxy.
- **Rules only, or a second opinion**, a new manual page: the two decision modes, which fits whom, and how to prove which one was in use.
- The README describes every feature (mask and send, answer check, the second opinion, the company chat, the hardening and supply chain), and the claims "no LLM in the decision" and "same question, same decision" now say when they hold. The architecture documents cover the second opinion, mask and send, the answer check and the audit anchor.

## v1.6.0 — 2026-11-09

Mask and send: cloud quality, and the identifiers never leave the house. Plus use cases anyone can run, and a brief for evaluating Sluss.

### Protection
- **Mask and send: a third outcome for a rule.** Besides *keep on own hardware* and *block*, a rule can now say *mask and send*: the question goes to a cloud model with personal identity numbers, e-mail addresses, phone numbers, IBANs, card numbers, postal addresses and keys replaced by placeholders such as `[EMAIL_1]`, and the values are put back in the answer before the person sees it, in streamed answers too. It only applies when the answer would come from a model that is not local, and it never relaxes another rule: a block or *keep on own hardware* from any matched rule still wins. Names in free text are not masked. The values live only in memory for the request; the audit chain (`request.masked`), the `X-Router-Masked` header, the dry-run and the chat inspector show the types and counts, never the values. In the policy language it is `route: { mask: true }`.
- **Use cases and an evaluation brief.** [`examples/use-cases`](examples/use-cases/README.md): fifteen people and agents ask real questions under one policy with all three rule outcomes; `make use-cases` runs them against a fresh instance and checks every outcome, in CI too. [EVALUATE.md](EVALUATE.md) is the brief for a person or an agent judging whether Sluss is fit: the claims to test, what to run, what to try to break, how to write it up.
- **IBANs written in groups of four** (`SE45 5000 0000 …`), as they are printed on invoices, are detected and validated; an IBAN now counts as personal data, like a card number.

## v1.5.1 — 2026-11-08

More phone formats are caught, and dates and order numbers no longer pass for phone numbers.

### Protection
- **More phone formats, fewer false alarms.** Phone numbers written with `00` instead of `+`, with the area code in parentheses (`(555) 123-4567`, `(08) 123 456 78`, `+1 (555) …`) and North-American `555-123-4567` / `555.123.4567` are caught, in questions and in answers. A date (`08-11-2024`) and a number labelled as an order, invoice, case, customer or account number no longer count as a phone number. The corpus has three new examples (49).

## v1.5.0 — 2026-11-08

What comes back is checked too: an answer that holds a key or a personal identifier the question did not is flagged.

### Protection
- **The answer is checked too.** Every answer is read with the same value detectors as the question (keys and tokens, personal identity numbers, e-mail addresses, phone numbers, postal addresses, card numbers, IBANs). What the answer holds that the question did not is flagged: in the request log (`answer_flags`), the audit log (`response.flagged`, types only), `/metrics` (`router_answer_flags_total`), the `X-Router-Answer-Flags` header of a non-streamed answer, and the chat inspector. It never blocks or changes the answer; a streamed answer is checked after it has ended, so nothing waits.

## v1.4.0 — 2026-11-08

A local second opinion: a model on your own hardware that may only make a decision stricter.

### Protection
- **A local second opinion that may only make a decision stricter.** Name one of your local models in `ROUTER_SECOND_OPINION_MODEL` and it reads every question after the rules: it can add a kind of data the rules did not see (a name with context, an illness in plain words, a deal described without a financial term), never remove one, and the rule stays the primary reason. A cloud model is refused, so the question never leaves the machine to be classified. Bounded by `ROUTER_SECOND_OPINION_TIMEOUT` (500 ms); past it the rules decide alone. The verdict is in the decision reasons, the dry-run, the request log and the chat inspector (*second opinion from the local model …*), and `router_second_opinion_total` counts the outcomes. The model is asked not to think (`enable_thinking: false`, `/no_think`), so a reasoning model answers in time; a model that gives no answer counts as *empty*, not as *nothing to add*.
- **Measured.** On the demo's local model the second opinion raised the share of sensitive examples flagged from 30 to 36 of 39, with one harmless question over-flagged as code; median 0.6 s per decision. The table on *What Sluss catches* has the column.

## v1.3.0 — 2026-11-07

Built to be audited: a brake on the login, hardening headers, an anchored audit chain, signed images, and an honest measure of what the rules catch.

### Protection
- **More identifiers are caught.** Phone numbers as people write them (`070-123 45 67`, `+46 70 …`), Swedish postal addresses (a street with a house number and a postcode), sick leave, burnout and chemotherapy as health words, and code pasted without fences.
- **What the rules catch is measured and published.** A fixed set of 46 examples runs with every change (`internal/classifier/catch_corpus_test.go`); the manual page *What Sluss catches, and what it does not* carries its numbers and the documented misses, and the test fails if the page falls out of date.

### Positioning
- **The AI gateway whose decisions you can read.** README and the manual now say why the rules are not another AI, what that costs, and how to close the gap.

### Fixed
- **The chat shows the built-in test answer.** The mock could not stream, so the chat rendered nothing until a real model was connected, although the API answered. The mock now streams like a provider.

### Supply chain
- **Signed images and a bill of materials.** Every image is signed with Sigstore (keyless, bound to the build workflow's identity) and carries an SPDX SBOM as an attestation; releases have the SBOM attached as a file. `cosign verify` checks both; the self-host guide shows how.
- **Known vulnerabilities stop a merge.** CI runs `govulncheck` on every change. Sluss is built with Go 1.26.10; the 1.25 line is no longer maintained and carried twelve standard-library vulnerabilities the code calls.

### Evidence
- **The audit chain is anchored outside the machine.** A hash chain cannot by itself show that someone with disk access did not rewrite the file from a chosen point and recompute every later hash. Every hour Sluss now logs an `audit anchor` line with the last record's sequence number and hash; shipped with the log to a SIEM, that line is the proof. `audit-verify -anchor <seq>:<hash>` checks an export against it, and `GET /router/audit/anchor` returns the current anchor. `ROUTER_AUDIT_ANCHOR_INTERVAL` sets the interval.

### Security
- **The login form brakes password guessing.** After five wrong passwords for an account (twenty for a client address) within fifteen minutes, further attempts are refused for a wait that doubles each time, up to fifteen minutes. Every wrong password and every brake is in the audit log (`console.login_failed`, `console.login_throttled`), with the address it came from.
- **Browser hardening headers on every response:** a Content-Security-Policy that allows this origin only, no framing, no content sniffing, a referrer policy and a permissions policy. `Strict-Transport-Security` is sent behind a TLS-terminating proxy.
- **`/metrics` needs a key.** The console gate opens it (a signed-in admin, an admin key, the break-glass password), and `ROUTER_METRICS_TOKEN` is a separate bearer token for the scraper, so Prometheus never holds an admin key. The new `GET /version` says which build runs, with no key and no secret in it; the deploy check uses it.

## v1.2.2 — 2026-11-06

### Documentation
- **A model server on the same machine as the container.** Inside the container, `localhost` is the container itself, so Ollama or vLLM on the host was unreachable when given `http://localhost:11434`. The self-host guide's run command and the Compose file now add `host.docker.internal`, and Quick start and troubleshooting say which address to use and that the server must listen on all interfaces.

## v1.2.1 — 2026-11-05

A fresh install works as the documentation says.

### Fixed
- **Your own models work without an OpenRouter key.** Before, the models added in the console were only used when `OPENROUTER_API_KEY` was set, so an install with only local hardware (or no internet) never routed to them. A provider connection may now leave the key variable empty, for a local server that takes no key.
- **A container with no provider answers.** The documented built-in test answer did not exist in the image: the first question failed with a connection error. Until a real model is connected, every answer now says plainly that no model is connected yet.
- **`docker compose up` works without the search profile.** `SEARXNG_SECRET` was required even when SearXNG was not started.

### Documentation
- The README try-out needs no second terminal, routes the personal-data example locally, and shows how to open the console.
- The self-host guide pins v1.2.1, explains the three ways into the console (named accounts, the company account, break-glass), and tells air-gapped installs which two outbound checks to turn off.
- `deploy/example.env` and the Compose file carry the settings they lacked (shadow policy, profile, MCP, pricing sync, banner) and describe the break-glass login correctly.
- The manual says who can sign in, what to do when locked out, that the client secret is optional for single sign-on, and that `/metrics` needs no sign-in.

## v1.2.0 — 2026-11-01

Sharper protection, a trustworthy audit chain, and Sluss as a multi-user service.

### Protection
- **A pasted key is caught.** A prompt that *contains* an API key, token or private key (AWS, `sk-…`, GitHub, Slack, PEM, `aws_secret_access_key`) is classified as secrets, even when it never says "key". Before, a pasted AWS key could reach a cloud model.
- **Swedish and NATO/EU security markings.** The protection levels and the law (*begränsat hemlig*, *säkerhetsskyddslagen*, …), stamps written in capitals (`HEMLIG`, `KONFIDENTIELL`, `KVALIFICERAT HEMLIG`), and NATO/EU markings classify as security-classified. Lower-case everyday words do not.
- **Rules match every kind of data in a question**, not only the strongest. A rule that blocks classified material now fires when the same question also holds a key. Stricter, never weaker. The dry-run and the inspector show every class found.

### Evidence
- **The audit chain cannot fork.** During an overlapping deploy two containers could append to the same chain, which then failed verification although nothing was changed. Each record now locks the file and continues from the record that is really last.
- **`audit-verify` explains a broken chain** line by line: a changed record, a removed record, or two writers at once — and says so plainly when every record is intact and none is missing.

### People
- **One chat history per person.** Before, admins, the break-glass login and demo-link guests shared one history. Each identity now has its own, and the browser copy is per person.
- **Your profile** (`/me`): who you are and how you signed in, change the password of a local account, download or delete your chat history, sign out. Reached from your name in the menu.
- **The console shows who is signed in**, and marks a login with the break-glass password.

### Docs
- New manual pages: **How Sluss picks a model** (the three steps, what a model's level means) and **Works with your stack** (web filters, an AI proxy you already run, chat apps).
- `docs/README.md` explains what lives in `manual/` and in `docs/`; `AGENTS.md` starts with a section for agents that install or operate Sluss; `llms.txt` indexes it all.

## v1.1.0 — 2026-10-31

A new chat, an inspector that shows what Sluss decided and what was sent, and a console that is easier to find your way around.

### Chat
- **A modern assistant layout.** History on the left, grouped by day and searchable; a centred message box on an empty chat; Enter sends and Shift+Enter starts a new line; Stop while an answer streams; files can be dropped in. Answers render as Markdown — code blocks with a copy button, tables, lists — through a renderer that escapes everything a model writes, so an answer can never inject markup or script. Copy on every answer, Regenerate on the latest.
- **Inspector beside the chat.** Each answer gets one short line in the flow (`● deepseek · stayed local · personal data`); the details sit in foldable cards on the right, each with a one-line summary when folded:
  - **This chat** — how many answers stayed local, went to the cloud or were blocked.
  - **Route** — task and how sure the classifier was, risk, kind of data, the policy rules that matched, model, provider, local or cloud, fallback.
  - **Context** — what was actually sent: messages, size, whether the data came from earlier in the chat, attachments, web sources.
  - **Output** — time to the first word, total time, tokens, cost, request id.
  - **Setup** — model, web search, who you are, which version runs.

  Employees see a plain version without rule ids, providers or costs.
- **A blocked question is never sent again.** The blocked turn is held back from later messages, so a secret in it does not ride along or keep steering the rest of the chat.

### Console
- **Model panel.** Click a model on Models: status, a live test, the provider's own model list with Use this, settings with explanations, and the last 24 hours of traffic and failures. "Needs you" on the Overview links straight to a failing model.
- **Connect clients** inside the console, with copy buttons and a key field that fills every recipe in the browser only.
- **The manual opens inside the console**, so the menu is one click away.
- **Clearer blocks.** When a request is blocked because no allowed model could take it, the reason now names the local models that were skipped and why (for example below the minimum tier for the task).

### Operations
- **Boot banner.** On start Sluss prints its version, commit, console address, data directory and update-check setting, plus one JSON line for log pipelines (`ROUTER_LOG_BANNER=off` for JSON only).
- New response headers for clients that want to show the routing: `X-Router-Risk`, `X-Router-Selected-Provider`, `X-Router-Policy-Rules`, `X-Router-Task-Confidence`, `X-Router-Prompt-Tokens` — classification and numbers only, never content.
- The image's version label now reads the release tag (`v1.1.0`).

## v1.0.0 — 2026-10-29

The first release: a self-hosted AI gateway an EU organisation can put between its people, its tools and AI models, with control before every call and evidence after it.

### Control before the call
- **Two wire formats.** OpenAI chat completions and Anthropic messages, with streaming and tool use, so existing SDKs, coding tools and agents work by changing one address.
- **Deterministic classification.** Every prompt is read by fixed rules, never by an AI: task type, risk, and kind of data — secrets, personal data (including Swedish personal identity numbers), security-classified, health, financial, legal, source code. Attached documents are classified as text; unreadable attachments are their own class.
- **Fail-closed policy.** Rules decide where each kind of data may go. When no allowed model exists, the request is stopped and recorded — never sent somewhere else to get an answer. Compliance packs for NIS2, DORA, GDPR and personal data, or rules clicked together in the console.
- **Agent tool gating.** Declared tools are classified read, write, external or destructive, and policy can keep a delete-capable agent on your own hardware.
- **Your own models.** Any OpenAI-compatible server (vLLM, Ollama, LM Studio, a DGX or RTX box) tagged local; personal data stays there. A live Test per provider shows what each server actually serves, and switches a model in one click when a lab box changes.

### Evidence after it
- **Hash-chained audit log** with an offline verifier, so an auditor can check that nothing was changed.
- **Incident evidence** for the NIS2 24-hour and 72-hour reports, a gap report for a shadow policy, and a control report.
- **Request log** that explains every decision in plain words: what it was, where it went, which rule decided, and — with company sign-in — who asked.

### Fits the organisation's IT
- **Sign in with the company account** over OpenID Connect (Microsoft Entra ID, Okta, Google, Keycloak). Sluss keeps no employee accounts; groups decide who administers and which department a request belongs to.
- **Rollout kit** for Intune, Jamf and Fleet: scripts that point developer tools at Sluss, a deny list and block page for the DNS filter or web gateway, step-by-step guides for Defender, Cloudflare, Umbrella and Zscaler, and a daily per-device check of whether AI services can still be reached directly.
- **Company AI chat** as the place people land instead of ChatGPT: file attachments, web search through your own SearXNG (skipped when a prompt holds sensitive data), and chat history per person.

### Runs anywhere
- **One container, one volume.** SQLite under `/data`, no external database. Docker, Docker Compose, EasyPanel or AgentHotel; works air-gapped.
- **A console that shows what needs you first**, in six sections, with a manual written for administrators without specialist training.
- **Version page** that says which release runs, whether a newer one exists and what it changes, and how to upgrade the way you deployed — Sluss never upgrades itself.
- **Hot reload** of models, providers and rules without a restart.

Open source under AGPL-3.0. A control and evidence tool, not a certificate of legal compliance.
