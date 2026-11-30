package api

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"os"
	"runtime/trace"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/activity"
	"github.com/sonastea/ticketopia/internal/appmcp"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/discussionfollows"
	"github.com/sonastea/ticketopia/internal/discussions"
	"github.com/sonastea/ticketopia/internal/drafts"
	"github.com/sonastea/ticketopia/internal/eventactivity"
	"github.com/sonastea/ticketopia/internal/events"
	"github.com/sonastea/ticketopia/internal/follows"
	"github.com/sonastea/ticketopia/internal/interests"
	"github.com/sonastea/ticketopia/internal/kv"
	"github.com/sonastea/ticketopia/internal/location"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/moderation"
	"github.com/sonastea/ticketopia/internal/oauth"
	"github.com/sonastea/ticketopia/internal/passport"
	"github.com/sonastea/ticketopia/internal/picks"
	"github.com/sonastea/ticketopia/internal/radar"
	"github.com/sonastea/ticketopia/internal/recommendations"
	"github.com/sonastea/ticketopia/internal/reminders"
	"github.com/sonastea/ticketopia/internal/saved"
	"github.com/sonastea/ticketopia/internal/useractivity"
	"github.com/sonastea/ticketopia/views/assets"
	"github.com/sonastea/ticketopia/views/layouts"
)

//go:embed openapi.yaml
var openAPI []byte

type api struct {
	liveActivity      *activity.Service
	liveStarts        streamStarts
	now               func() time.Time
	logger            zerolog.Logger
	events            *discovery.Service
	locations         *location.Resolver
	ipExtractor       echo.IPExtractor
	shutdown          <-chan struct{}
	ready             func(context.Context) error
	durable           *events.Service
	accounts          *accounts.Service
	authConfig        accounts.Config
	publicOrigin      string
	saved             *saved.Service
	follows           *follows.Service
	radar             *radar.Service
	passport          *passport.Service
	picks             *picks.Service
	interests         *interests.Service
	recommendations   *recommendations.Service
	drafts            *drafts.Service
	discussions       *discussions.Service
	liveReplies       *replyChecks
	eventActivity     *eventactivity.Service
	userActivity      *useractivity.Service
	discussionFollows *discussionfollows.Service
	moderation        *moderation.Service
	reminders         *reminders.Service
	mcp               appmcp.Config
	oauth             *oauth.Service
	// publishLimit bounds public actions by agents and API clients per
	// account, across /api/v1 and /mcp.
	publishLimit *appmcp.PublishLimiter
	// runCtx is NewAPI's context; background loops such as MCP metrics stop with it.
	runCtx context.Context
}

type Option func(*api)

func WithEventActivity(repository eventactivity.Repository) Option {
	return func(a *api) { a.eventActivity = eventactivity.New(repository) }
}

func WithReminders(repository reminders.Repository) Option {
	return func(a *api) { a.reminders = reminders.New(repository) }
}

// WithDiscovery shares one provider service between HTTP and scheduled reads.
// Apply it before options which construct services using discovery.
func WithDiscovery(service *discovery.Service) Option {
	return func(a *api) { a.events = service }
}

// WithLocation replaces the environment-configured IP location resolver.
func WithLocation(resolver *location.Resolver) Option {
	return func(a *api) { a.locations = resolver }
}

type interestDetails struct{ a *api }

func (d interestDetails) Detail(ctx context.Context, id string) (models.EventDetail, error) {
	return d.a.eventDetail(ctx, id)
}
func WithEventInterests(repository interests.Repository) Option {
	return func(a *api) {
		a.interests = interests.New(repository, interestDetails{a}).WithClock(func() time.Time { return a.clock() })
	}
}

func WithEventRecommendations(repository recommendations.Repository) Option {
	return func(a *api) { a.recommendations = recommendations.New(repository, interestDetails{a}) }
}

// WithAgentDrafts stores agents' private drafts for the person to review and
// publish at /me/drafts; it needs recommendations to publish reasons, and
// discussions to publish questions, tips and replies.
func WithAgentDrafts(repository drafts.Repository) Option {
	return func(a *api) { a.drafts = drafts.New(repository, interestDetails{a}, draftThreads{a}) }
}

// draftThreads reads reply drafts' conversations through the discussions
// service, resolved per call so option order does not matter.
type draftThreads struct{ a *api }

