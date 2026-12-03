# Event community changes

[Older history](archive/event-communities/).

## Unreleased

### 2026-12-03 — Your plans shortcut

- The **Your plans** jump under Tickets and Save is now a flat outlined
  shortcut with a calendar tile and a down arrow, not plain underlined text.
  The heading it lands on shows a static focus ring, since short pages can't
  scroll it to the top. It names your own choice (**Interested**, **Going** or
  **Went**) and follows confirmed changes without a reload. See
  [DESIGN.md](../../DESIGN.md#buttons).
- In the desktop preview, scrolling stays inside the preview: the results list
  beside it no longer moves. Before, it moved for the **Your plans** and
  **Back to event sections** jumps (up to 372px), opening or switching to a
  linked post, revealing section links, and opening a reply box or more
  replies. `scripts/preview-scroll-properties.cjs` checks this with seeded
  random viewports, scroll positions and controls (see
  [UI components](../ui-components.md)).

### 2026-12-02 — Filter your event interests by stage

- The private [Interests collection](../event-interest.md#web-behavior) can
  show All, Interested, Going, or Went. The filter applies before pagination and
  stays in place when returning from an event. No database migration.

### 2026-12-01 — Quieter event sections

- Section links and recovery follow the event facts, and compact artwork
  follows ticket actions. Shortcuts connect long sections to plans. A successful
  keyboard retry returns focus to the selected link. Empty states pair one short
  status with one action. Composers explain public posting, positive interest
  counts explain private choices, and the roster announces updates. Overview
  leads with practical details when the event description is missing. See
  [event presentation guidance](../design-guidelines.md#event-presentation).

### 2026-11-28 — Going and Went

- Interested now has later stages: **I'm going** before the event, then **Did
  you go?** after it, where Yes marks Went and offers the after-show composer.
  They share the choice's visibility, count anonymously, and show on public
  participant lists and profiles only for public choices. Both are
  self-reported. See [Going and Went](../event-interest.md#going-and-went).

### 2026-11-28 — Prompts that follow the event, and venue tips

- The question composer's starters and the empty **Questions & tips** line now
  follow the event's date in its own time zone: before the show, on the day,
  and after it. They are prompts only and record no attendance.
- **From past shows at this venue** shows up to three visible questions, tips
  or replies from earlier events at the same venue, most Helpful first, with
  links to their own conversations. They never count toward this event. See
  [event-phase prompts and venue tips](../event-discussions.md#event-phase-prompts-and-venue-tips).

### 2026-11-28 — A separate moderator workspace

- The review queue leaves the personal Safety tabs, which now hold only your own
  reports and moderation outcomes. Moderators get a separate **Review queue**
  link with a pending count, and the queue and case pages open their own
  workspace header with one **Awaiting review / All cases** filter, following
  Discourse, Reddit, Mastodon and NodeBB, which all keep moderator tools apart
  from the personal account.
- Queue cases show status, pending reasons with counts, when they were reported,
  the event, the contribution and its author. A case shows its evidence before
  the decision: the exact reply in context, dated reports and author requests,
  and earlier decisions. Decisions are choices that state their effect.
- `GET /api/v1/moderation` items add `pending_reasons`, `waiting_since` and
  `last_action` (contract v1.33.0). See [moderation](../moderation.md).

### 2026-11-26 — Replies expand in place

- On an event's **Questions & tips**, each question or tip has a **N replies**
  toggle that expands its replies beneath it, like a comment thread: oldest
  first, **Show more replies**, Helpful and Reply on each, and a reply box at
  the end. Reply on a reply loads its own reply box, and a write refreshes only
  that conversation. Without script the link still opens the conversation page,
  which stays for sharing and notifications. See
  [web experience](../event-discussions.md#web-experience).

### 2026-11-22 — Live replies for people taking part

- While a signed-in person takes part in an open conversation (following it,
  its author, a replier on the page, or writing a reply) and its tab is
  visible, it checks for other people's new replies. It checks every 10s while
  active, every 30s when idle, and stops after ten idle minutes or when hidden.
  A polite announcement and a sticky **Show N new replies** open the
  conversation at the first new reply, keeping drafts; nothing moves first.
  Approved in PRODUCT.md. `DISCUSSION_LIVE_CHECKS_PER_MINUTE` (default 30, 0
  off) bounds each account.
- Checks find every reply, including one committing just after the page's
  read (an overlap bounded by the query timeout). "Show" opens the replies from
  the first unseen one, so long threads show them all.
- New `make live-replies` and `make live-replies-benchmark`, and a browser
  measurement. Locally the limit is about 12,000–14,000 people taking part at
  once, with MariaDB saturating first. Replies are offered within one interval
  and shown in about 60 ms. See [live replies](../event-discussions.md#live-replies)
  and the [benchmark](../design/community-list-revamp.md#phase-3--threads-that-update-while-you-read).
