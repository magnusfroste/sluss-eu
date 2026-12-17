// Package server wires the HTTP router. It exposes a single New() that
// returns an http.Handler with all middleware and routes registered.
package server

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/magnusfroste/sluss/internal/apikeys"
	"github.com/magnusfroste/sluss/internal/audit"
	"github.com/magnusfroste/sluss/internal/auth"
	"github.com/magnusfroste/sluss/internal/bandit"
	"github.com/magnusfroste/sluss/internal/budget"
	"github.com/magnusfroste/sluss/internal/contextproc"
	"github.com/magnusfroste/sluss/internal/decisioncache"
	"github.com/magnusfroste/sluss/internal/engine"
	"github.com/magnusfroste/sluss/internal/eventlog"
	"github.com/magnusfroste/sluss/internal/experiment"
	"github.com/magnusfroste/sluss/internal/health"
	"github.com/magnusfroste/sluss/internal/history"
	"github.com/magnusfroste/sluss/internal/middleware"
	"github.com/magnusfroste/sluss/internal/outcomes"
	"github.com/magnusfroste/sluss/internal/policy"
	"github.com/magnusfroste/sluss/internal/provider"
	"github.com/magnusfroste/sluss/internal/providercfg"
	"github.com/magnusfroste/sluss/internal/regime"
	"github.com/magnusfroste/sluss/internal/retention"
	"github.com/magnusfroste/sluss/internal/secondopinion"
	"github.com/magnusfroste/sluss/internal/spend"
)

