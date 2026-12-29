// Command sluss-lite is Sluss for a host of agents: the same API and routing
// core as cmd/router, with four plain pages instead of the console and none
// of the enterprise parts (no sign-in, users, audit chain, compliance reports
// or chat).
//
// The host is the identity. Each guest gets a key (its tenant), minted on the
// Keys page or through POST /router/keys/mint with the admin key, and asks
// for a model by its id. The built-in default policy applies, which passes an
// explicit model through; ROUTER_POLICY_PATH can name a pack, as in Sluss.
//
// Settings:
//
//	SLUSS_ADMIN_KEY     required, at least 16 characters: the pages, the key API
//	ROUTER_DATA_DIR     required (the image sets /data): keys, roster, history
//	ROUTER_ADDR         listen address, default :8080
//	ROUTER_POLICY_PATH  optional policy pack, e.g. builtin:pii-local
//	ROUTER_RETENTION_DAYS  how long the request history is kept
//	<KEY_ENV>           each provider's key, by the variable named on its row
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/magnusfroste/sluss/internal/apikeys"
	"github.com/magnusfroste/sluss/internal/audit"
	"github.com/magnusfroste/sluss/internal/auth"
	"github.com/magnusfroste/sluss/internal/buildinfo"
	"github.com/magnusfroste/sluss/internal/engine"
	"github.com/magnusfroste/sluss/internal/eventlog"
	"github.com/magnusfroste/sluss/internal/health"
	"github.com/magnusfroste/sluss/internal/history"
	"github.com/magnusfroste/sluss/internal/lite"
	"github.com/magnusfroste/sluss/internal/policy"
	"github.com/magnusfroste/sluss/internal/provider"
	"github.com/magnusfroste/sluss/internal/providercfg"
	"github.com/magnusfroste/sluss/internal/registry"
	"github.com/magnusfroste/sluss/internal/retention"
	"github.com/magnusfroste/sluss/internal/server"
	"github.com/magnusfroste/sluss/internal/spend"
	"github.com/magnusfroste/sluss/internal/tenant"
)

// contextRetry is how often a provider is asked for a context window that is
// still unknown.
var contextRetry = 5 * time.Minute

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("sluss-lite stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	logger.Info("sluss-lite starting", "version", buildinfo.Release(), "commit", buildinfo.FullCommit())
	adminKey := strings.TrimSpace(os.Getenv("SLUSS_ADMIN_KEY"))
	if len(adminKey) < 16 {
		return errors.New("SLUSS_ADMIN_KEY is missing or shorter than 16 characters")
	}
	dataDir := strings.TrimSpace(os.Getenv("ROUTER_DATA_DIR"))
	if dataDir == "" {
		return errors.New("ROUTER_DATA_DIR is required: keys, providers and history are kept there")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hs, err := history.Open(filepath.Join(dataDir, "history.db"))
	if err != nil {
		return err
	}
	defer hs.Close()

	handler, err := newHandler(ctx, hs, adminKey, logger)
	if err != nil {
		return err
	}

	addr := strings.TrimSpace(os.Getenv("ROUTER_ADDR"))
	if addr == "" {
		addr = ":8080"
	}
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logger.Info("sluss-lite ready", "addr", addr, "data_dir", dataDir)

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// newHandler wires Sluss-lite on an open history store: the roster, the
// registry, the default (or named) policy, keys, the event pipeline, and the
// API with the four pages beside it. Background work stops with ctx.
func newHandler(ctx context.Context, hs *history.Store, adminKey string, logger *slog.Logger) (http.Handler, error) {
	a, err := build(ctx, hs, logger, os.Getenv, true)
	if err != nil {
		return nil, err
	}
	snap, err := registry.NewSnapshot(a.Definition)
	if err != nil {
		return nil, err
	}
	store, err := registry.NewStore(snap)
	if err != nil {
		return nil, err
	}

	// Audit entries go to the log only: Sluss-lite keeps no audit chain.
	auditor := &audit.LogSink{Logger: logger}
	keys := auth.NewInMemoryKeyStore()
	keys.SetAuditor(auditor)
	// The admin key may also call models, so the operator can try one.
	keys.Add(adminKey, &tenant.Tenant{ID: "admin", Project: "admin", KeyID: "key_admin", Role: auth.RoleAdmin, Scopes: auth.AllScopes()})
	keyManager := apikeys.NewManager(hs, keys, auditor)
	if n, err := keyManager.LoadIntoKeystore(); err != nil {
		logger.Warn("could not load guest keys", "err", err)
	} else {
		logger.Info("guest keys loaded", "count", n)
	}

	policyCache, err := policy.NewRuntimeCache(snap, strings.TrimSpace(os.Getenv("ROUTER_POLICY_PATH")))
	if err != nil {
		return nil, err
	}
	policyCache.SetAuditor(auditor)

	reloader := server.NewRosterReloader(a.Adapters)
	reloader.Build = func(ctx context.Context) (server.RosterBuild, error) { return build(ctx, hs, logger, os.Getenv, false) }
	reloader.Registry = store
	reloader.Caches = []*policy.Cache{policyCache}
	reloader.Auditor = auditor
	reloader.Logger = logger

	healthTracker := health.NewWithConfig(health.DefaultTripThreshold, health.DefaultCooldown)
	spendTracker := spend.New()
	requestLog := eventlog.NewRequestLogTracker(0)
	queue := eventlog.NewQueue(0)
	go queue.Run(ctx, eventlog.MultiHandler(&eventlog.LoggingHandler{Logger: logger}, spendTracker, requestLog, hs), logger)
	days := retention.DefaultRetentionDays
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("ROUTER_RETENTION_DAYS"))); err == nil && v > 0 {
		days = v
	}
	ret := retention.NewSettings(days, false)
	hs.StartRetention(ctx, ret.RetentionDays(""), 24*time.Hour, logger)

	eng := engine.New(store)
	eng.SetAutoOrder(lite.LoadAutoOrder(hs))

	mux := http.NewServeMux()
	server.RegisterAPI(mux, server.Config{
		Logger:          logger,
		KeyStore:        keys,
		Engine:          eng,
		Adapters:        a.Adapters,
		RosterReloader:  reloader,
		PolicyCache:     policyCache,
		HealthTracker:   healthTracker,
		SpendTracker:    spendTracker,
		RequestLog:      requestLog,
		History:         hs,
		EventQueue:      queue,
		RegistryVersion: snap.RegistryVersion(),
		Auditor:         auditor,
		Retention:       ret,
		KeyManager:      keyManager,
	})
	pages := lite.Options{
		Logger: logger, AdminKey: adminKey, History: hs, KeyManager: keyManager,
		Health: healthTracker, Reloader: reloader, Version: buildinfo.Release(),
		SetAutoOrder: eng.SetAutoOrder, AutoContext: eng.AutoContextWindow,
	}
	lite.Register(mux, pages)
	// Models added before windows were kept, or whose provider was down, get
	// theirs now or when it is back. Not waited for: a slow provider must not hold up the start.
	go pages.KeepReadingContexts(ctx, contextRetry)

	return server.Wrap(mux, logger), nil
}

