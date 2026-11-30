# Pick swaps

Status: implemented (2026-11-28), the second half of the
[passport + pick swap experiment](ideas/discovery-games.md#optional-game-experiment-passport--pick-swap).
Someone sends one friend one show, with a sentence about why they might like
it. The friend reacts and can send a pick back. Ticketopia has no friend graph
and no messaging, and picks don't add either: there is no inbox between people,
no free-text reply, and nothing is public.

## How a pick travels

1. **Pick for a friend** on an event page (or `send_pick`, or
   `POST /api/v1/me/picks`) asks for one sentence, plain text, up to 280
   characters.
2. The sender gets a **private link** (`/p/{token}`), shown once: only its
   SHA-256 hash is stored. They send it however they like: a text, an email,
   in person.
3. Opening the link needs sign-in; a signed-out visitor signs in and comes
   back to it. While nobody has reacted, any signed-in person with the link
   can see the show, the reason and the sender's name.
4. The **first other account to react** becomes the recipient, in one locked
   update, so two people can't both claim it. From then on only the sender
   and the recipient can open the pick; the link answers "This pick isn't
   available" to anyone else. Reporting from the link preserves the reason
   for moderation and leaves the pick unclaimed.
5. The recipient can send **one pick back** in the same thread (`reply_to`),
   choosing from their saved upcoming shows or any event's **Pick for a
   friend**. A pick back needs no link: it goes to the original sender. The
   sender of a pick back can react to it and pick back again, so a swap can
   go back and forth.

An unclaimed link closes after **30 days**. The sender can **withdraw** a pick
at any time: its link stops opening, and its reason is withheld from the
recipient, who keeps a record that it was withdrawn.

## Reactions

A fixed set, never free text:

- **Saved it** also saves the show to the recipient's private saved events.
- **Not for me.**
- **Went**, offered only once the show's day has started in its own time zone.
  It is self-reported; Ticketopia doesn't check it.

The recipient can change their reaction. Reacting doesn't change Interested,
Going or Went on the event.

## Names

Each side sees the other's **live-activity first name**, else their display
name: nothing else, no profile link or email. Before anyone reacts, only the
sender's name is shown.

## Limits and safety

- Per account: **10 picks** in any 24 hours, and **5** waiting for a reaction
  at once (picks nobody has reacted to in their first 30 days, not withdrawn or
  hidden). Over a limit is 429 `pick_limit`.
- **Reporting** uses the existing [moderation](moderation.md) flow. The
  recipient (or a holder of an unclaimed link) can report a pick's reason
  privately, with the same reasons, context and rate limit as posts. Pick
  cases join the moderator **Review queue**, with Keep, Hide and Restore.
  Hiding withholds the reason from the recipient; the show stays. The sender
  sees the outcome under **Moderation outcomes** and can request another
  review. A moderator can't review their own pick.
- Senders can't react to or report their own picks.

## Notifications

Reactions and picks back reach the sender in the in-app **Notifications** inbox
alongside replies and Helpful updates (see
[followed discussions](followed-discussions.md#pick-updates)): "Sam reacted to
your pick: Saved it" and "Sam sent you a pick back". A changed reaction makes
its update unread again. Updates respect the notifications pause, and disappear
if the pick is withdrawn or hidden. There is no email or push.

## What the experiment can learn

The experiment asks: *did someone help someone else find a show they care
about, and did they want to do it again?* The stored picks answer it without
extra tracking. A pick whose reaction is **Saved it** or **Went** helped
someone find a show. A **pick back** (`reply_to`), or a second pick from the
same sender, is a person choosing to do it again. "Not for me" and unclaimed or
withdrawn links are the misses. Nothing counts page views, and none of it is
shown as a score.

## Pages

- `/me/picks` (**Your events** › **Picks**): received and sent picks.
- `/me/picks/{id}`: a pick and its swap so far, with React, Send a pick back,
  Withdraw and Report as plain forms.
- `/me/picks/new?event_id=…`: write a pick, as a new link or a pick back.
- `/p/{token}`: the shared link.

Everything works without JavaScript. Routes are logged as templates, never
with the token.

## Data

Schema 32 adds `picks` (one row per pick: sender in `account_id`, event,
reason, link hash or `reply_to`, recipient, reaction, expiry, withdrawal,
moderation state) and `pick_notifications` (one envelope per account, pick and
kind). `moderation_reports` and `moderation_decisions` gain `pick_id`, with
exactly one of `post_id` and `pick_id` set. Runtime has `INSERT, UPDATE` on the
two new tables; picks are withdrawn, never deleted.

## API and agent tools

| Route | Tool |
| --- | --- |
| `GET /api/v1/me/picks` | `my_picks` (read) |
| `GET /api/v1/me/picks/{pick_id}` | `pick_details` (read) |
| `GET /api/v1/pick-links/{token}` | `open_pick_link` (read) |
| `POST /api/v1/me/picks` | `send_pick` (write) |
| `PUT /api/v1/me/picks/{pick_id}/reaction` | `react_to_pick` (write) |
| `DELETE /api/v1/me/picks/{pick_id}` | `withdraw_pick` (write) |
| `POST /api/v1/picks/{pick_id}/reports` | `report_pick` (write) |

Contract 1.38.0. Moderators read and decide pick cases at
`/api/v1/moderation/picks/{pick_id}` (and `/decisions`), in the browser only,
as with posts, so those have no tools.

## Verification

- `TestMariaDBPickSwaps`: claiming, privacy, Saved it, Went timing, picks
  back, notifications, limits, expiry, withdrawal, and report, hide and appeal.
- `TestPickRoutes`, `TestPickPageStates`, `TestPickModerationViews`,
  `TestPickTools`: routes, CSRF, the once-only link, page states and tools.
- The review server's `pick-swaps` scenario, in a browser and through `/mcp`.
