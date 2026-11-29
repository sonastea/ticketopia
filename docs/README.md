# Documentation

The root [README](../README.md) covers the project overview and quick start.
Detailed setup, product goals, and design notes live here. Plans are labeled with
their status; they describe intended work rather than available features.

## Goals and design

- [Implemented visual system](../DESIGN.md): tokens, typography, components, and
  the plum/light-stone visual direction, event imagery, and dusty-rose date indexes.
- [Responsive UX and interaction guidelines](design-guidelines.md): current
  navigation and responsive behavior, shared state, participation semantics,
  accessibility, and explicitly planned community interactions.
- [Event discovery redesign](design/event-discovery-redesign.md): implemented
  event-first list and overview redesign, direct ticket actions, simpler
  mobile journeys, contextual community, and delivery acceptance criteria.
- [App polish and in-place event sections](design/app-polish-and-event-section-navigation.md):
  implemented in-place event sections, clearer reminders/preferences, shared
  account navigation and event-first neighboring screens, with verification records.
- [UI flow polish priorities — 2026-10-12](design/ui-flow-polish-2026-10-12.md):
  enlarged-text navigation, sign-in continuity, conversation draft-safety, action/removal and return-hierarchy fixes,
  with remaining manual flow checks.
- [App-wide rework: one job per screen](design/app-rework.md): **shipped**
  (phases 0–7 and a follow-up, with deliberate departures listed) phased rework applying the account pages' structure, notes budget and shared
  header/event components to every screen, with measured targets per phase.
- [Live community activity specification](design/live-community-activity.md): implemented
  delivery/first-name attribution, top-right toasts and **Happening Now**
  navigation/page, with remaining manual/deployment acceptance checks.
- [Default-on, filtered live activity](design/live-activity-filters.md): default-on preferences,
  city/type/artist/venue and private connection filtering with shared candidate indexing;
  and six working parts plus a toast/navigation presentation checkpoint
  with incremental verification and three-replica performance gates.
- [Community list revamp](design/community-list-revamp.md): phased plan to make
  community feel alive. Phases 0–3 are **shipped** (reasons on cards, composer
  starters, First post, the "Can you help?" open-questions list with Same
  question, and benchmarked live replies for people taking part); Helpful
  acknowledgments, event-phase prompts and venue tips are proposed, within
  existing privacy and no-bumping guardrails.
- [Pilot-city relevance check: Los Angeles](design/pilot-city-relevance.md):
  pre-pilot fixes **shipped** (Los Angeles area venues, one row per run, hidden
  ticket add-ons) and the three-person moderated pilot run sheet, with a
  no-code local fallback.
- [Backend and frontend delivery checklist](goals/delivery.md): current focus on
  everyday use, small flow fixes, manual/pilot verification, and post-deployment Kubernetes checks.
- [Feature backlog](goals/feature-backlog.md): ordered candidate features for when
  feature work resumes, starting with OAuth sign-in for agent clients.
- [Personal radar and reminders](goals/personal-radar.md): core discovery and
  reminder goals, with small user outcomes and pilot checkpoints.
- [Positive event communities](goals/event-communities.md): MVP interest,
  recommendations, threaded discussions, Helpful reactions, reports/moderation,
  implemented discussion notifications and optional later attendance goals.
- [Radar API](design/radar-api.md): a proposed shared backend for web, mobile,
  and other clients, including community participation.
- [App MCP endpoint](design/app-mcp.md): the `/mcp` endpoint in the Go app for
  users' agents (steps 1–3 implemented; OAuth and a separate deployment proposed),
  with tools, authentication, scaling, and k6/agent load testing.
- [Database plan](design/database.md): MariaDB foundation and broader planned
  shared application state with `mariadb-operator` in Kubernetes.
- [Venue insights](ideas/venue-insights-and-discovery.md): exploratory uses of
  event history for venue and price analysis.
- [Discovery games](ideas/discovery-games.md): passport, pick swaps, and other
  hypotheses for meaningful repeat visits and social interaction.

## Current features

- [Agent tools (MCP)](app-mcp.md): opt-in event search, categories and details,
  plus API-token saves and reminders, for AI agents at `/mcp`, with stateless HTTP
  and per-IP and per-account limits.
- [Load testing](load-testing.md): the k6 web, API and `/mcp` traffic mix against
  a review server (`make load-test`) or, read-only, a dev or production server
  (`target=`), simulated signed-in users (`make simulate-users`), thresholds
  and recorded local baselines.
- [Live community activity](live-community-activity.md): dependency-aware default-on SSE recommendations,
  explicit first-name attribution, private-safe totals, grouping and pause controls.
- [Live activity performance and rollout](live-activity-rollout.md): operational
  telemetry, real three-replica load fixture, measured/outstanding gates and rollback.

- [Metrics, traces and logs in SigNoz](observability.md): opt-in OTLP/HTTP export
  with standard `OTEL_*` settings, slow and failed traces, and a host collector
  that ships the JSON stdout logs from Coolify/Docker.
- [Backups and restore checks](backups.md): daily Coolify backups to Cloudflare R2
  and a daily restore check (`scripts/backup/verify-restore.sh`, `make
  backup-verify`) that alerts when a backup cannot be restored.
- [Local development services](local-development.md): `ses-setup`, `db-setup` and
  combined `local-setup`, with isolated MiniStack SES capture and local settings.
