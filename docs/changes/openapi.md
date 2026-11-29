# OpenAPI contract changes

[Older history](archive/openapi/).

## Unreleased

### 2026-11-28 — Pick swaps, contract v1.38.0

- Adds `/api/v1/me/picks` (list, send), `/api/v1/me/picks/{pick_id}` (read,
  withdraw) and its `reaction`, `/api/v1/pick-links/{token}`,
  `/api/v1/picks/{pick_id}/reports`, and browser-only moderator pick cases.
  Moderation reports, outcomes, queue items and cases gain `kind` and pick
  fields; notifications gain `pick_reaction` and `pick_back`, so `thread_id`
  and `post_id` are present only for post kinds. New problem codes
  `pick_not_found`, `pick_closed`, `pick_limit`, `already_picked_back` and
  `picks_unavailable`. See [pick swaps](../picks.md).

### 2026-11-28 — Discovery passport, contract v1.37.0

- `GET /api/v1/me/passport` returns the owner's private `Passport`;
  `PUT`/`DELETE /api/v1/me/passport/next` set or clear the next discovery. Adds
  the `passport_unavailable` and `discovery_target_not_found` problem codes.
  See [discovery passport](../passport.md).

### 2026-11-28 — Going and Went, contract v1.36.0

- Interest writes accept `stage` (`interested`, `going`, `went`); items,
  participants and states carry `stage`, and states add `going` and `went`
  counts. See [Going and Went](../event-interest.md#going-and-went).

### 2026-11-28 — Venue profiles, contract v1.35.0

- `GET /api/v1/venues/{venue_id}/profile` returns a public `VenueProfile`:
  upcoming shows, genre mix and first-observed advertised prices, from stored
  listings only. Adds the `venue_not_found` problem code. See
  [venue profiles](../venue-profiles.md).

### 2026-11-28 — Helpful updates in the inbox, contract v1.34.0

- `DiscussionNotification` adds `kind` (`replies` or `helpful`), `helpful_count`,
  `helpful_names` and `reply`. `reply_count` may now be 0, for Helpful updates.
  See [Helpful updates](../followed-discussions.md#helpful-updates).
- **Breaking for strict clients:** every item now has `kind`, which the old
  schema's `additionalProperties: false` rejected, and Helpful items carry
  `reply_count: 0`. Clients should accept `kind`, treat only `replies` items as
  reply counts, and skip kinds they don't know.

### 2026-11-28 — Moderation queue triage fields, contract v1.33.0

- `ModerationQueueItem` adds `pending_reasons` (reason codes with counts),
  `waiting_since` and `last_action`. See [moderation](../moderation.md).

### 2026-11-27 — Metro areas, runs and event dates, contract v1.32.0

- `GET /api/v1/events` accepts opt-in `area` (`metro`, `city`) and `fold`
  (`run`); lists add `area`, and folded items add `run` (`EventRun`). Event
  detail adds `dates` (`EventDate`, at most 100), `dates_more` and
  `Classification.type`; Radar's `scope` adds `area`. MariaDB mode no longer
  lists Upsell add-ons once tagged. See
  [metro areas and runs](../discovery.md#metro-areas-and-runs).

### 2026-11-26 — Publishing API tokens, contract v1.31.0

- `Credential.scopes` and token creation accept `publish` (implies `write`).
  With it, tokens post, reply, recommend (never replacing the person's own),
  react, make Interested public and publish drafts through the new
  `POST /api/v1/me/drafts/{draft_id}/publish`, all carrying `via`. New problem
  codes: `browser_session_required` (profile, post edits and removals,
  moderation), `publish_limited` (429, 20 public actions an hour shared with
  agents) and `recommendation_is_personal` (409).

### 2026-11-25 — API token scopes and drafts, contract v1.30.0

- `Credential` gains required `scopes` (`[read]` or `[read, write]`), and
  `POST /api/v1/me/tokens` accepts `scopes` (default `[read]`; `publish` is 400).
- API tokens never act publicly: profile changes, public Interested,
  recommendations, posts, edits, removals, reactions and moderation decisions
  are session-only and answer tokens 403 `token_cannot_publish`; read-only
  tokens' changes get 403 `insufficient_scope`. Adds `GET`/`POST /api/v1/me/drafts`,
  `DELETE /api/v1/me/drafts/{draft_id}` and `Draft`. See
  [accounts](../accounts.md#sessions-and-api-clients).

### 2026-11-22 — Open questions and Same question, contract v1.29.0

- Adds `GET /api/v1/community/questions` (Community filters plus
  `connections=mine` when signed in) and `PUT`/`DELETE
  /api/v1/posts/{post_id}/reactions/same-question`. `DiscussionPost` gains
  required `same_question_count`, `same_question` and `first_post`.

### 2026-11-15 — Event community not-found, contract v1.28.0

- `GET /api/v1/events/{event_id}/community` answers 404 `event_not_found` for
  an ID that names no event; an event with no activity still reports zeros,
  as does any event while the provider can't be reached. Every collection's
  limit error now reads `limit: use an integer from 1 to 100` (event search,
  notifications and followed discussions said otherwise), and every malformed
  event ID `event_id: use a ticketmaster: prefixed ID`.