// build turns the roster in the database into a registry definition and one
// OpenAI-compatible adapter per provider whose key is in the environment. It
// is the startup build and the live reload alike. Unlike cmd/router it seeds
// nothing and has no mock: an empty roster gives a placeholder that routes
// nowhere, so an agent gets a clear error until a model is added.
func build(_ context.Context, hs *history.Store, logger *slog.Logger, getenv func(string) string, startup bool) (server.RosterBuild, error) {
	provs, err := hs.LoadRosterProviders()
	if err != nil {
		return server.RosterBuild{}, err
	}
	models, err := hs.LoadRosterModels()
	if err != nil {
		return server.RosterBuild{}, err
	}
	regProvs, regModels := providercfg.RegistryEntries(provs, models)
	if len(regProvs) == 0 || len(regModels) == 0 {
		regProvs = append(regProvs, registry.Provider{ID: "unconfigured", Name: "No provider added yet",
			Status: registry.ProviderStatusActive, BaseURL: "http://127.0.0.1:9/v1"})
		regModels = append(regModels, registry.Model{ID: "unconfigured", ProviderID: "unconfigured",
			ProviderModelID: "unconfigured", Tier: registry.TierBalanced, Enabled: false})
	}
	def := registry.Definition{
		RegistryVersion: "lite-" + time.Now().UTC().Format("20060102T150405.000Z"),
		CreatedAt:       time.Now().UTC(),
		Providers:       regProvs,
		Models:          regModels,
	}
	out := server.RosterBuild{Definition: def, Adapters: map[string]provider.Adapter{}}
	for _, p := range provs {
		key := ""
		if p.KeyEnv != "" {
			if key = strings.TrimSpace(getenv(p.KeyEnv)); key == "" {
				if startup {
					logger.Warn("provider key not set; its models are unroutable", "provider", p.ID, "key_env", p.KeyEnv)
				}
				continue
			}
		}
		out.Adapters[p.ID] = &provider.OpenAIAdapter{
			BaseURL: p.BaseURL, APIKey: key, ProviderID: p.ID, Logger: logger,
			Client: &http.Client{Timeout: 10 * time.Minute}, Timeout: 10 * time.Minute,
		}
	}
	return out, nil
}