func (t draftThreads) Thread(ctx context.Context, viewer, event, id string) (discussions.Post, error) {
	if t.a.discussions == nil {
		return discussions.Post{}, discussions.ErrUnavailable
	}
	return t.a.discussions.Thread(ctx, viewer, event, id)
}

func (t draftThreads) Parent(ctx context.Context, viewer, event, thread, id string) (discussions.Post, error) {
	if t.a.discussions == nil {
		return discussions.Post{}, discussions.ErrUnavailable
	}
	return t.a.discussions.Parent(ctx, viewer, event, thread, id)
}

func WithEventDiscussions(repository discussions.Repository) Option {
	return func(a *api) { a.discussions = discussions.New(repository, interestDetails{a}) }
}
func WithDiscussionFollows(repository discussionfollows.Repository) Option {
	return func(a *api) { a.discussionFollows = discussionfollows.New(repository) }
}
func WithModeration(repository moderation.Repository) Option {
	return func(a *api) { a.moderation = moderation.New(repository) }
}

func WithSavedEvents(repository saved.Repository) Option {
	return func(a *api) { a.saved = saved.New(repository, a.events) }
}

func WithFollows(repository follows.Repository) Option {
	return func(a *api) { a.follows = follows.New(repository, a.events) }
}

func WithRadar(repository radar.Repository, freshFor time.Duration) Option {
	return func(a *api) { a.radar = radar.New(repository, a.events, freshFor) }
}

// WithPassport serves the private discovery passport, read from the person's
// own records; freshFor marks its upcoming listings last-known as Discover does.
func WithPassport(repository passport.Repository, freshFor time.Duration) Option {
	return func(a *api) {
		a.passport = passport.New(repository, freshFor).WithClock(func() time.Time { return a.clock() })
	}
}

func WithAccounts(config accounts.Config, service *accounts.Service) Option {
	return func(a *api) { a.authConfig, a.accounts = config, service }
}

// WithPersistence wires database readiness and durable identity services.
func WithPersistence(ready func(context.Context) error, durable *events.Service) Option {
	return func(a *api) { a.ready, a.durable = ready, durable }
}

func NewAPI(ctx context.Context, logger zerolog.Logger, cache kv.Store, options ...Option) (*api, error) {
	providerConfig, err := discovery.ConfigFromEnv()
	if err != nil {
		return nil, err
	}
	ipExtractor, err := clientIPExtractor(os.Getenv("TRUSTED_PROXY_CIDRS"))
	if err != nil {
		return nil, err
	}
	geolocation := true
	if value := os.Getenv("IP_GEOLOCATION_ENABLED"); value != "" {
		geolocation, err = strconv.ParseBool(value)
		if err != nil {
			return nil, fmt.Errorf("IP_GEOLOCATION_ENABLED must be true or false")
		}
	}
	a := &api{
		runCtx: ctx,
		logger: logger, ipExtractor: ipExtractor, shutdown: ctx.Done(),
		events:    discovery.New(ctx, cache, logger, providerConfig),
		locations: location.New(ctx, cache, logger, location.Config{Disabled: !geolocation}),
	}
	for _, option := range options {
		option(a)
	}
	if err := a.authConfig.Validate(); err != nil {
		return nil, err
	}
	if a.authConfig.Enabled && a.accounts == nil {
		return nil, fmt.Errorf("authentication requires an account service")
	}
	// AUTH_BASE_URL is also the optional public origin for agent setup on
	// deployments without accounts. An unset or invalid value is not a URL.
	a.publicOrigin, _ = appmcp.Origin(strings.TrimSpace(os.Getenv("AUTH_BASE_URL")))
	if a.authConfig.Enabled {
		// Use the validated origin as configured, since OAuth resources match it exactly.
		a.publicOrigin = a.authConfig.BaseURL
	}
	return a, nil
}

func (a *api) Server(port int) *http.Server {
	return &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           a.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		// ReadTimeout bounds headers plus body, so a trickling body cannot hold a
		// handler open. net/http clears it once the body is consumed, so it never
		// cancels slow handlers or the live stream. Leave WriteTimeout unset: the
		// stream sets its own deadline per frame.
		ReadTimeout: 15 * time.Second,
		IdleTimeout: time.Minute,
	}
}