type Config struct {
	Logger                 *slog.Logger
	KeyStore               auth.KeyStore
	Provider               provider.Adapter // legacy: used when Engine is nil
	ContextPipeline        *contextproc.Pipeline
	ContextPipelineEnabled bool
	PromptAdapter          *provider.PromptAdapter
	Readiness              []ReadyzChecker

	// Routing engine (Sprint 05). Optional — if nil, Provider is used directly.
	Engine   *engine.Engine
	Adapters map[string]provider.Adapter // provider ID → adapter
	// RosterReloader, when set, applies Models/Providers edits live
	// (ISSUE-115) and owns the live adapter set. Nil → edits need a restart.
	RosterReloader    *RosterReloader
	PolicyCache       *policy.Cache
	ShadowPolicyCache *policy.Cache
	// PolicyBaselinePath is the ROUTER_POLICY_PATH value (verbatim; "" = built-in
	// default) — the baseline the policy console's rollback returns to (ISSUE-093).
	PolicyBaselinePath string

	// Observability (Sprint 06). All optional.
	HealthTracker     *health.Tracker
	SpendTracker      *spend.Tracker
	EventQueue        *eventlog.Queue
	ComparisonTracker *eventlog.ComparisonTracker
	RequestLog        *eventlog.RequestLogTracker
	History           *history.Store // durable SQLite history (ISSUE-070); optional
	RegistryVersion   string         // shown on dashboard

	// Feedback (Sprint 07). Optional.
	OutcomeStore *outcomes.Store

	// Security (Sprint 08). Optional audit trail for blocked requests and
	// control-plane changes (ISSUE-044).
	Auditor audit.Sink

	// Retention/privacy settings (ISSUE-045). Optional; gates prompt logging.
	Retention *retention.Settings

	// Budget caps (ISSUE-051). Optional; blocks or downgrades over-budget scopes.
	Budget *budget.Evaluator

	// Route decision cache (ISSUE-052). Optional; caches low-risk decisions.
	DecisionCache *decisioncache.Cache

	// Premium-tier per-token pricing (micros per million tokens) for the
	// dashboard "saved vs all-premium" baseline. Optional.
	PremiumInputMicrosPerMTok  int64
	PremiumOutputMicrosPerMTok int64
	PremiumBaselineModel       string

	// Green receipt (estimated energy/CO2e saved). Optional; zero disables.
	EnergyWhPerMTokByModel map[string]float64
	PremiumEnergyWhPerMTok float64
	GridCO2eGramsPerKWh    float64

	// DashboardPassword, when set, gates the dashboard behind browser-friendly
	// HTTP Basic Auth instead of the Bearer + admin-role gate. Lets you open the
	// dashboard URL directly and log in.
	DashboardPassword string

	// Updates checks the public repository for a newer version (ISSUE-138);
	// nil disables the Version page's check.
	Updates *UpdateChecker

	// SearchURL (ROUTER_SEARCH_URL) is a SearXNG-compatible endpoint the chat
	// may query when the user asks for web search (ISSUE-129). Empty = off.
	SearchURL string

	// OIDC, when enabled, adds "Sign in with the company account" (ISSUE-130):
	// employees get an identified chat session, admin groups get the console.
	// Needs a data dir (sessions are DB-backed).
	OIDC *OIDCConfig

	// Roster, when set (a data dir is configured), is the SQLite-backed source of
	// truth for the roster — provider connections and routable models (ISSUE-073).
	// It enables CRUD on the Models and Providers pages, persisted to history.db.
	// Nil (no data dir) → both pages are read-only over the live registry.
	Roster providercfg.RosterStore

	// ErrorRing, when set, is the in-memory ring of recent upstream failures
	// surfaced by the recent_errors MCP tool for live debugging.
	ErrorRing *eventlog.ErrorRing

	// MCPEnabled mounts the read-only MCP surface at POST /mcp (ISSUE-074), gated
	// behind the same Bearer API key or dashboard password as the rest. Off by
	// default; enable with ROUTER_MCP_ENABLED. Requires Engine.
	MCPEnabled bool

	// MCPWriteEnabled additionally exposes the mutating MCP tools (mint_key,
	// revoke_key, create_demo_link) so an agent can drive prospect outreach.
	// Off by default (ROUTER_MCP_WRITE_ENABLED) — the surface stays read-only
	// unless opted in. Still admin-gated and audited.
	MCPWriteEnabled bool

	// Council mode (Fusion-inspired). CouncilTasks is the set of task classes that
	// deliberate across a panel of the top-N routed models (non-streaming only)
	// and return the consensus answer; empty disables it. CouncilSize caps the
	// panel (default 3). Slow path only.
	CouncilTasks map[string]bool
	CouncilSize  int

	// Live policy A/B (Fas 4). ExperimentPolicyCache holds the variant policy;
	// Experiment configures the traffic split. When enabled, a deterministic share
	// of traffic (bucketed by tenant+project) is served the variant and tagged with
	// its arm. Disabled by default.
	ExperimentPolicyCache *policy.Cache
	Experiment            experiment.Config

	// Bandit (Fas 4), when set, receives per-(task, model) realized rewards from
	// the request path so the engine can learn online. Optional.
	Bandit *bandit.Bandit

	// AuditChain, when set (a data dir is configured), is the tamper-evident
	// hash-chained audit log (ISSUE-075). Mounts GET /router/audit/export behind
	// the admin gate so the chain can be handed to an auditor and verified
	// offline with cmd/audit-verify.
	AuditChain *audit.ChainSink
	// AuditRotateMB is ROUTER_AUDIT_ROTATE_MB as configured, for the Audit
	// log page; empty when the log is never sealed by itself.
	AuditRotateMB string

	// Compliance report inputs (ISSUE-076). AuditMemory is the bounded in-memory
	// audit window used for event breakdowns; ConservativeMode/BudgetUSD are the
	// env-derived control facts shown under Kontrollstatus.
	AuditMemory      *audit.MemorySink
	ConservativeMode bool
	BudgetUSD        float64

	// KeyManager, when set (a data dir is configured), provisions DB-backed API
	// keys per department (ISSUE-079). Mounts the admin-gated /router/keys API.
	KeyManager *apikeys.Manager

	// SecondOpinion, when set, is the local model that may only make a
	// decision stricter (ISSUE-163). nil = off.
	SecondOpinion *secondopinion.Classifier
	// MetricsToken (ROUTER_METRICS_TOKEN), when set, is a bearer token that
	// opens GET /metrics for a scraper. Admin keys and the break-glass
	// password open it too.
	MetricsToken string
	// PublicURL (ROUTER_PUBLIC_URL), when set, is the site's public base URL used
	// for the landing page's canonical/OpenGraph tags and the sitemap. Empty is
	// fine — links degrade to relative and canonical is omitted.
	PublicURL string

	// Profile (ROUTER_PROFILE) is the explicit regime profile key (nis2 | dora |
	// gdpr | eu) flavouring the control report and public label. Empty derives it
	// from the active policy pack (ISSUE-094).
	Profile string
}

// New returns the full Sluss handler: the API every edition serves
// (RegisterAPI) and the console on top of it.
func New(cfg Config) http.Handler {
	mux := http.NewServeMux()
	chat := RegisterAPI(mux, cfg)
	registerConsole(mux, cfg, chat)
	return Wrap(mux, cfg.Logger)
}

// Wrap adds the middleware every Sluss handler runs behind: security
// headers, a request id and the request log.
func Wrap(h http.Handler, logger *slog.Logger) http.Handler {
	return middleware.SecurityHeaders(middleware.RequestID(middleware.Logger(logger)(h)))
}

