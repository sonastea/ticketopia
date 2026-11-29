# Followed discussions

Implemented with opt-in accounts and MariaDB **schema 12**. Follow/unfollow an
individual event conversation privately; posting, saving and artist/venue follows
do not automatically subscribe you. No email or browser push is sent.

## Use

Open a conversation and expand **Follow this conversation**. Choose:

- **Every new reply:** one in-app update for each new reply from someone else.
- **Daily summary:** one grouped update per conversation at the next midnight UTC.
- **Weekly summary:** one grouped update at the next Monday midnight UTC.
- **Muted:** retain the follow without delivering updates.

Read `/me/discussions` for followed conversations and **Notifications**
(`/me/notifications`) for due reply and [Helpful](#helpful-updates) updates; both
are linked from Profile. Updates name the event and visible
reply count, not a copy of contribution text. **Open conversation at reply** selects
the latest visible reply even outside the first reply page. Mark read separately;
opening a link does not silently change state. Read updates remain in the inbox.
Native forms and links work without JavaScript.

Both pages share the **Updates** navigation family. Followed records lead with
event/date/venue, actual reply count and readable frequency, then the visible
root or its content-free placeholder. **Open conversation** is primary; frequency
editing stays independent. Inbox records show the actual **Available** UTC time,
explicit **Unread**/**Read** text and exact-reply action; **Mark read** is secondary.
Distinct conversations stay separate even when they belong to the same event.

Accounts start with **Pause all notifications** enabled. Resume in Preferences to
receive future replies. Pause overrides every conversation frequency: no replies
created during the pause are queued, and the inbox is withheld until resumed.
Already queued pre-pause updates remain. Digest schedules use UTC, not the profile
time zone; the UI explicitly explains this.

No historical replay occurs on follow, resume or re-follow. Own replies, edits,
reports and moderation decisions do not generate updates; Helpful generates only
the post author's [Helpful update](#helpful-updates). Repeated
publication requests do not duplicate notifications. Changing frequency cancels
unread updates, including pending summaries; unchanged retries preserve them.
Unfollowing deletes that conversation's notification history and pending updates.

## Helpful updates

When other people mark your question, tip or reply Helpful, **Notifications**
shows one private update per post per UTC day, after that day ends: "Sam and 2
others found your reply helpful", with **Open your reply**. It doesn't depend on
following the conversation.

- **Names:** only first names people chose to show in live activity (up to two,
  newest first); everyone else is counted ("Someone", "3 people"). Helpful stays
  anonymous to everyone else, as before.
- **What counts:** that day's marks that still stand, from people other than you.
  Marks made before schema 29 have no time, so they keep the public count but
  never count or get named.
  Removing a mark before delivery cancels it; an update with no marks left isn't
  shown. Your own marks never count.
- **Withheld:** a hidden or removed post shows no update, and pause works as for
  replies. A post's day is queued only by a mark that arrives while you aren't
  paused; once queued, it counts all that day's standing marks. Pausing also
  withholds the inbox until you resume.
- **Storage:** an envelope (`helpful_notifications`) holds only the recipient,
  post and delivery window. Counts and names are read from current marks
  (`post_helpful.created_at`) when the inbox loads. A new mark queues its day's
  envelope in the same transaction.
- **Inbox page:** reply and Helpful updates share one newest-first page and
  cursor. Each kind reads its own keyset page, and the page merges them.
- **Agents:** may set Helpful with `publish`, which notifies like a person's
  mark. Thank-you notes from the design are not built.

## Pick updates

[Pick swaps](picks.md) add two kinds to the same inbox, newest first with one
cursor: `pick_reaction` when the recipient of your pick reacts ("Sam reacted to
your pick: Saved it"), and `pick_back` when someone sends you a pick back. Each
links to the pick at `/me/picks/{id}`. A changed reaction refreshes its update
and makes it unread again. An envelope (`pick_notifications`) holds only the
recipient, pick and kind; the reaction and the other person's live-activity
first name (else display name) are read from the pick when the inbox loads.
Pause withholds them as it does replies, and a withdrawn or hidden pick's
updates disappear.

## Visibility and privacy

Follows and inboxes are owner-only and `private, no-store`; they never enter public
profiles or participant counts. Followed roots use the same public, permission-
filtered projection as discussions. Hidden/removed roots remain content-free
placeholders in the follow collection, with remaining replies reachable normally.

Delivery checks current visibility, not the publication-time snapshot. Hidden or
removed roots suppress all reply notifications for that thread. A Helpful update
depends only on its own post, so one on a visible reply still shows under a
hidden root. Hidden/removed replies
are excluded from summaries and direct link selection. An empty summary is withheld.
Restored, currently public content can become eligible again. Following a hidden
root retains it privately but does not queue replies while the root is hidden.
Direct thread reads recheck visibility if moderation occurs after inbox delivery.
The inbox selects a page of currently visible envelopes before reading event
names and aggregating reply details. Hidden envelopes do not consume page slots;
counts and latest-reply links reflect current visibility in that same read.

Notification storage contains only owner/thread/reply IDs, delivery window, and
read state. It copies no contribution body, author attribution, report reason,
reporter identity, private notes, or evidence. No reporting/moderation tables are
joined for notification delivery. Report/decision activity itself is not announced.

## API and persistence

OpenAPI **1.12.0** documents:

| Method | Route | Purpose |
| --- | --- | --- |
| GET, PUT, DELETE | `/api/v1/events/{event_id}/discussions/{discussion_id}/follow` | Read/set/remove your follow |
| GET | `/api/v1/me/discussions` | Private followed collection |
| GET | `/api/v1/me/notifications` | Due, currently visible reply and Helpful updates (`kind`) |
| PUT | `/api/v1/me/notifications/{notification_id}/read` | Mark a delivered update read |

Follow PUT requires `{"frequency":"immediate|daily|weekly|muted"}` (one enum value).
DELETE/read PUT require empty bodies. Writes reject query parameters, repeated,
unknown and null JSON fields; cookie writes require same-origin/CSRF checks, bearer
identity takes precedence. Event/thread ancestry is checked. Collections accept
`limit` (1–100, default 20) and owner/collection-bound `cursor`; they use descending
time/binary-ID keysets without a snapshot pin. Read-state updates are owner-only,
idempotent; not-due/hidden/paused/muted or another owner's IDs return 404.

Schema 12 adds `discussion_follows`, `discussion_notifications` and
`discussion_notification_posts`. Reply publication and notification enqueue commit
in the same transaction. Root locking serializes subscription changes/publication;
durable envelope uniqueness coalesces UTC summary windows. Fan-out is set-based:
one recipient read and two multi-row writes per 500 followers, so lock time grows
with chunks rather than per-follower statements. Followed-conversation pages load
their roots in the same query. Delivery happens on
inbox reads after the due time; no background worker, external transport, live
polling, retention job or high-fanout capacity certification is included.

For upgrades (currently to schema 29, which adds Helpful updates and a runtime
grant), follow [upgrade compatibility](persistence.md#rolling-update-compatibility).
Do not run `make db-setup` against a shared service.

## Verification

Tests cover reply/queue atomic rollback, concurrent retry uniqueness, schema-11
preservation, restart, owner/collection-scoped pagination, frequencies, pause/mute,
own-reply suppression, ancestry, unfollow cleanup and delivery-time moderation.
Statement-cap tests bound 1,000-follower publication and followed-conversation
pages; `BenchmarkMariaDBDiscussionReplyFanout` measures 1/100/1,000 followers.
HTTP tests cover strict inputs, credentials, CSRF, private projections and redirects.
The synthetic browser journey checks native follow/read/unfollow, exact off-page
reply navigation, compact/enlarged text layouts and automated accessibility:

```sh
MARIADB_TEST_ADDR=127.0.0.1:3307 go test -race ./...
go vet ./...
DISCUSSION_BROWSER_SCRIPT="$PWD/scripts/discussion-follows-browser.cjs" \
PLAYWRIGHT_MODULE=/path/to/node_modules/playwright \
AXE_SCRIPT=/path/to/node_modules/axe-core/axe.min.js \
MARIADB_TEST_ADDR=127.0.0.1:3307 \
go test ./internal/persistence -run TestMariaDBDiscussionBrowserReview -count=1 -v
make check
```

The browser journey passes 52 checks and six zero-violation axe scans; existing
discussion behavior passes another 24 checks without recapturing unrelated UI.
The real-MariaDB race suite, targeted queue rollback/schema-upgrade/pagination
tests, vet, production build and OpenAPI lint pass (lint retains the two existing
health-route warnings).

This is isolated fixture evidence, not physical-device, manual screen-reader,
cross-browser, production delivery or public-pilot certification.
