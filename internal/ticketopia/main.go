package ticketopia

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/rs/zerolog"
	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/activity"
	"github.com/sonastea/ticketopia/internal/api"
	"github.com/sonastea/ticketopia/internal/appmcp"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/events"
	"github.com/sonastea/ticketopia/internal/history"
	"github.com/sonastea/ticketopia/internal/infra"
	"github.com/sonastea/ticketopia/internal/logger"
	"github.com/sonastea/ticketopia/internal/oauth"
	"github.com/sonastea/ticketopia/internal/persistence"
	"github.com/sonastea/ticketopia/internal/reminders"
	"github.com/sonastea/ticketopia/internal/telemetry"
)

// activityRepository is the live activity repository. Only diagnostic builds
// (-tags activityablation) replace it; release builds use the pool's directly.
var activityRepository = func(_ context.Context, r *persistence.ActivityRepository) activity.Repository { return r }

func Execute(ctx context.Context) int {
	logger := logger.NewLogger(ctx, "component", "api")

	err := godotenv.Load()
	if err != nil && !os.IsNotExist(err) {
		logger.Error().Msg("Error loading .env file")
		return 1
	}
	telemetryConfig, err := telemetry.ConfigFromEnv()
	if err != nil {
		logger.Error().Err(err).Msg("Invalid telemetry configuration")
		return 1
	}
	stopTelemetry, err := telemetry.Setup(ctx, telemetryConfig, sourceCommit(), logger)
	if err != nil {
		logger.Error().Err(err).Msg("Telemetry initialization failed")
		return 1
	}
	// Deferred first, so it runs last: the final export includes shutdown.
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := stopTelemetry(flushCtx); err != nil {
			logger.Warn().Err(err).Msg("Telemetry flush failed")
		}
	}()
	if telemetryConfig.MetricsEndpoint != "" {
		logger.Info().Str("endpoint", telemetryConfig.MetricsEndpoint).Msg("Exporting metrics over OTLP")
	}
	if telemetryConfig.TracesEndpoint != "" {
		logger.Info().Str("endpoint", telemetryConfig.TracesEndpoint).Msg("Exporting traces over OTLP")
	}
	meter := telemetry.Meter()
	config, err := persistence.ConfigFromEnv(false)
	if err != nil {
		logger.Error().Err(err).Msg("Invalid persistence configuration")
		return 1
	}
	var options []api.Option
	reminderConfig, err := reminders.ConfigFromEnv()
	if err != nil {
		logger.Error().Err(err).Msg("Invalid reminder configuration")
		return 1
	}
	var reminderRepository *persistence.ReminderRepository
	historyConfig, err := history.ConfigFromEnv()
	if err != nil {
		logger.Error().Err(err).Msg("Invalid event history configuration")
		return 1
	}
	if historyConfig.Enabled && !config.Enabled {
		logger.Error().Msg("Event history collection requires PERSISTENCE_MODE=mariadb")
		return 1
	}
	providerConfig, err := discovery.ConfigFromEnv()
	if err != nil {
		logger.Error().Err(err).Msg("Invalid Ticketmaster configuration")
		return 1
	}
	providerConfig.Tints = discovery.NewTints(nil)
	var historyRepository *persistence.HistoryRepository
	var catalogRepository *persistence.DiscoveryRepository
	authConfig, err := accounts.ConfigFromEnv()
	if err != nil {
		logger.Error().Err(err).Msg("Invalid authentication configuration")
		return 1
	}
	if authConfig.Enabled && !config.Enabled {
		logger.Error().Msg("Authentication requires PERSISTENCE_MODE=mariadb")
		return 1
	}
	liveConfig, err := activity.ConfigFromEnv(config.Enabled, authConfig.Enabled)
	if err != nil {
		logger.Error().Err(err).Msg("Invalid live activity configuration")
		return 1
	}
	mcpConfig, err := appmcp.ConfigFromEnv()
	if err != nil {
		logger.Error().Err(err).Msg("Invalid MCP configuration")
		return 1
	}
	if mcpConfig, err = mcpConfig.Resolve(authConfig.Enabled); err != nil {
		logger.Error().Err(err).Msg("Invalid MCP configuration")
		return 1
	}
	// Always applied: /mcp is served only when enabled, but the agent publish
	// limit applies to API tokens either way.
	options = append(options, api.WithMCP(mcpConfig))
	if reminderConfig.Enabled && (!config.Enabled || !authConfig.Enabled || providerConfig.APIKey == "") {
		logger.Error().Msg("Email reminders require MariaDB, accounts, and a Ticketmaster key")
		return 1
	}
	if config.Enabled {
		pool, err := persistence.Open(ctx, config)
		if err != nil {
			logger.Error().Err(err).Msg("Persistence initialization failed")
			return 1
		}
		// Execute does not return until HTTP shutdown (or forced close) finishes.
		defer func() {
			if err := pool.Close(); err != nil {
				logger.Error().Err(err).Msg("Error closing database pool")
			}
		}()
		if err := telemetry.ObserveDB(meter, pool.Stats); err != nil {
			logger.Error().Err(err).Msg("Telemetry initialization failed")
			return 1
		}
		options = append(options, api.WithPersistence(pool.Ready, events.New(pool.Events())))
		providerConfig.Coordinator = pool.ProviderBudget(providerConfig.APIKey, providerConfig.DailyBudget)
		catalogRepository = pool.Discovery()
		providerConfig.Catalog = catalogRepository
		if historyConfig.Enabled {
			providerConfig.FreshFor = historyConfig.Interval
		}
		historyRepository = pool.History()
		// Shared snapshot fallback is public metadata, independent of accounts.
		options = append(options, api.WithSavedEvents(pool.Saved()))
		if authConfig.Enabled {
			if reminderConfig.Enabled {
				reminderRepository = pool.Reminders()
				reminderRepository.SetSendInterval(reminderConfig.Interval)
				options = append(options, api.WithReminders(reminderRepository))
			}
			options = append(options, api.WithRadar(pool.Radar(), providerConfig.FreshFor))
			options = append(options, api.WithPassport(pool.Passport(), providerConfig.FreshFor))
			options = append(options, api.WithPicks(pool.Picks()))
			options = append(options, api.WithFollows(pool.Follows()))
			options = append(options, api.WithEventInterests(pool.Interests()))
			recommendations := pool.Recommendations()
			recommendations.EnableLiveActivity(liveConfig.Enabled)
			options = append(options, api.WithEventRecommendations(recommendations), api.WithAgentDrafts(pool.Drafts()))
			if liveConfig.Enabled {
				service := activity.New(ctx, activityRepository(ctx, pool.Activity()), liveConfig.MaxStreams, logger)
				defer service.Close()
				service.ShareCounts(activity.DefaultSharedCounts)
				if err := observeActivity(meter, service); err != nil {
					logger.Error().Err(err).Msg("Telemetry initialization failed")
					return 1
				}
				options = append(options, api.WithLiveActivity(service, liveConfig.StartsPerMinute))
			}
			liveReplyChecks, err := api.LiveReplyChecksFromEnv()
			if err != nil {
				logger.Error().Err(err).Msg("Invalid live reply configuration")
				return 1
			}
			options = append(options, api.WithEventDiscussions(pool.Discussions()), api.WithLiveReplyChecks(liveReplyChecks))
			options = append(options, api.WithEventActivity(pool.EventActivity()), api.WithUserActivity(pool.UserActivity()))
			options = append(options, api.WithDiscussionFollows(pool.DiscussionFollows()))
			options = append(options, api.WithModeration(pool.Moderation()))
			options = append(options, api.WithAccounts(authConfig, accounts.New(pool.Accounts(), accounts.NewGoogle(ctx, authConfig))))
			if mcpConfig.OAuth {
				options = append(options, api.WithMCPOAuth(oauth.New(pool.OAuth(), oauth.NewDocuments(), authConfig.BaseURL)))
			}
		}
	}

	cache := infra.NewCache(ctx, logger)
	defer func() {
		if err := cache.Close(); err != nil {
			logger.Error().Err(err).Msg("Error closing cache")
		}
	}()

	provider := discovery.New(ctx, cache, logger, providerConfig)
	defer provider.WaitRefreshes()
	if reminderRepository != nil {
		sender, err := reminders.NewSES(ctx, reminderConfig)
		if err != nil {
			logger.Error().Err(err).Msg("SES initialization failed")
			return 1
		}
		workerCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			reminders.NewWorker(reminderRepository, provider, sender, logger, reminderConfig.Interval).Run(workerCtx)
		}()
		defer func() { cancel(); <-done }()
	}
	options = append([]api.Option{api.WithDiscovery(provider)}, options...)
	api, err := api.NewAPI(ctx, logger, cache, options...)
	if err != nil {
		logger.Error().Err(err).Msg("Invalid API configuration")
		return 1
	}
	if historyConfig.Enabled {
		workerCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			history.New(historyRepository, provider, historyConfig, logger).Run(workerCtx)
		}()
		defer func() { cancel(); <-done }()
	}
	if catalogRepository != nil {
		var catalog catalogStatus
		if err := catalog.observe(meter); err != nil {
			logger.Error().Err(err).Msg("Telemetry initialization failed")
			return 1
		}
		workerCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for tick := 0; workerCtx.Err() == nil; tick++ {
				if tick%15 == 0 {
					stats, err := catalogRepository.OperationalStatus(workerCtx, historyConfig.Interval)
					if err != nil {
						logger.Warn().Err(err).Msg("Collection status unavailable")
					} else {
						catalog.set(stats)
						logger.Info().Interface("collection", stats).Msg("Event catalog operational status")
					}
				}
				if !historyConfig.Enabled {
					if _, err := history.RefreshMissing(workerCtx, historyRepository, provider); err != nil && workerCtx.Err() == nil {
						logger.Warn().Err(err).Msg("Missing event refresh failed")
					}
				}
				select {
				case <-workerCtx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
		defer func() { cancel(); <-done }()
	}
	srv := api.Server(8080)
	return serve(ctx, srv, srv.ListenAndServe, logger)
}

// sourceCommit is the deployed revision for logs and telemetry.
func sourceCommit() string {
	if commit := strings.TrimSpace(os.Getenv("SOURCE_COMMIT")); commit != "" {
		return commit
	}
	return "unknown"
}

// serve returns only after HTTP has drained (or has been forcibly closed).
// Execute's resource defers therefore run after the HTTP lifecycle, not before.
func serve(ctx context.Context, srv *http.Server, listen func() error, logger zerolog.Logger) int {
	srvCh := make(chan error, 1)

	go func() {
		if err := listen(); err != nil && err != http.ErrServerClosed {
			srvCh <- err
		}
		close(srvCh)
	}()

	logger.Info().Str("source_commit", sourceCommit()).Msg("API started...")

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			_ = srv.Close()
			logger.Error().Err(err).Msg("Server shutdown failed...")
			return 1
		}
		logger.Info().Msg("Server stopped gracefully...")

	case err := <-srvCh:
		_ = srv.Close()
		logger.Error().Err(err).Msg("Server experienced an error...")
		return 1
	}

	return 0
}