func (a *api) Routes() *echo.Echo {
	if a.publishLimit == nil && !a.mcp.UnlimitedPublishes {
		perHour := a.mcp.PublishesPerHour
		if perHour == 0 {
			perHour = appmcp.PublishesPerHour
		}
		a.publishLimit = appmcp.NewPublishLimiter(perHour, a.clock)
	}
	e := echo.New()
	e.HTTPErrorHandler = httpErrorHandler
	e.IPExtractor = a.ipExtractor
	if e.IPExtractor == nil {
		e.IPExtractor = echo.ExtractIPDirect()
	}
	e.Use(traceRequests)
	// One render time per response keeps every part of a page consistent.
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			c.SetRequest(c.Request().WithContext(layouts.WithNow(c.Request().Context(), a.clock())))
			return next(c)
		}
	})
	requests := newRequestLog(a.logger)
	if a.runCtx != nil {
		go requests.run(a.runCtx, time.Minute)
	}
	e.Use(requests.middleware)

	e.GET("/healthz", healthHandler)
	e.GET("/readyz", a.readinessHandler)
	e.GET("/", a.retrieveEventsHandler)
	e.GET("/events/:event_id", a.eventPageHandler)
	e.GET("/venues/:venue_id", a.venuePageHandler)
	e.GET("/venues/:venue_id/sale-timing", a.venueSaleTimingHandler)
	e.GET("/agents", a.agentGuidePage)
	a.savedRoutes(e)
	a.reminderRoutes(e)
	a.followRoutes(e)
	a.radarRoutes(e)
	a.passportRoutes(e)
	a.pickRoutes(e)
	a.interestRoutes(e)
	a.recommendationRoutes(e)
	a.draftRoutes(e)
	a.discussionRoutes(e)
	a.discussionFollowRoutes(e)
	a.communityActivityRoutes(e)
	a.moderationRoutes(e)
	a.accountRoutes(e)
	a.liveActivityRoutes(e)
	a.mcpRoutes(e)
	offlineRoutes(e)
	e.GET("/assets/*", assetHandler(http.StripPrefix("/assets/", http.FileServer(http.FS(assets.Files)))))
	e.GET("/api/v1/events", a.eventsHandler, a.publicCacheBoundary)
	e.GET("/api/v1/events/:event_id", a.eventHandler, a.publicCacheBoundary)
	e.GET("/api/v1/events/:event_id/history", a.eventHistoryHandler, a.publicCacheBoundary)
	e.GET("/api/v1/venues/:venue_id/profile", a.venueProfileHandler, a.publicCacheBoundary)
	e.GET("/api/v1/events/:event_id/calendar.ics", a.eventCalendarHandler, a.publicCacheBoundary)
	e.GET("/api/v1/genres", a.genresHandler, a.publicCacheBoundary)
	e.GET("/api/v1/categories", a.categoriesHandler, a.publicCacheBoundary)
	e.GET("/api/v1/openapi.yaml", func(c echo.Context) error {
		if len(c.QueryParams()) > 0 {
			return problem(c, &discovery.ValidationError{Field: "query", Message: "the API contract does not accept filters"})
		}
		return a.publicBytes(c, "application/yaml", openAPI, openAPIETag, "public, max-age=600, must-revalidate")
	}, a.publicCacheBoundary)

	return e
}

// traceRequests makes each request an execution-trace task while a trace is
// recording (only diagnostic builds start one); otherwise it is one atomic
// check. The log carries the method and route pattern, never IDs or values.
func traceRequests(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !trace.IsEnabled() {
			return next(c)
		}
		ctx, task := trace.NewTask(c.Request().Context(), "http.request")
		defer task.End()
		trace.Log(ctx, "route", c.Request().Method+" "+c.Path())
		c.SetRequest(c.Request().WithContext(ctx))
		return next(c)
	}
}

// renderBuffers reuses page output buffers; a full results page is over
// 100 KiB, so a fresh buffer regrows several times on every request.
var renderBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// maxPooledRenderBuffer drops buffers grown by unusually large pages so the
// pool cannot pin their memory for every later small page.
const maxPooledRenderBuffer = 1 << 20

func render(ctx echo.Context, status int, t templ.Component) error {
	body := renderBuffers.Get().(*bytes.Buffer)
	defer func() {
		if body.Cap() <= maxPooledRenderBuffer {
			body.Reset()
			renderBuffers.Put(body)
		}
	}()
	// Do not commit partial HTML when rendering fails (including cancellation).
	// Let Echo track the successful write so its error handler cannot write twice.
	// The writer copies the bytes before Blob returns, so reuse is safe.
	if err := t.Render(ctx.Request().Context(), body); err != nil {
		return err
	}
	return ctx.Blob(status, echo.MIMETextHTMLCharsetUTF8, body.Bytes())
}
