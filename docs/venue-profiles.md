# Venue profiles

Status: implemented (2026-11-28). A public page per venue at `/venues/{venue_id}`
describes it from listings Ticketopia has stored, with no provider request. It
answers the first questions from [venue insights](ideas/venue-insights-and-discovery.md):
what is coming up, what plays here, and what entry costs.

## What the page shows

- **Public sale timing:** event overviews show the announced sale start and
  calendar days before the event. Expand the venue comparison to see the
  median without leaving the event (or follow the link without JavaScript).
  The sample dates and count are shown even when fewer than five usable
  pairs are available and the median is withheld. A missing
  public sale is never inferred from a presale or collection timestamp.
  Ticketmaster's January 1, 1900 UTC placeholder counts as missing.

- **Header:** the venue's stored name and location. Signed in, **Follow** uses
  the [private follows](follows.md) form and returns to the page; signed out,
  a sign-in link.
- **Coming up:** the next 10 shows, one per exact name (accents and case
  matter), soonest by local date and time. A run of same-named listings shows
  once, with its upcoming date count. Cancelled listings, listings whose date is
  still to be announced, and Ticketmaster add-ons (parking, upsells) are left
  out. A listing Discover would show as last-known says "Last-known listing;
  check it's still on sale". **Browse this venue in Discover** opens every
  individual listing at the venue, in every category, from today through the
  next 365 days.
- **What plays here:** listings dated in the past year and upcoming (announced
  dates only), each counted
  once by its primary genre, with the top six named and the rest counted as
  other or unknown (Ticketmaster's "Undefined" is unknown). Bars show shares.
- **Typical advertised entry price:** the median, lowest and highest of each
  listing's lowest advertised price **when first observed** by collection, in
  the currency the most listings were priced in. A listing priced in several
  currencies counts toward each, so the choice never depends on the provider's
  range order. Only shown with at least 5 priced listings; otherwise the page
  says how many it has.
- **Median advertised minimum by day:** Monday–Thursday and Friday–Sunday
  appear only when each has at least ten priced listings on the same currency,
  price type and fee basis. Unspecified fees stay separate from included or
  excluded fees. Each group shows priced versus total listings with known
  local dates, using the latest stored schedule even after a reschedule.
  The largest qualifying combined sample wins; ties sort by
  currency, type and fee basis. Differences can reflect different shows.

Every figure states its basis: how many listings, their date span, how many had
no price or another currency. Copy says these are observed Ticketmaster listings,
possibly only part of the venue's programme, and advertised listing prices, not
checkout totals or available tickets. Nothing is predicted.

Event pages link to the profile from Overview's Venue block ("What plays here
and typical prices"), only when the venue has a stored record and listing, so
the link never leads to a 404. Signing in or following from the page returns
to it.

## Data and rules

- **Venue:** the `venues` record written by [event history](event-history.md)
  collection. A profile also needs at least one stored listing (a `venue`
  search facet): a follow can store a venue record from a provider lookup, but
  a private follow never makes a venue publicly resolvable. Otherwise 404
  `venue_not_found`.
- **Consistency:** the profile reads in one read-only repeatable-read
  transaction. The window's listings are read once, and genres and prices come
  from those same rows, so their counts always agree.
- **Listings:** stored `events` at the venue through the `venue` search facet,
  without the Upsell type facet. The window is local dates from 365 days ago
  onward, capped at the newest 2,000 listings (`capped` says when the cap applied,
  and the page says "the newest").
- **Upcoming:** started listings are excluded. A date-only listing stays
  upcoming through its own local day when its time zone is known (and MariaDB
  has named zones), otherwise through yesterday in UTC, so it never leaves
  early. Each upcoming event carries Discover's `meta`: stale when its stored
  data is older than the freshness window or a detail check is pending.
- **Cost:** a synthetic venue with 5,000 listings (1,000 upcoming in 200 names)
  reads its whole profile in about 30 ms locally.
- **First-observed price:** the `event_observations` row at the listing's
  `event_history_state.first_seen`, one primary-key lookup each, so refreshes
  never count a show twice. Listings never observed by collection (for example,
  only saved) count as missing. Decimal prices are compared exactly; an even
  count's median is the mean of the middle two, rounded to cents.

## API and agent tool

`GET /api/v1/venues/{venue_id}/profile` (contract 1.35.0) returns the
`VenueProfile`. It is public and cached like other public event reads, and
accepts no query string at all. Without a stored catalog it is 503
`temporarily_unavailable`. The `venue_profile` agent tool calls the same
service method with `venue_id`. It's public, like `event_details`, and
`find_events` accepts `venue_id` for one venue's listings in its date range (without a city,
and without the signed-in remembered-city default).
`GET /api/v1/venues/{target_id}` remains the signed-in provider lookup used by
follows.

## Verification

- `TestMariaDBVenueProfile`: folding by name, cancellation and add-on exclusion,
  the window, unknown genres, first-observed (not latest) prices, and unknown
  venues.
- `TestSummarizePrices`, `TestVenuePageStates`, `TestVenueProfileRoutes` and
  `TestVenueProfileTool`: the price summary, page states, routes and the agent
  tool.
- Use the `venue-prices` review scenario for a full comparison: Price
  Comparison Hall has ten Thursday listings at USD 20 and ten Friday listings
  at USD 30. `discover-last-known` and `populated` cover sparse profiles.