// RegisterAPI mounts the data plane on mux: health and version, the OpenAI
// and Anthropic wire formats, model discovery, the decision dry-run and
// outcome feedback. These are what a client or an agent talks to, and every
// edition of Sluss serves them the same way; the console (or Sluss-lite's
// pages) is mounted beside them. It returns the chat handler, which the
// console's demo chat delegates to.
func RegisterAPI(mux *http.ServeMux, cfg Config) http.Handler {
	mux.HandleFunc("GET /healthz", HealthzHandler())
	mux.HandleFunc("GET /readyz", ReadyzHandler(cfg.Readiness...))

	// Which build runs, with no secret in it: what a deploy check or an
	// operator's curl needs, without a key.
	mux.HandleFunc("GET /version", VersionJSONHandler(cfg.SecondOpinion.Mode()))

	chat := ChatCompletionsHandler(cfg.Provider, ChatOptions{
		ContextPipeline:        cfg.ContextPipeline,
		ContextPipelineEnabled: cfg.ContextPipelineEnabled,
		PromptAdapter:          cfg.PromptAdapter,
		Logger:                 cfg.Logger,
		Engine:                 cfg.Engine,
		Adapters:               cfg.Adapters,
		AdapterSource:          cfg.adapterSource(),
		PolicyCache:            cfg.PolicyCache,
		ShadowPolicyCache:      cfg.ShadowPolicyCache,
		SecondOpinion:          cfg.SecondOpinion,
		HealthTracker:          cfg.HealthTracker,
		EventQueue:             cfg.EventQueue,
		Auditor:                cfg.Auditor,
		Retention:              cfg.Retention,
		Budget:                 cfg.Budget,
		DecisionCache:          cfg.DecisionCache,
		RegistryVersion:        cfg.RegistryVersion,
		CouncilTasks:           cfg.CouncilTasks,
		CouncilSize:            cfg.CouncilSize,
		ExperimentPolicyCache:  cfg.ExperimentPolicyCache,
		Experiment:             cfg.Experiment,
		Bandit:                 cfg.Bandit,
	})
	mux.Handle("POST /v1/chat/completions",
		auth.Middleware(cfg.KeyStore)(auth.RequireScope(auth.ScopeChatCompletions)(chat)))

	// Anthropic Messages API shim (POST /v1/messages): translates to/from the
	// OpenAI-shaped path so Anthropic-native clients (Claude Code, Codex, the
	// Anthropic SDKs) can point at the router too. Same auth/scope as chat.
	mux.Handle("POST /v1/messages",
		auth.Middleware(cfg.KeyStore)(auth.RequireScope(auth.ScopeChatCompletions)(AnthropicMessagesHandler(chat))))

	// OpenAI-compatible model discovery. Requires a valid key (like OpenAI) but
	// no granular scope — listing models is read-only and benign.
	if cfg.Engine != nil {
		mux.Handle("GET /v1/models",
			auth.Middleware(cfg.KeyStore)(AnthropicModelsNegotiator(cfg.Engine, ModelsHandler(cfg.Engine))))
	}

	if cfg.Engine != nil {
		decision := DecisionHandler(DecisionOptions{
			Engine:        cfg.Engine,
			PolicyCache:   cfg.PolicyCache,
			Logger:        cfg.Logger,
			SecondOpinion: cfg.SecondOpinion,
		})
		mux.Handle("POST /router/decision",
			auth.Middleware(cfg.KeyStore)(auth.RequireScope(auth.ScopeRouterDecision)(decision)))
	}

	// Outcome feedback API (ISSUE-039).
	if cfg.OutcomeStore != nil {
		outcome := OutcomeHandler(OutcomeOptions{Store: cfg.OutcomeStore, Logger: cfg.Logger})
		mux.Handle("POST /router/outcomes",
			auth.Middleware(cfg.KeyStore)(auth.RequireScope(auth.ScopeRouterOutcomes)(outcome)))
	}

	return chat
}

