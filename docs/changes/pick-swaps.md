# Pick swaps changes

## Unreleased

### 2026-11-28 — Pick swaps

- **Pick for a friend** on an event sends one show with a sentence about why
  (plain text, up to 280 characters) as a private link, shown once. The first
  other signed-in account to react becomes its recipient; then only the two of
  them see it. Unclaimed links close after 30 days; senders can withdraw.
- Fixed reactions, no free text: Saved it (also saves the show), Not for me,
  and Went (self-reported, once the show's day starts). The recipient can send
  one pick back in the same thread. Names are live-activity first names, else
  display names.
- Limits: 10 picks a day and 5 waiting at once per account. Reasons are
  reported through moderation, which now reviews picks beside posts.
  Reactions and picks back reach the sender in Notifications.
- Pages at `/me/picks` and `/p/{token}` work without JavaScript. Seven
  routes and agent tools share one service. Schema 32. See
  [pick swaps](../picks.md).