- [Behavior-focused testing](testing.md): regression risks, unit/HTTP/rendering/SQL
  boundaries, avoiding redundant assertions, opt-in validation commands, and the
  review-server scenarios and MCP fixture server.
- [CI performance audit](ci-performance.md): measured Actions baseline, persistent
  BuildKit caches, unchanged validation, and unresolved pre-merge enforcement.
- [Public on-sale email reminders](reminders.md): explicitly configured private
  reminders, SES delivery, durable jobs and pause/stop controls.
- [Followed discussions](followed-discussions.md): private conversation subscriptions,
  frequency-controlled in-app reply updates and visibility-safe exact reply links.
- [Personalized radar](radar.md): private nearby matches from follows/category
  preferences, structured explanations, first-run/freshness states and versioned pagination.
- [Private artist and venue follows](follows.md): authenticated name search,
  follow/unfollow, durable owner-only collections and equivalent APIs.
- [Venue profiles](venue-profiles.md): public venue pages and API with
  upcoming shows, genre mix and first-observed advertised prices.
- [Pick swaps](picks.md): one show sent to one friend with a reason, as a private
  link; fixed reactions, one pick back, reporting through moderation.
- [Discovery passport](passport.md): a private record of the distinct venues and
  genres you explored, discovered, saved or attended, with an optional next discovery.
- [Reliable event history](event-history.md): durable artist/venue catalogs,
  database-backed Discover and coverage-aware fallback, dated public detail
  history, missing-event refreshes, collection receipts and shared provider accounting.
- [Private reporting and moderation](moderation.md): report receipts, moderator
  keep/hide/restore, author outcomes/second reviews, durable roles, and audited
  operator grant/revoke commands.
- [Event discussions](event-discussions.md): public questions, threaded replies,
  contextual discovery-to-discussion journeys, owner edit/removal, Helpful,
  direct expansion links, and city/category browsing.
- [Public event recommendations](event-recommendations.md): optional reasons,
  edit/withdraw, public event/profile attribution, grouped city/category browsing,
  durable anti-bumping, and observe-only participation measurements.
- [Event interest](event-interest.md): independent Interested choices, private-by-default
  visibility, aggregate counts, own collections, and public-opt-in participants/profile activity.
- [Private saved events](saved-events.md): durable owner-only bookmarks, web/API
  save/remove controls, paginated Saved collection, and last-known event snapshots.
- [Google sign-in and accounts](accounts.md): provider setup, profiles/privacy,
  durable preferences, browser sessions, and revocable personal API tokens.
- [MariaDB foundation](persistence.md): explicit connections, TLS/readiness,
  serialized migrations/recovery, durable event identity, and local/operator examples.
- [MariaDB query performance](query-performance.md): deterministic benchmarks,
  opt-in execution plans, candidate indexes and measurement report.
- [OpenAPI contract](openapi.md): API specification format, published YAML,
  tooling, and maintenance alongside Go handlers.
- [Container deployment](deployment.md): Docker builds, Coolify settings, health
  checks, graceful shutdown, Kubernetes probes, local pre-commit Docker validation,
  and private GHCR publishing with a self-hosted GitHub Actions runner.
- [Kubernetes bootstrap and handoff prompt](kubernetes-bootstrap.md): secure Secret
  provisioning, operator grants, and continuing an existing Cilium/Gateway setup.
- [UI components](ui-components.md): shadcn-templ installation, themed primitives,
  Tailwind v4 builds, progressive enhancement, and component updates.
- [Ticketmaster discovery](discovery.md): event/metadata fetching, JSON API,
  frontend search, request budgets, and verification.
- [Location-aware discovery](location.md): editable IP/remembered city defaults,
  lookup caching, manual fallback, and trusted-proxy configuration.
- [Cache configuration](cache.md): public HTTP validators/freshness, versioned browser assets, backends,
  expiration, fallback behavior, NATS setup and [HTTP measurements](public-cache-measurements.md).
- [Product context](../PRODUCT.md): agreed audience, web platform, current UI scope,
  and accessibility baseline.

## History

- [Recent feature changes](CHANGELOG.md): a short index with one link per feature.
- [All feature histories](changes/): related changes stay in the same feature
  document, with older entries archived under that feature when needed.

## Documenting future changes

1. Add or update a focused feature guide and link it above. Guides describe the
   current behavior.
2. Update `changes/<feature>.md` for the feature being worked on. Related ongoing
   changes belong in the same dated **Unreleased** entry; revise or extend its
   summary rather than create a document for each edit. Add a dated entry for a
   distinct milestone, and record shared infrastructure under its own feature.
3. Link to the relevant goals/designs for detail. When publishing a release,
   move its entries under the release version and date, preserving their history.
4. Update that feature's single line in `CHANGELOG.md` with its latest change
   date. Keep the 20 most recently updated features, newest first. Feature files
   remain available after their links age out of the recent index.
5. Keep each feature history within 100 lines. Move older completed entries into
   `changes/archive/<feature>/YYYY-part-NN.md` files, each within 100 lines, retaining
   their dates/releases. Link to that archive directory from the feature history
   once it exists. Detailed explanations belong in the feature guides.

For example, cache changes go in `changes/cache.md`, community changes in
`changes/event-communities.md`, and persistence changes in `changes/database.md`.

Read guides for current setup and behavior. When history is needed, open the
matching feature file and search its archives only if necessary. Routine work
does not require loading the history of other features.
