# Discovery passport changes

## Unreleased

### 2026-11-28 — Discovery passport

- A private page at `/me/passport` (**Your events** › **Passport**) records the
  distinct venues and genres a person explored through their own saves,
  Interested choices, recommendations and follows, each discovered, saved or
  attended (a self-reported Went). Entries come from current records, so
  repeated save/unsave never adds one and browsing never counts.
- An optional next discovery (one venue or genre) lists its upcoming stored
  listings with Venue profile and Discover links, and stays until changed.
  Without one, the page suggests nearby venues and genres not yet in the
  passport. Plain forms; they work without JavaScript.
- `GET /api/v1/me/passport`, `PUT`/`DELETE /api/v1/me/passport/next` and the
  `my_passport`, `set_next_discovery` and `clear_next_discovery` agent tools
  share one service. Schema 31 adds `passport_goals`. See
  [discovery passport](../passport.md).