// registerConsole mounts the full Sluss console beside the API: the public
// landing page and manual, the admin gate (named users, OIDC, break-glass),
// the dashboard, policy, compliance and audit pages, keys, models, providers,
// rollout, the demo chat and the MCP surface. chat is the handler
// RegisterAPI mounted, which the demo chat delegates to.
func registerConsole(mux *http.ServeMux, cfg Config, chat http.Handler) {
	// Public landing page + SEO/AEO surface at the bare root. Everything
	// operational stays behind the dashboard gate; this is the only crawlable
	// page. favicon/robots/sitemap/llms are public too.
	// Regime profile (ISSUE-094): explicit ROUTER_PROFILE wins, else derived from
	// the active policy pack — flavours the public label and the control report.
	activePolicyVersion := ""
	if cfg.PolicyCache != nil {
		if p, ok := cfg.PolicyCache.Active(policy.Scope{}); ok {
			activePolicyVersion = p.Version()
		}
	}
	prof := regime.Resolve(cfg.Profile, activePolicyVersion)
	landingOpts := LandingOptions{PublicURL: cfg.PublicURL, ProfileLabel: prof.LandingLbl}
	mux.HandleFunc("GET /{$}", LandingHandler(landingOpts))
	// Public "Connect" catalog — how to point clients/agents/IDEs at the router.
	mux.HandleFunc("GET /connect", ConnectHandler(landingOpts))
	mux.HandleFunc("GET /favicon.svg", FaviconHandler())
	mux.HandleFunc("GET /favicon.ico", FaviconICOHandler())
	mux.HandleFunc("GET /robots.txt", RobotsHandler(landingOpts))

	// The manual (ISSUE-133): public product instructions with this
	// instance's address filled in; raw Markdown at /manual/<page>.md.
	// A signed-in admin reads it inside the console frame (ISSUE-146);
	// manualAuth is set below once the session store exists.
	var manualAuth *AdminAuth
	manualPage := ManualHandler(ManualOptions{PublicURL: cfg.PublicURL, Logger: cfg.Logger})
	manualH := func(w http.ResponseWriter, r *http.Request) {
		if manualAuth != nil {
			manualAuth.Optional(manualPage)(w, r)
			return
		}
		manualPage(w, r)
	}
	mux.HandleFunc("GET /manual", manualH)
	mux.HandleFunc("GET /manual/{page}", manualH)

	// Dashboard (no auth — read-only aggregated stats).
	htmlH, dataH := DashboardHandler(DashboardOptions{
		Spend:                      cfg.SpendTracker,
		Health:                     cfg.HealthTracker,
		Outcomes:                   cfg.OutcomeStore,
		Comparisons:                cfg.ComparisonTracker,
		RequestLog:                 cfg.RequestLog,
		History:                    cfg.History,
		Logger:                     cfg.Logger,
		Version:                    cfg.RegistryVersion,
		PremiumInputMicrosPerMTok:  cfg.PremiumInputMicrosPerMTok,
		PremiumOutputMicrosPerMTok: cfg.PremiumOutputMicrosPerMTok,
		PremiumBaselineModel:       cfg.PremiumBaselineModel,
		EnergyWhPerMTokByModel:     cfg.EnergyWhPerMTokByModel,
		PremiumEnergyWhPerMTok:     cfg.PremiumEnergyWhPerMTok,
		GridCO2eGramsPerKWh:        cfg.GridCO2eGramsPerKWh,
		Engine:                     cfg.Engine,
		AuditMemory:                cfg.AuditMemory,
		Bandit:                     cfg.Bandit,
		ConservativeMode:           cfg.ConservativeMode,
		ErrorRing:                  cfg.ErrorRing,
		PolicyCache:                cfg.PolicyCache,
	})
	// Admin console gate. With a data dir (History) we use named-user sessions
	// (login page + break-glass env password + Bearer admin), so console actions
	// are attributable to a person in the audit trail. Without a data dir, keep
	// the legacy Basic Auth / Bearer gate.
	var dashGuard func(http.HandlerFunc) http.Handler
	// demoGuard protects the live demo chat. It admits the least-privileged
	// demo-link role in addition to admins; only the /chat routes use it.
	var demoGuard func(http.HandlerFunc) http.Handler
	if cfg.History != nil {
		adminAuth := &AdminAuth{Sessions: NewSessionStore(cfg.History), Store: cfg.History,
			BreakGlass: cfg.DashboardPassword, KeyStore: cfg.KeyStore, Auditor: cfg.Auditor}
		if cfg.OIDC.Enabled() {
			oidc := NewOIDC(*cfg.OIDC, adminAuth, cfg.Auditor, cfg.PublicURL, cfg.Logger)
			adminAuth.SSO = oidc.Button()
			mux.HandleFunc("GET "+oidcStartPath, oidc.StartHandler())
			mux.HandleFunc("GET "+oidcCallbackPath, oidc.CallbackHandler())
		}
		mux.HandleFunc("GET /router/login", adminAuth.LoginHandler())
		mux.HandleFunc("POST /router/login", adminAuth.LoginHandler())
		mux.HandleFunc("POST /router/logout", adminAuth.LogoutHandler())
		mux.HandleFunc("GET /router/logout", adminAuth.LogoutHandler())
		dashGuard = adminAuth.Require
		demoGuard = adminAuth.RequireDemo
		manualAuth = adminAuth
		// Shareable CISO demo link: /demo?token=<token> starts a demo-only session.
		mux.HandleFunc("GET /demo", DemoEntryHandler(adminAuth, cfg.History, cfg.Auditor))
		// Named-user admin page (audited actor = the logged-in user).
		mux.Handle("GET /router/users", dashGuard(UsersPageHandler(cfg.History, cfg.Auditor)))
		mux.Handle("GET /router/whoami", dashGuard(WhoAmIHandler()))
		mux.Handle("POST /router/users", dashGuard(UsersAddHandler(cfg.History, cfg.Auditor)))
		mux.Handle("POST /router/users/disable", dashGuard(UsersDisableHandler(cfg.History, cfg.Auditor)))
	} else {
		dashGuard = func(h http.HandlerFunc) http.Handler {
			if cfg.DashboardPassword != "" {
				return dashboardBasicAuth(cfg.DashboardPassword, http.HandlerFunc(h))
			}
			return auth.Middleware(cfg.KeyStore)(auth.RequireRole(auth.RoleAdmin)(http.HandlerFunc(h)))
		}
		demoGuard = dashGuard
	}
	mux.Handle("GET /router/dashboard", dashGuard(htmlH))
	mux.Handle("GET /router/dashboard/data", dashGuard(dataH))
	// Prometheus metrics: model names, volumes and error rates are for the
	// operator, not the internet. The same gate as the console opens them (a
	// signed-in admin, an admin key, the break-glass password);
	// ROUTER_METRICS_TOKEN is a separate bearer token for the scraper, so
	// Prometheus never holds an admin key.
	prom := promhttp.Handler()
	mux.Handle("GET /metrics", metricsToken(cfg.MetricsToken, prom, dashGuard(prom.ServeHTTP)))

	// Policy console (ISSUE-093): view the active policy + dry-run a prompt
	// (which rule fires, model/tier/egress or a fail-closed block). No provider
	// call. The "firewall for data egress" the CISO sees and tests.
	if cfg.Engine != nil {
		mux.Handle("GET /router/policy", dashGuard(PolicyPageHandler(PolicyPageOptions{
			Engine: cfg.Engine, Cache: cfg.PolicyCache, Version: cfg.RegistryVersion,
			Retention: cfg.Retention, History: cfg.History, ResetAvailable: cfg.History != nil,
		})))
		mux.Handle("POST /router/policy/dryrun", dashGuard(PolicyDryRunHandler(cfg.Engine, cfg.PolicyCache, cfg.SecondOpinion)))
		// No-YAML rule editing (ISSUE-093 pt 1): firewall-style rules authored in
		// the console, hot-activated (audited), with rollback to the baseline.
		if cfg.History != nil && cfg.PolicyCache != nil {
			ruleOpts := PolicyRulesOptions{
				Engine: cfg.Engine, Cache: cfg.PolicyCache, History: cfg.History,
				Auditor: cfg.Auditor, BaselinePath: cfg.PolicyBaselinePath,
			}
			mux.Handle("POST /router/policy/rules", dashGuard(PolicyRuleAddHandler(ruleOpts)))
			mux.Handle("POST /router/policy/rules/delete", dashGuard(PolicyRuleDeleteHandler(ruleOpts)))
			mux.Handle("POST /router/policy/activate", dashGuard(PolicyActivateHandler(ruleOpts)))
			mux.Handle("POST /router/policy/rollback", dashGuard(PolicyRollbackHandler(ruleOpts)))
		}
		// Audited demo-data reset (ISSUE-096): clears operational data only; the
		// reset itself is recorded in the audit chain.
		if cfg.History != nil {
			mux.Handle("POST /router/data/reset", dashGuard(DataResetHandler(DataResetOptions{
				History: cfg.History, Spend: cfg.SpendTracker, RequestLog: cfg.RequestLog,
				Comparisons: cfg.ComparisonTracker, Errors: cfg.ErrorRing, Auditor: cfg.Auditor,
			})))
			// Audited per-tenant erasure (GDPR art. 17).
			mux.Handle("POST /router/data/erase-tenant", dashGuard(TenantEraseHandler(TenantEraseOptions{
				History: cfg.History, Spend: cfg.SpendTracker, KeyManager: cfg.KeyManager, Auditor: cfg.Auditor,
			})))
		}
	}

	// Compliance report (ISSUE-076): readable control report (markdown or
	// ?format=json) assembled from existing sources only. Admin-gated.
	chainPath := ""
	if cfg.AuditChain != nil {
		chainPath = cfg.AuditChain.Path()
	}
	// Shadow-AI gap report (ISSUE-095): monitor-mode numbers — what the shadow
	// compliance pack WOULD have done with sensitive prompts. The CISO hook.
	mux.Handle("GET /router/gap-report", dashGuard(GapReportHandler(GapReportOptions{
		Comparisons: cfg.ComparisonTracker,
		Engine:      cfg.Engine,
		ShadowCache: cfg.ShadowPolicyCache,
		Profile:     cfg.Profile,
	})))

	// Incident evidence pack (ISSUE-095 follow-up): windowed blocked/sensitive
	// traffic evidence for the NIS2 24h/72h reporting deadlines.
	if cfg.History != nil {
		mux.Handle("GET /router/incident-report", dashGuard(IncidentReportHandler(IncidentReportOptions{
			History: cfg.History, Engine: cfg.Engine, Cache: cfg.PolicyCache, Profile: cfg.Profile,
		})))
	}

	mux.Handle("GET /router/compliance/report", dashGuard(ComplianceReportHandler(ReportOptions{
		Profile: cfg.Profile,
		Dashboard: DashboardOptions{
			Spend: cfg.SpendTracker, Health: cfg.HealthTracker, Outcomes: cfg.OutcomeStore,
			History: cfg.History, Version: cfg.RegistryVersion,
			PremiumInputMicrosPerMTok:  cfg.PremiumInputMicrosPerMTok,
			PremiumOutputMicrosPerMTok: cfg.PremiumOutputMicrosPerMTok,
			PremiumBaselineModel:       cfg.PremiumBaselineModel,
			EnergyWhPerMTokByModel:     cfg.EnergyWhPerMTokByModel,
			PremiumEnergyWhPerMTok:     cfg.PremiumEnergyWhPerMTok,
			GridCO2eGramsPerKWh:        cfg.GridCO2eGramsPerKWh,
		},
		Engine:           cfg.Engine,
		PolicyCache:      cfg.PolicyCache,
		Health:           cfg.HealthTracker,
		AuditMemory:      cfg.AuditMemory,
		ConservativeMode: cfg.ConservativeMode,
		BudgetUSD:        cfg.BudgetUSD,
		AuditChainPath:   chainPath,
	})))

	// API-key provisioning (ISSUE-079): admin-gated mint/list/revoke of
	// DB-backed keys per department. Available only with a data dir (KeyManager).
	if cfg.KeyManager != nil && cfg.KeyManager.Enabled() {
		// Admin page (ISSUE-080) + JSON API (ISSUE-079). The page lives at
		// /router/keys; the JSON list moves to /router/keys/data (dashboard
		// convention). Browser forms POST to /router/keys and /router/keys/revoke
		// (no DELETE verb / JSON body from a form); the programmatic JSON mint
		// (POST /router/keys/mint) and DELETE revoke stay for API clients.
		mux.Handle("GET /router/keys", dashGuard(KeysPageHandler(cfg.KeyManager)))
		mux.Handle("GET /router/keys/data", dashGuard(KeysListHandler(cfg.KeyManager)))
		mux.Handle("POST /router/keys", dashGuard(KeysMintFormHandler(cfg.KeyManager)))
		mux.Handle("POST /router/keys/revoke", dashGuard(KeysRevokeFormHandler(cfg.KeyManager)))
		mux.Handle("POST /router/keys/mint", dashGuard(KeysMintHandler(cfg.KeyManager)))
		mux.Handle("DELETE /router/keys/{key_id}", dashGuard(KeysRevokeHandler(cfg.KeyManager)))
	}

	// Tamper-evident audit-chain export (ISSUE-075): streams the hash-chained
	// JSONL so an auditor can verify it offline (cmd/audit-verify). Admin-gated
	// like the rest of the control plane; entries carry no prompt text.
	if cfg.AuditChain != nil {
		// The chain's head right now (ISSUE-160): seq and entry_hash of the
		// last record. Kept somewhere else, it later proves the export was
		// not rewritten; audit-verify -anchor checks it.
		mux.Handle("GET /router/audit/anchor", dashGuard(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			a, ok := cfg.AuditChain.Head()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "the audit chain is empty"})
				return
			}
			_ = json.NewEncoder(w).Encode(a)
		}))
		// Sealed rotation (ISSUE-171). The list of sealed files, with the
		// SHA-256 of each; and sealing the current file by hand. Sealing
		// moves the file to the archive and continues the chain in a new
		// one. There is no way to delete a file from here.
		mux.Handle("GET /router/audit", dashGuard(AuditPageHandler(cfg.AuditChain, cfg.AuditRotateMB, cfg.Logger)))
		mux.Handle("POST /router/audit/seal", dashGuard(AuditSealHandler(cfg.AuditChain)))
		mux.Handle("GET /router/audit/segments", dashGuard(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			segs, err := cfg.AuditChain.Segments()
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			if segs == nil {
				segs = []audit.Segment{}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"sealed": segs})
		}))
		mux.Handle("POST /router/audit/rotate", dashGuard(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			seg, err := cfg.AuditChain.Rotate("admin", "sealed by hand")
			if err != nil {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(seg)
		}))
		mux.Handle("GET /router/audit/export", dashGuard(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Header().Set("Content-Disposition", `attachment; filename="audit-chain.jsonl"`)
			if err := cfg.AuditChain.ExportTo(w); err != nil && cfg.Logger != nil {
				cfg.Logger.Error("audit chain export failed", "err", err)
			}
		}))
	}

	// Full request log on its own page (the dashboard keeps stats/insights).
	logH := LogPageHandler(LogOptions{History: cfg.History, RequestLog: cfg.RequestLog, Logger: cfg.Logger, Version: cfg.RegistryVersion, Engine: cfg.Engine, Cache: cfg.PolicyCache})
	mux.Handle("GET /router/log", dashGuard(logH))

	// Models admin page (ISSUE-072): the primary roster — routable models with
	// tier/price/enabled. With a models config path it gets CRUD (add/edit/
	// re-tier/delete), persisted to the data volume; changes apply on restart.
	if cfg.Engine != nil {
		modelOpts := ModelsOptions{Engine: cfg.Engine, Logger: cfg.Logger,
			Version: cfg.RegistryVersion, Roster: cfg.Roster, Reloader: cfg.RosterReloader,
			History: cfg.History, RequestLog: cfg.RequestLog, ErrorRing: cfg.ErrorRing}
		mux.Handle("GET /router/models", dashGuard(ModelsPageHandler(modelOpts)))
		// Model panel (ISSUE-142): recent traffic and the provider's own list.
		mux.Handle("GET /router/models/activity", dashGuard(ModelActivityHandler(modelOpts)))
		mux.Handle("POST /router/models/served", dashGuard(ModelServedHandler(modelOpts)))
		// Per-row live test (ISSUE-098): works read-only too (registry fallback),
		// so it is registered regardless of roster CRUD.
		mux.Handle("POST /router/models/test", dashGuard(ModelTestHandler(modelOpts)))
		// Per-provider live test (ISSUE-134): served models + every routed model.
		mux.Handle("POST /router/providers/test", dashGuard(ProviderTestHandler(modelOpts)))
		mux.Handle("POST /router/models/slug", dashGuard(ModelSlugHandler(modelOpts)))
		if cfg.Roster != nil {
			mux.Handle("POST /router/models", dashGuard(ModelsAddHandler(modelOpts)))
			mux.Handle("POST /router/models/delete", dashGuard(ModelsDeleteHandler(modelOpts)))
		}
	}

	// Providers admin page: reusable connections (base_url + key_env), key status
	// (by env var name, never the value) and health. With a config path it also
	// gets CRUD (add/delete), persisted to the data volume.
	if cfg.Engine != nil {
		provOpts := ProvidersOptions{Engine: cfg.Engine, Health: cfg.HealthTracker, Logger: cfg.Logger,
			Version: cfg.RegistryVersion, Roster: cfg.Roster,
			Cache: cfg.PolicyCache, Auditor: cfg.Auditor, Reloader: cfg.RosterReloader}
		mux.Handle("GET /router/providers", dashGuard(ProvidersPageHandler(provOpts)))
		// Quick start (setup): live status of the four first-run steps, with
		// one-step "add a local model" and "keep personal data local".
		setupOpts := SetupOptions{Engine: cfg.Engine, Cache: cfg.PolicyCache, Roster: cfg.Roster,
			Reloader: cfg.RosterReloader, History: cfg.History, Auditor: cfg.Auditor, Logger: cfg.Logger,
			Rules: PolicyRulesOptions{Engine: cfg.Engine, Cache: cfg.PolicyCache, History: cfg.History,
				Auditor: cfg.Auditor, BaselinePath: cfg.PolicyBaselinePath}}
		// Rollout kit (ISSUE-128a): MDM scripts, deny list, web clip, block
		// page and per-device coverage. The report endpoint takes a department
		// key like /v1 does; the block page is public (a sinkhole points at it).
		rolloutOpts := RolloutOptions{History: cfg.History, PublicURL: cfg.PublicURL, Auditor: cfg.Auditor, Logger: cfg.Logger}
		mux.Handle("GET /router/rollout", dashGuard(RolloutPageHandler(rolloutOpts)))
		// Connect clients inside the console (ISSUE-143); /connect stays public.
		mux.Handle("GET /router/connect", dashGuard(ConsoleConnectHandler(cfg.PublicURL, cfg.Logger)))
		// Version and upgrades (ISSUE-138).
		activeUpdates = cfg.Updates
		mux.Handle("GET /router/system", dashGuard(VersionPageHandler(cfg.Updates, cfg.Logger, cfg.SecondOpinion.Describe())))
		mux.Handle("POST /router/system/check", dashGuard(VersionCheckHandler(cfg.Updates)))
		mux.Handle("GET /router/rollout/file/{name}", dashGuard(RolloutFileHandler(rolloutOpts)))
		mux.Handle("POST /router/coverage", auth.Middleware(cfg.KeyStore)(http.HandlerFunc(CoverageReportHandler(rolloutOpts))))
		mux.HandleFunc("GET /blocked", BlockedPageHandler(rolloutOpts))
		mux.Handle("GET /router/setup", dashGuard(SetupPageHandler(setupOpts)))
		mux.Handle("POST /router/setup/local", dashGuard(SetupLocalHandler(setupOpts)))
		mux.Handle("POST /router/setup/protect", dashGuard(SetupProtectHandler(setupOpts)))
		mux.Handle("GET /router/risk", dashGuard(RiskRegisterPageHandler(provOpts)))
		if cfg.Roster != nil {
			mux.Handle("POST /router/providers", dashGuard(ProvidersAddHandler(provOpts)))
			mux.Handle("POST /router/providers/delete", dashGuard(ProvidersDeleteHandler(provOpts)))
			// Risk register (ISSUE-093 pt 4): curated compliance tags per provider.
			mux.Handle("POST /router/providers/tags", dashGuard(ProvidersTagsHandler(provOpts)))
		}
	}

	// "Seeing is believing" demo (needs the routing engine + a browser-friendly
	// gate). The page and its send endpoint sit behind the same guard as the
	// dashboard; the send endpoint injects a demo tenant so no bearer key is
	// exposed in the browser, then delegates to the real chat handler.
	if cfg.Engine != nil {
		search := SearchOptions{URL: cfg.SearchURL, Auditor: cfg.Auditor, Logger: cfg.Logger}
		demoChat := demoTenantInjector(search.Middleware(chat))
		mux.Handle("GET /chat", demoGuard(DemoChatPageHandler(search.Enabled())))
		mux.Handle("POST /chat/send", demoGuard(demoChat.ServeHTTP))
		// Demo chat sessions persist server-side in SQLite (when a data dir is
		// set) so they survive restarts/redeploys; the browser falls back to
		// localStorage otherwise.
		getS, putS := DemoSessionsHandlers(cfg.History)
		mux.Handle("GET /chat/sessions", demoGuard(getS))
		// The signed-in person's own profile (ISSUE-155).
		mux.Handle("GET /me", demoGuard(ProfilePageHandler(cfg.History, cfg.Logger)))
		mux.Handle("POST /me/password", demoGuard(ProfilePasswordHandler(cfg.History, cfg.Auditor)))
		dlH, delH := ProfileHistoryHandler(cfg.History, cfg.Auditor)
		mux.Handle("GET /me/history", demoGuard(dlH))
		mux.Handle("POST /me/history/delete", demoGuard(delH))
		mux.Handle("PUT /chat/sessions", demoGuard(putS))
		// Chat inspector (ISSUE-145): tokens and cost of the caller's own request.
		mux.Handle("GET /chat/request", demoGuard(ChatRequestInfoHandler(cfg.History, cfg.RequestLog)))

		// Admin-managed demo quick prompts (the chips): served to the chat page
		// and CRUD'd from the Demo-prompts admin page. Seeded in the DB on boot.
		SeedQuickPrompts(cfg.History)
		mux.Handle("GET /chat/quickprompts", demoGuard(QuickPromptsHandler(cfg.History)))
		// Model picker data (ISSUE-098): admin-gated — the picker is a control-
		// panel feature; demo-link guests always route with Auto.
		mux.Handle("GET /chat/models", dashGuard(ChatModelsHandler(cfg.Engine)))
		mux.Handle("GET /router/prompts", dashGuard(PromptsPageHandler(cfg.History, cfg.PublicURL)))
		mux.Handle("POST /router/prompts", dashGuard(PromptsAddHandler(cfg.History)))
		mux.Handle("POST /router/prompts/delete", dashGuard(PromptsDeleteHandler(cfg.History)))
		mux.Handle("POST /router/prompts/reset", dashGuard(PromptsResetHandler(cfg.History)))
		mux.Handle("POST /router/prompts/sharelink", dashGuard(PromptsShareLinkHandler(cfg.History, cfg.Auditor)))
		// Named per-prospect demo links (ISSUE-089).
		mux.Handle("POST /router/demolinks", dashGuard(DemoLinksCreateHandler(cfg.History, cfg.Auditor)))
		mux.Handle("POST /router/demolinks/disable", dashGuard(DemoLinksDisableHandler(cfg.History, cfg.Auditor)))
	}

	// Read-only MCP surface (ISSUE-074): agents introspect routing decisions and
	// query spend/roster/health conversationally. Gated behind the same auth as
	// the API; off unless explicitly enabled. Never touches the fast path.
	if cfg.MCPEnabled && cfg.Engine != nil {
		mcpSrv := NewMCPServer(MCPOptions{
			Engine:        cfg.Engine,
			PolicyCache:   cfg.PolicyCache,
			SecondOpinion: cfg.SecondOpinion,
			Dashboard: DashboardOptions{
				Spend:                      cfg.SpendTracker,
				Health:                     cfg.HealthTracker,
				Outcomes:                   cfg.OutcomeStore,
				Comparisons:                cfg.ComparisonTracker,
				RequestLog:                 cfg.RequestLog,
				History:                    cfg.History,
				Logger:                     cfg.Logger,
				Version:                    cfg.RegistryVersion,
				PremiumInputMicrosPerMTok:  cfg.PremiumInputMicrosPerMTok,
				PremiumOutputMicrosPerMTok: cfg.PremiumOutputMicrosPerMTok,
				PremiumBaselineModel:       cfg.PremiumBaselineModel,
				EnergyWhPerMTokByModel:     cfg.EnergyWhPerMTokByModel,
				PremiumEnergyWhPerMTok:     cfg.PremiumEnergyWhPerMTok,
				GridCO2eGramsPerKWh:        cfg.GridCO2eGramsPerKWh,
			},
			History:      cfg.History,
			RequestLog:   cfg.RequestLog,
			Health:       cfg.HealthTracker,
			Roster:       cfg.Roster,
			Errors:       cfg.ErrorRing,
			KeyManager:   cfg.KeyManager,
			Auditor:      cfg.Auditor,
			PublicURL:    cfg.PublicURL,
			Profile:      cfg.Profile,
			WriteEnabled: cfg.MCPWriteEnabled,
			Version:      cfg.RegistryVersion,
		})
		mux.Handle("/mcp", mcpAuth(cfg.KeyStore, cfg.DashboardPassword)(mcpSrv.HTTPHandler()))
	}

}

// adapterSource returns the live adapter accessor when roster hot-reload is
// wired (ISSUE-115); nil keeps the static Adapters map.
func (cfg Config) adapterSource() func() map[string]provider.Adapter {
	if cfg.RosterReloader == nil {
		return nil
	}
	return cfg.RosterReloader.Adapters
}
