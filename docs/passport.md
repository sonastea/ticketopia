# Discovery passport

Status: implemented (2026-11-28), the first half of the
[passport + pick swap experiment](ideas/discovery-games.md#optional-game-experiment-passport--pick-swap).
A private page at `/me/passport` (account **Your events** › **Passport**)
records the distinct venues and genres a person has explored, and lets them
choose one next discovery to aim for. Nothing on it is public.

## What counts

The passport is read from the person's own current records. It keeps no
separate log:

| Source | Adds |
| --- | --- |
| Saved events (`saved_events`) | the event's venues and primary genre |
| Interested choices (`event_interests`, any stage) | the event's venues and primary genre |
| Recommendations not withdrawn (`event_recommendations`) | the event's venues and primary genre |
| Venue follows (`venue_follows`) | the venue |
| Artist follows (`artist_follows`) | the primary genre most of that artist's stored listings from the past two years on are in (ties by name, then ID) |

- **Distinct entries.** Each venue and genre appears once. An event counts once
  per venue (even when listed twice) and once for its primary genre. Saving and
  unsaving repeatedly never adds anything.
- **Explicit actions only.** Page views, clicks, searches and other people's
  activity never count.
- **Left out:** ticket add-ons (Ticketmaster's Upsell type) and genres that are
  missing or "Undefined", as on [venue profiles](venue-profiles.md).
- **Current, not historical.** Removing the last save, choice, recommendation or
  follow at a venue or in a genre removes its entry. Quiet weeks change nothing.

### Levels

Each entry shows the furthest level it reached:

- **Attended:** an event there is marked Went
  ([Going and Went](event-interest.md#going-and-went)). Attendance is
  self-reported; Ticketopia doesn't check it, and the page says so.
- **Saved:** an event there is saved.
- **Discovered:** anything else: Interested or Going, a recommendation, or a
  follow.

Each entry also lists its counts in the person's own terms ("2 of your events ·
1 saved · 1 you went to · you follow it") and "Since" the month of the earliest
current action. Entries are newest first. The summary counts entries by level
("3 venues: 1 attended, 2 discovered").

## Next discovery

Choosing a next discovery is optional. A person can aim for one venue or genre,
picked from the page's suggestions or from their own entries. It replaces any
earlier choice, never expires, and can be cleared with **Stop aiming for this**.
The choice needs a stored listing there that isn't a ticket add-on. Its name,
category and location come from stored data, never from the request. The page's
form stores the choice and redirects; the API and agent tool return the
updated passport.

- **Venue:** up to 5 upcoming stored listings at the venue in the next 90 days
  (one per exact name, so a run shows once), with a **Venue profile** link when
  the venue has a [profile](venue-profiles.md) and **Browse in Discover**.
- **Genre:** the same for listings with it as their primary genre, around the
  person's saved city (its metro area, as Radar reads it). Without a saved city the page asks for one. **Browse in Discover**
  filters Discover by the genre and its category in that city.
- It shows the target's current passport level, or "Not in your passport yet".
  When nothing is listed, the page says it stays and to check back another week.

**Suggestions** are read only while no next discovery is chosen (the API
returns none beside one). They show up to 4 venues and 4 genres around the saved
city that have the most upcoming stored listings in the next 90 days and aren't
in the passport yet, from the 100 busiest of each. Without a saved
city the page links to preferences.

Upcoming listings and suggestions read stored data only, with no provider
request. Cancelled, postponed, undated and started listings are left out, and
listings Discover would show as last-known say so.

## Data

- The passport reads in one read-only repeatable-read transaction.
- Venue names and locations come from the venue record when there is one,
  otherwise from the event's listing. Genre names and categories come from
  the event's primary classification.
- The only new state is `passport_goals` (schema 31): one row per account with
  `kind`, `target_id`, `category_id`, `name`, `location` and `chosen_at`. It
  cascades with the account and is cleared by `make local-test-accounts-clean`.

## API and agent tools

All are owner-only, private and `no-store` (contract 1.37.0):

- `GET /api/v1/me/passport` returns the `Passport`: `summary`, `venues`,
  `genres`, `next`, `suggestions` and `scope`.
- `PUT /api/v1/me/passport/next` with `{"kind": "venue" | "genre", "id": ...}`
  sets the next discovery and returns the passport. An unknown target is 404
  `discovery_target_not_found`.
- `DELETE /api/v1/me/passport/next` clears it (204, idempotent).

The agent tools `my_passport` (read), `set_next_discovery` and
`clear_next_discovery` (write) call the same service methods. None of them
publish. See [agent tools](app-mcp.md).

## Verification

- `TestBuildLevelsAndCounts`, `TestBuildNextAndSuggestions`: levels, counts,
  add-ons, unnamed genres, ordering, the next discovery's level and listings,
  and suggestions.
- `TestMariaDBPassport`: repeated save/unsave, withdrawn recommendations,
  add-ons, another account's activity, artist genres, suggestions, and
  setting, replacing and clearing the next discovery.
- `TestPassportRoutes`, `TestPassportPageStates`, `TestPassportTools`: auth,
  CSRF, the plain forms, page states and the agent tools.
- The review server's `discovery-passport` scenario, in a browser and through
  `/mcp`.
