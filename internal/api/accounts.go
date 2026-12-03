package api

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/discussionfollows"
	"github.com/sonastea/ticketopia/internal/discussions"
	"github.com/sonastea/ticketopia/internal/drafts"
	"github.com/sonastea/ticketopia/internal/eventactivity"
	"github.com/sonastea/ticketopia/internal/follows"
	"github.com/sonastea/ticketopia/internal/interests"
	"github.com/sonastea/ticketopia/internal/moderation"
	"github.com/sonastea/ticketopia/internal/passport"
	"github.com/sonastea/ticketopia/internal/picks"
	"github.com/sonastea/ticketopia/internal/radar"
	"github.com/sonastea/ticketopia/internal/recommendations"
	"github.com/sonastea/ticketopia/internal/reminders"
	"github.com/sonastea/ticketopia/internal/saved"
	"github.com/sonastea/ticketopia/internal/useractivity"
	"github.com/sonastea/ticketopia/views/account"
	"github.com/sonastea/ticketopia/views/home"
)

var errCSRF = errors.New("refresh this page and try again")
var errDisabled = errors.New("accounts are not enabled on this server")

// API token limits: errTokenReadOnly for changes through a read-only token,
// errTokenPublic for public actions without publish, and errBrowserOnly for
// what only the person does on the web whatever the token holds.
var (
	errTokenReadOnly = errors.New("this API token can only read")
	errTokenPublic   = errors.New("this API token can't act publicly")
	errBrowserOnly   = errors.New("only the person can do this on the website")
)

func privateAccountResponse(c echo.Context) {
	c.Response().Header().Set("Cache-Control", "private, no-store")
	// Retain a same-origin form's Origin header while withholding cross-origin
	// referrers. no-referrer can make a legitimate browser POST send Origin:null.
	c.Response().Header().Set("Referrer-Policy", "same-origin")
	if strings.HasPrefix(c.Path(), "/auth/") {
		// Authorization codes must not appear in a subsequent page's Referer.
		c.Response().Header().Set("Referrer-Policy", "no-referrer")
	}
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
}
func (a *api) accountRoutes(e *echo.Echo) {
	e.GET("/auth/sign-in", a.signInPage)
	e.GET("/auth/google/start", a.googleStart)
	e.GET("/auth/google/callback", a.googleCallback)
	e.POST("/auth/logout", a.logoutPage(false))
	e.POST("/auth/logout-all", a.logoutPage(true))
	e.GET("/me", a.accountPage("profile"))
	e.GET("/me/privacy", a.accountPage("privacy"))
	e.GET("/me/preferences", a.accountPage("preferences"))
	e.GET("/me/security", a.accountPage("security"))
	e.GET("/me/interests", a.accountPage("interests"))
	e.POST("/me/profile", a.updateAccountPage("profile"))
	e.POST("/me/privacy", a.updateAccountPage("privacy"))
	e.POST("/me/preferences", a.updateAccountPage("preferences"))
	e.POST("/me/tokens", a.createTokenPage)
	e.POST("/me/tokens/:credential_id/revoke", a.revokeTokenPage)
	e.GET("/users/:user_id", a.publicProfilePage)
	e.GET("/api/v1/me", a.meHandler)
	e.GET("/api/v1/me/profile", a.profileHandler)
	e.PATCH("/api/v1/me/profile", a.patchProfileHandler)
	e.GET("/api/v1/me/preferences", a.preferencesHandler)
	e.PATCH("/api/v1/me/preferences", a.patchPreferencesHandler)
	e.GET("/api/v1/users/:user_id", a.publicProfileHandler)
	e.GET("/api/v1/me/tokens", a.tokensHandler)
	e.POST("/api/v1/me/tokens", a.createTokenHandler)
	e.DELETE("/api/v1/me/tokens/:credential_id", a.revokeTokenHandler)
	e.DELETE("/api/v1/me/session", a.deleteSessionHandler)
}
func (a *api) enabled() bool { return a.accounts != nil && a.authConfig.Enabled }
func (a *api) cookie(c echo.Context, kind, raw string, lifetime time.Duration) {
	age := int(lifetime.Seconds())
	expires := time.Now().Add(lifetime)
	if raw == "" {
		age = -1
		expires = time.Unix(1, 0)
	}
	c.SetCookie(&http.Cookie{Name: a.authConfig.CookieName(kind), Value: raw, Path: "/", MaxAge: age, Expires: expires, HttpOnly: true, Secure: a.authConfig.Secure(), SameSite: http.SameSiteLaxMode})
}

// newTokenLifetime bounds the one-time hand-off of a freshly created API token
// from the creating POST to the redirected settings page.
const newTokenLifetime = time.Minute

func (a *api) newTokenCookie(c echo.Context, raw string) {
	age, expires := int(newTokenLifetime.Seconds()), time.Now().Add(newTokenLifetime)
	if raw == "" {
		age, expires = -1, time.Unix(1, 0)
	}
	// Strict: only the same-site redirect from the creating form carries it.
	c.SetCookie(&http.Cookie{Name: a.authConfig.CookieName("new_token"), Value: raw, Path: "/", MaxAge: age, Expires: expires, HttpOnly: true, Secure: a.authConfig.Secure(), SameSite: http.SameSiteStrictMode})
}

// peekNewToken returns a token handed off by createTokenPage while it still
// authenticates as the signed-in account. A definitively invalid or foreign
// value is cleared at once; a valid one is cleared by renderAccount only once
// the page showing it renders, so a transient failure still allows a retry
// and refreshing after it is shown never reveals the secret again.
func (a *api) peekNewToken(c echo.Context, owner string) (string, error) {
	cookie, err := c.Cookie(a.authConfig.CookieName("new_token"))
	if err != nil {
		return "", nil
	}
	p, err := a.accounts.Authenticate(c.Request().Context(), cookie.Value, "api")
	if errors.Is(err, accounts.ErrUnauthenticated) || (err == nil && p.Account.ID != owner) {
		a.newTokenCookie(c, "")
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return cookie.Value, nil
}

// Only a local, known page may be resumed. Never redirect to an auth endpoint,
// encoded slash/backslash, external origin, or user-controlled fragment.
func safeAuthReturn(raw string) string {
	if strings.HasPrefix(raw, "/me/discussions") || strings.HasPrefix(raw, "/me/notifications") {
		return safeDiscussionFollowReturn(raw)
	}
	if strings.HasPrefix(raw, "/radar") {
		return safeRadarReturn(raw)
	}
	if strings.HasPrefix(raw, "/follows") {
		return safeFollowReturn(raw)
	}
	if strings.HasPrefix(raw, "/moderation") || strings.HasPrefix(raw, "/posts/") || strings.HasPrefix(raw, "/me/reports") || strings.HasPrefix(raw, "/me/moderation") {
		return safeModerationReturn(raw)
	}
	if isDiscussionReturn(raw) {
		return safeDiscussionReturn(raw)
	}
	if strings.HasPrefix(raw, "/community") {
		return safeCommunityReturn(raw)
	}
	if strings.HasPrefix(raw, "/users/") {
		return safeProfileReturn(raw)
	}
	if strings.HasPrefix(raw, "/venues/") {
		if venue, ok := venueReturn(raw); ok {
			return venue
		}
		return "/me"
	}
	if len(raw) > 4096 || strings.ContainsAny(raw, "\\\r\n\x00") {
		return "/me"
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.Fragment != "" || u.RawPath != "" || !strings.HasPrefix(u.Path, "/") {
		return "/me"
	}
	if u.Path == "/oauth/authorize" {
		// The authorization request is validated again when it resumes.
		if _, err := url.ParseQuery(u.RawQuery); err != nil || u.RawQuery == "" {
			return "/me"
		}
		return u.String()
	}
	if u.Path == "/" {
		values, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return "/me"
		}
		if _, _, _, err := webSearch(values); err != nil {
			return "/me"
		}
		return u.String()
	}
	if u.Path == "/me" || u.Path == "/me/privacy" || u.Path == "/me/preferences" || u.Path == "/me/security" || u.Path == "/me/drafts" || u.Path == "/me/interests" || u.Path == "/saved" {
		if u.Path == "/saved" {
			return safeSaveReturn(raw)
		}
		if u.Path == "/me/interests" && u.RawQuery != "" {
			return safeInterestReturn(raw)
		}
		if u.RawQuery != "" {
			return "/me"
		}
		return u.Path
	}
	if strings.HasPrefix(u.Path, "/events/ticketmaster:") && !strings.Contains(strings.TrimPrefix(u.Path, "/events/"), "/") {
		return u.String()
	}
	return "/me"
}
func (a *api) signInPage(c echo.Context) error {
	privateAccountResponse(c)
	message := ""
	if c.QueryParam("cancelled") == "true" {
		message = "Sign-in was cancelled. You can try again or keep discovering events."
	}
	return a.signInResponse(c, http.StatusOK, message)
}

// returnEventID names the event a validated sign-in destination resumes.
func returnEventID(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	if strings.HasPrefix(u.Path, "/events/") {
		return strings.SplitN(strings.TrimPrefix(u.Path, "/events/"), "/", 2)[0]
	}
	return u.Query().Get("selected_event")
}

// signInIntent accepts only a Save of the event the visitor returns to, so the
// completed action is always visible on the resumed page.
func (a *api) signInIntent(intent, target string) string {
	if intent != "save" || !a.savesEnabled() || saved.ValidateID(returnEventID(target)) != nil {
		return ""
	}
	return intent
}

func (a *api) signInResponse(c echo.Context, status int, message string) error {
	privateAccountResponse(c)
	target := safeAuthReturn(c.QueryParam("return_to"))
	id := returnEventID(target)
	name := ""
	if id != "" && (a.saved != nil || a.events != nil) {
		// Optional event context must never block sign-in or erase its destination.
		if detail, err := a.eventDetail(c.Request().Context(), id); err == nil {
			name = detail.Item.Name
		}
	}
	return render(c, status, account.SignInContext(a.enabled(), target, message, name, a.signInIntent(c.QueryParam("intent"), target)))
}
func (a *api) googleStart(c echo.Context) error {
	privateAccountResponse(c)
	if !a.enabled() {
		return a.signInStartError(c, errDisabled)
	}
	if err := a.accounts.Allow(c.Request().Context(), "login", c.RealIP()); err != nil {
		return a.signInStartError(c, err)
	}
	returnTo := safeAuthReturn(c.QueryParam("return_to"))
	l, target, err := a.accounts.Begin(c.Request().Context(), returnTo)
	if err != nil {
		return a.signInStartError(c, err)
	}
	a.cookie(c, "flow", l.Browser, accounts.FlowLifetime)
	// The intent shares the flow cookie's lifetime and is replaced by every start,
	// so it can only apply to the flow this browser most recently began.
	if intent := a.signInIntent(c.QueryParam("intent"), returnTo); intent != "" {
		a.cookie(c, "intent", intent, accounts.FlowLifetime)
	} else {
		a.cookie(c, "intent", "", 0)
	}
	return c.Redirect(http.StatusSeeOther, target)
}

// completeSignInIntent saves the event the stored destination resumes. Sign-in
// already succeeded, so a failed save leaves the resumed page's Save control
// showing the true state rather than blocking the session.
func (a *api) completeSignInIntent(c echo.Context, intent, owner, returnTo string) {
	if a.signInIntent(intent, returnTo) == "" {
		return
	}
	id := returnEventID(returnTo)
	if _, _, err := a.saved.Save(c.Request().Context(), owner, id); err != nil {
		a.logger.Warn().Err(err).Str("event_id", id).Msg("sign-in save intent failed")
	}
}

func (a *api) signInStartError(c echo.Context, err error) error {
	status, _, detail, _ := accountError(err)
	if status == http.StatusTooManyRequests {
		c.Response().Header().Set("Retry-After", "600")
	}
	return a.signInResponse(c, status, detail)
}
func (a *api) googleCallback(c echo.Context) error {
	privateAccountResponse(c)
	if !a.enabled() {
		return a.accountPageError(c, errDisabled)
	}
	if err := a.accounts.Allow(c.Request().Context(), "callback", c.RealIP()); err != nil {
		return a.accountPageError(c, err)
	}
	cookie, err := c.Cookie(a.authConfig.CookieName("flow"))
	if err != nil {
		return a.accountPageError(c, accounts.ErrFlow)
	}
	a.cookie(c, "flow", "", 0)
	intent := ""
	if cookie, err := c.Cookie(a.authConfig.CookieName("intent")); err == nil {
		intent = cookie.Value
		a.cookie(c, "intent", "", 0)
	}
	for _, key := range []string{"state", "code", "error"} {
		if len(c.QueryParams()[key]) > 1 {
			return a.accountPageError(c, accounts.ErrFlow)
		}
	}
	if c.QueryParam("error") != "" {
		returnTo, err := a.accounts.Cancel(c.Request().Context(), c.QueryParam("state"), cookie.Value)
		if err != nil {
			return a.accountPageError(c, err)
		}
		returnTo = safeAuthReturn(returnTo)
		retry := "/auth/sign-in?cancelled=true&return_to=" + url.QueryEscape(returnTo)
		if a.signInIntent(intent, returnTo) != "" {
			retry += "&intent=" + intent
		}
		return c.Redirect(http.StatusSeeOther, retry)
	}
	signedIn, raw, returnTo, err := a.accounts.Complete(c.Request().Context(), c.QueryParam("state"), cookie.Value, c.QueryParam("code"))
	if err != nil {
		return a.accountPageError(c, err)
	}
	// Replace any existing browser credential rather than leaving it active.
	if old, err := a.browserPrincipal(c); err == nil {
		_ = a.accounts.Revoke(c.Request().Context(), old.Account.ID, old.Credential.ID)
	}
	a.cookie(c, "session", raw, accounts.CredentialLifetime)
	returnTo = safeAuthReturn(returnTo)
	a.completeSignInIntent(c, intent, signedIn.ID, returnTo)
	return c.Redirect(http.StatusSeeOther, returnTo)
}

type requestAuthentication struct {
	principal accounts.Principal
	err       error
}

func (a *api) authenticateRequest(c echo.Context, raw, kind string) (accounts.Principal, error) {
	key := "ticketopia.authentication." + kind
	if cached, ok := c.Get(key).(requestAuthentication); ok {
		return cached.principal, cached.err
	}
	p, err := a.accounts.Authenticate(c.Request().Context(), raw, kind)
	c.Set(key, requestAuthentication{p, err})
	return p, err
}

func (a *api) browserPrincipal(c echo.Context) (accounts.Principal, error) {
	if !a.enabled() {
		return accounts.Principal{}, errDisabled
	}
	cookie, err := c.Cookie(a.authConfig.CookieName("session"))
	if err != nil {
		return accounts.Principal{}, accounts.ErrUnauthenticated
	}
	return a.authenticateRequest(c, cookie.Value, "session")
}
func (a *api) principal(c echo.Context, browserOnly bool) (accounts.Principal, error) {
	privateAccountResponse(c)
	if !a.enabled() {
		return accounts.Principal{}, errDisabled
	}
	if h := c.Request().Header.Get("Authorization"); h != "" {
		if browserOnly || !strings.HasPrefix(h, "Bearer ") {
			return accounts.Principal{}, accounts.ErrUnauthenticated
		}
		return a.authenticateRequest(c, strings.TrimPrefix(h, "Bearer "), "api")
	}
	return a.browserPrincipal(c)
}
func (a *api) checkWrite(c echo.Context, p accounts.Principal) error {
	if p.Credential.Kind == "api" {
		if !p.Credential.Can(accounts.ScopeWrite) {
			return errTokenReadOnly
		}
		return nil
	}
	if c.Request().Header.Get("Sec-Fetch-Site") == "cross-site" {
		return errCSRF
	}
	if origin := c.Request().Header.Get("Origin"); origin != "" && origin != a.authConfig.BaseURL {
		return errCSRF
	}
	if ref := c.Request().Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		if err != nil || u.Scheme+"://"+u.Host != a.authConfig.BaseURL {
			return errCSRF
		}
	}
	provided := c.Request().Header.Get("X-CSRF-Token")
	if provided == "" && !strings.HasPrefix(c.Path(), "/api/") {
		provided = c.FormValue("csrf_token")
	}
	if subtle.ConstantTimeCompare([]byte(provided), []byte(p.CSRF)) != 1 {
		return errCSRF
	}
	return nil
}

// checkPublic lets an API token act publicly (post, recommend, react, make
// Interested public, publish drafts) only when the person allowed it to post
// as them, within the account's hourly allowance. Browser sessions pass. A
// request that then fails gets its allowance back (accountProblem).
func (a *api) checkPublic(c echo.Context, p accounts.Principal) error {
	if p.Credential.Kind != "api" {
		return nil
	}
	if !p.Credential.Can(accounts.ScopePublish) {
		return errTokenPublic
	}
	if err := a.allowPublish(p.Account.ID); err != nil {
		return err
	}
	if a.publishLimit != nil {
		owner := p.Account.ID
		c.Set(publishRefundKey, func() { a.publishLimit.Refund(owner) })
	}
	return nil
}

// publishRefundKey holds the refund for a request's public action.
const publishRefundKey = "ticketopia.publish.refund"

// checkBrowser keeps editing or removing the person's posts, their profile
// and moderation on the web: no API token does these.
func checkBrowser(p accounts.Principal) error {
	if p.Credential.Kind == "api" {
		return errBrowserOnly
	}
	return nil
}
func (a *api) requireAPI(c echo.Context, write, browserOnly bool) (accounts.Principal, error) {
	if len(c.QueryParams()) > 0 {
		return accounts.Principal{}, &accounts.ValidationError{Field: "query", Message: "this route does not accept query parameters"}
	}
	p, err := a.principal(c, browserOnly)
	if err != nil {
		return p, err
	}
	if write {
		err = a.checkWrite(c, p)
	}
	return p, err
}
func accountError(err error) (int, string, string, map[string]string) {
	var limited errPublishLimited
	if errors.As(err, &limited) {
		return 429, "publish_limited", fmt.Sprintf("This account reached its limit of %d public actions an hour through agents and API clients. Try again later.", limited.limit), nil
	}
	var invalid *accounts.ValidationError
	switch {
	case errors.Is(err, reminders.ErrNotSaved):
		return 409, "event_not_saved", "Save this event before setting a reminder.", nil
	case errors.Is(err, reminders.ErrNotFound):
		return 404, "reminder_not_found", "This reminder could not be found.", nil
	case errors.Is(err, reminders.ErrUnavailable):
		return 503, "reminders_unavailable", "Email reminders are not available on this server. Your saves are unchanged.", nil
	case errors.As(err, &invalid):
		return 400, "invalid_input", invalid.Error(), map[string]string{invalid.Field: invalid.Message}
	case errors.Is(err, accounts.ErrUnauthenticated):
		return 401, "unauthenticated", "Sign in to continue.", nil
	case errors.Is(err, errCSRF):
		return 403, "csrf_failed", "Refresh this page and try again.", nil
	case errors.Is(err, errTokenReadOnly):
		return 403, "insufficient_scope", "This API token can only read. Create a token that allows private changes in Security & Apps.", nil
	case errors.Is(err, errTokenPublic):
		return 403, "token_cannot_publish", "This API token can't act publicly. Create a token that allows posting as you in Security & Apps, or draft text with /api/v1/me/drafts for the person to publish.", nil
	case errors.Is(err, errBrowserOnly):
		return 403, "browser_session_required", "Only the person can do this on the Ticketopia website: changing the profile, editing or removing posts, withdrawing their own recommendation, and moderation.", nil
	case errors.Is(err, recommendations.ErrPersonal):
		return 409, "recommendation_is_personal", "The person wrote this recommendation themselves, so only they can change or withdraw it, on the website.", nil
	case errors.Is(err, accounts.ErrFlow):
		return 400, "invalid_sign_in", "Sign-in expired or could not be verified. Please start again.", nil
	case errors.Is(err, accounts.ErrNotFound):
		return 404, "account_not_found", "This profile could not be found.", nil
	case errors.Is(err, follows.ErrNotFound):
		return 404, "follow_not_found", "This artist, venue or follow couldn't be found. Search again or return to your follows.", nil
	case errors.Is(err, follows.ErrUnavailable):
		return 503, "follows_unavailable", "Your follows couldn't load or change. Please try again shortly.", nil
	case errors.Is(err, picks.ErrNotFound):
		return 404, "pick_not_found", "This pick isn't available. Once someone reacts to a pick, only they and its sender can open it.", nil
	case errors.Is(err, picks.ErrClosed):
		return 410, "pick_closed", "This pick link is closed: its sender withdrew it, it expired after 30 days, or it was hidden before anyone reacted.", nil
	case errors.Is(err, picks.ErrDailyLimit):
		return 429, "pick_limit", "You've sent 10 picks in the last 24 hours. Try again later.", nil
	case errors.Is(err, picks.ErrOpenLimit):
		return 429, "pick_limit", "You have 5 picks waiting for a reaction. Withdraw one, or wait until someone reacts.", nil
	case errors.Is(err, picks.ErrPickedBack):
		return 409, "already_picked_back", "You already sent a pick back for this pick.", nil
	case errors.Is(err, picks.ErrUnavailable):
		return 503, "picks_unavailable", "Picks couldn't load or change. Please try again shortly.", nil
	case errors.Is(err, passport.ErrTargetNotFound):
		return 404, "discovery_target_not_found", "This venue or genre has no stored listing yet. Choose one from an event, your passport or its suggestions.", nil
	case errors.Is(err, passport.ErrUnavailable):
		return 503, "passport_unavailable", "Your passport couldn't load or change. Please try again shortly; your saves, interests and follows are unchanged.", nil
	case errors.Is(err, radar.ErrChanged):
		return 409, "radar_changed", "Your radar changed while you were browsing. Refresh Radar to see the current matches.", nil
	case errors.Is(err, radar.ErrUnavailable):
		return 503, "radar_unavailable", "Your radar couldn't load. Please try again shortly; your preferences and follows are unchanged.", nil
	case errors.Is(err, discovery.ErrNotFound), errors.Is(err, saved.ErrNotFound), errors.Is(err, interests.ErrNotFound), errors.Is(err, recommendations.ErrNotFound):
		return 404, "event_not_found", "This event could not be found. Return to discovery and try another event.", nil
	case errors.Is(err, saved.ErrUnavailable):
		return 503, "saved_events_unavailable", "We couldn't load or change your saved events. Please try again shortly.", nil
	case errors.Is(err, interests.ErrUnavailable):
		return 503, "event_interests_unavailable", "We couldn't load or change event interest. Please try again shortly.", nil
	case errors.Is(err, drafts.ErrNotFound), errors.Is(err, recommendations.ErrDraftGone), errors.Is(err, discussions.ErrDraftGone):
		return 404, "draft_not_found", "This draft was already published, discarded or expired.", nil
	case errors.Is(err, drafts.ErrLimit):
		return 409, "draft_limit", "There are already 20 drafts waiting for review. Publish or discard some first.", nil
	case errors.Is(err, drafts.ErrUnavailable):
		return 503, "drafts_unavailable", "Drafts couldn't load or change. Please try again shortly.", nil
	case errors.Is(err, recommendations.ErrChanged):
		return 409, "recommendation_changed", "Your recommendation for this event changed after you reviewed it. Review it again before publishing.", nil
	case errors.Is(err, recommendations.ErrUnavailable):
		return 503, "event_recommendations_unavailable", "We couldn't load or change recommendations. Please try again shortly.", nil
	case errors.Is(err, discussionfollows.ErrNotificationNotFound):
		return 404, "notification_not_found", "This notification couldn't be found.", nil
	case errors.Is(err, discussions.ErrNotFound), errors.Is(err, drafts.ErrParentNotFound):
		return 404, "post_not_found", "This contribution couldn't be found or changed.", nil
	case errors.Is(err, discussions.ErrConflict):
		return 409, "idempotency_conflict", "This retry key was used for a different contribution. Use a new key for a new post.", nil
	case errors.Is(err, discussions.ErrUnavailable), errors.Is(err, discussionfollows.ErrUnavailable):
		return 503, "discussions_unavailable", "Discussions couldn't load or change. Please try again shortly.", nil
	case errors.Is(err, eventactivity.ErrUnavailable), errors.Is(err, useractivity.ErrUnavailable):
		return 503, "community_activity_unavailable", "Community activity couldn't load. Please try again shortly.", nil
	case errors.Is(err, moderation.ErrForbidden):
		return 403, "moderator_access_required", "Moderator access is required. Another moderator must handle cases about your own contributions; check your moderation outcomes instead.", nil
	case errors.Is(err, moderation.ErrNotFound):
		return 404, "moderation_record_not_found", "This report or contribution couldn't be found or changed.", nil
	case errors.Is(err, moderation.ErrConflict):
		return 409, "review_changed", "This review or contribution changed. Reload and review the current context before trying again.", nil
	case errors.Is(err, moderation.ErrUnavailable):
		return 503, "moderation_unavailable", "Reports and moderation couldn't load or change. Please try again shortly.", nil
	case errors.Is(err, accounts.ErrLimited):
		return 429, "rate_limited", "Too many attempts. Try again in ten minutes.", nil
	case errors.Is(err, accounts.ErrCredentialLimit):
		return 409, "credential_limit", "Revoke an existing API token before creating another.", nil
	case errors.Is(err, errDisabled):
		return 503, "accounts_disabled", "Accounts are not enabled on this server. Discovery is still available.", nil
	default:
		return 503, "accounts_unavailable", "We couldn't complete this account request. Please try again shortly.", nil
	}
}
func accountProblem(c echo.Context, err error) error {
	privateAccountResponse(c)
	// A public action that failed published nothing: return its allowance.
	if refund, ok := c.Get(publishRefundKey).(func()); ok {
		c.Set(publishRefundKey, nil)
		refund()
	}
	status, code, detail, fields := accountError(err)
	if status == 429 {
		retry := "600"
		var limited errPublishLimited
		if errors.As(err, &limited) {
			retry = strconv.Itoa(limited.retryAfter())
		}
		c.Response().Header().Set("Retry-After", retry)
	}
	if status == 401 {
		c.Response().Header().Set("WWW-Authenticate", `Bearer realm="ticketopia"`)
	}
	c.Response().Header().Set("Content-Type", "application/problem+json")
	return c.JSON(status, struct {
		Type   string            `json:"type"`
		Title  string            `json:"title"`
		Status int               `json:"status"`
		Code   string            `json:"code"`
		Detail string            `json:"detail"`
		Fields map[string]string `json:"fields,omitempty"`
	}{"about:blank", http.StatusText(status), status, code, detail, fields})
}
func (a *api) accountPageError(c echo.Context, err error) error {
	privateAccountResponse(c)
	status, _, detail, _ := accountError(err)
	if status == 429 {
		c.Response().Header().Set("Retry-After", "600")
	}
	return render(c, status, account.Failure(detail))
}

func (a *api) eventTaskError(c echo.Context, err error, returnURL string) error {
	privateAccountResponse(c)
	status, _, detail, _ := accountError(err)
	if status == http.StatusTooManyRequests {
		c.Response().Header().Set("Retry-After", "600")
	}
	target := safeRecommendationReturn(returnURL)
	if target == "/me" {
		target = "/"
	}
	if errors.Is(err, accounts.ErrUnauthenticated) {
		if id, idErr := savedEventID(c); idErr == nil {
			target = home.EventSignInReturn(id, target)
		}
	}
	return render(c, status, account.EventTaskFailure(detail, target, a.enabled() && errors.Is(err, accounts.ErrUnauthenticated)))
}
func decodeAccountJSON(c echo.Context, target any) error {
	media, _, err := mime.ParseMediaType(c.Request().Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return &accounts.ValidationError{Field: "body", Message: "send application/json"}
	}
	reader := http.MaxBytesReader(c.Response(), c.Request().Body, 16384)
	data, err := io.ReadAll(reader)
	if err != nil {
		return &accounts.ValidationError{Field: "body", Message: "use a JSON body no larger than 16 KiB"}
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil || object == nil {
		return &accounts.ValidationError{Field: "body", Message: "send a JSON object"}
	}
	for key, value := range object {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return &accounts.ValidationError{Field: key, Message: "null is not a supported value"}
		}
	}
	keys := make(map[string]bool)
	unique := json.NewDecoder(bytes.NewReader(data))
	_, _ = unique.Token()
	for unique.More() {
		key, _ := unique.Token()
		name, _ := key.(string)
		if keys[name] {
			return &accounts.ValidationError{Field: name, Message: "use each field only once"}
		}
		keys[name] = true
		var value json.RawMessage
		if err := unique.Decode(&value); err != nil {
			return &accounts.ValidationError{Field: "body", Message: "send a JSON object"}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil {
		return &accounts.ValidationError{Field: "body", Message: "use only supported fields and value types"}
	}
	return nil
}

type ownProfile struct {
	ActivityFirstName  *string `json:"activity_first_name"`
	ID                 string  `json:"id"`
	DisplayName        string  `json:"display_name"`
	Bio                string  `json:"bio"`
	InterestVisibility string  `json:"interest_visibility"`
}

func profileOf(a accounts.Account) ownProfile {
	return ownProfile{a.ActivityFirstName, a.ID, a.DisplayName, a.Bio, a.InterestVisibility}
}
func (a *api) meHandler(c echo.Context) error {
	p, err := a.requireAPI(c, false, false)
	if err != nil {
		return accountProblem(c, err)
	}
	csrf := ""
	if p.Credential.Kind == "session" {
		csrf = p.CSRF
	}
	return c.JSON(200, struct {
		Item accounts.Account `json:"item"`
		CSRF string           `json:"csrf_token,omitempty"`
	}{p.Account, csrf})
}
func (a *api) profileHandler(c echo.Context) error {
	p, err := a.requireAPI(c, false, false)
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, profileOf(p.Account))
}
func (a *api) preferencesHandler(c echo.Context) error {
	p, err := a.requireAPI(c, false, false)
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, p.Account.Preferences)
}
func (a *api) patchProfileHandler(c echo.Context) error {
	p, err := a.requireAPI(c, true, false)
	if err == nil {
		// The profile is the person's own words.
		err = checkBrowser(p)
	}
	if err != nil {
		return accountProblem(c, err)
	}
	var patch accounts.ProfilePatch
	if err = decodeAccountJSON(c, &patch); err != nil {
		return accountProblem(c, err)
	}
	updated, err := a.accounts.UpdateProfile(c.Request().Context(), p.Account.ID, patch)
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, profileOf(updated))
}
func (a *api) patchPreferencesHandler(c echo.Context) error {
	p, err := a.requireAPI(c, true, false)
	if err != nil {
		return accountProblem(c, err)
	}
	var patch accounts.PreferencesPatch
	if err = decodeAccountJSON(c, &patch); err != nil {
		return accountProblem(c, err)
	}
	updated, err := a.accounts.UpdatePreferences(c.Request().Context(), p.Account.ID, patch)
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, updated.Preferences)
}
func (a *api) publicProfileHandler(c echo.Context) error {
	privateAccountResponse(c)
	if !a.enabled() {
		return accountProblem(c, errDisabled)
	}
	if len(c.QueryParams()) > 0 {
		return accountProblem(c, &accounts.ValidationError{Field: "query", Message: "this route does not accept query parameters"})
	}
	p, err := a.accounts.Public(c.Request().Context(), c.Param("user_id"))
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, p)
}
func (a *api) tokensHandler(c echo.Context) error {
	p, err := a.requireAPI(c, false, true)
	if err != nil {
		return accountProblem(c, err)
	}
	items, err := a.accounts.Tokens(c.Request().Context(), p.Account.ID)
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, struct {
		Items []accounts.Credential `json:"items"`
	}{items})
}
func (a *api) createTokenHandler(c echo.Context) error {
	p, err := a.requireAPI(c, true, true)
	if err != nil {
		return accountProblem(c, err)
	}
	if err = a.accounts.Allow(c.Request().Context(), "tokens", p.Account.ID); err != nil {
		return accountProblem(c, err)
	}
	var body struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if err = decodeAccountJSON(c, &body); err != nil {
		return accountProblem(c, err)
	}
	item, raw, err := a.accounts.CreateToken(c.Request().Context(), p.Account.ID, body.Name, body.Scopes)
	if err != nil {
		return accountProblem(c, err)
	}
	c.Response().Header().Set("Location", "/api/v1/me/tokens/"+item.ID)
	return c.JSON(201, struct {
		Item  accounts.Credential `json:"item"`
		Token string              `json:"token"`
	}{item, raw})
}
func (a *api) revokeTokenHandler(c echo.Context) error {
	p, err := a.requireAPI(c, true, true)
	if err != nil {
		return accountProblem(c, err)
	}
	// Credentials are owner-scoped; another account's ID is an idempotent no-op.
	if err = a.accounts.Revoke(c.Request().Context(), p.Account.ID, c.Param("credential_id")); err != nil {
		return accountProblem(c, err)
	}
	return c.NoContent(204)
}
func (a *api) deleteSessionHandler(c echo.Context) error {
	// Any token may revoke itself, including a read-only one.
	p, err := a.requireAPI(c, false, false)
	if err == nil && p.Credential.Kind != "api" {
		err = a.checkWrite(c, p)
	}
	if err != nil {
		return accountProblem(c, err)
	}
	if err = a.accounts.Revoke(c.Request().Context(), p.Account.ID, p.Credential.ID); err != nil {
		return accountProblem(c, err)
	}
	if p.Credential.Kind == "session" {
		a.cookie(c, "session", "", 0)
	}
	return c.NoContent(204)
}
func (a *api) accountPage(section string) echo.HandlerFunc {
	return func(c echo.Context) error {
		privateAccountResponse(c)
		if !a.enabled() {
			return render(c, 200, home.Destination(account.Page{Section: section}.Active(), account.SectionTitle(section)))
		}
		p, err := a.principal(c, true)
		if errors.Is(err, accounts.ErrUnauthenticated) {
			return c.Redirect(303, "/auth/sign-in?return_to="+url.QueryEscape(c.Request().URL.RequestURI()))
		}
		if err != nil {
			return a.accountPageError(c, err)
		}
		notice, area := savedNotice(c.QueryParam("saved"))
		token := ""
		if section == "security" {
			if token, err = a.peekNewToken(c, p.Account.ID); err != nil {
				return a.accountPageError(c, err)
			}
		}
		return a.renderAccount(c, 200, p, section, "", notice, token, accountView{NoticeFor: area})
	}
}

// accountView carries optional presentation state into renderAccount.
type accountView struct {
	// NoticeFor places the notice beside the section it confirms.
	NoticeFor string
	// TokenFormOpen keeps the token form open, with TokenName, after a failed creation.
	TokenFormOpen bool
	TokenName     string
	TokenWrite    bool
	TokenPublish  bool
	// Live is an unsaved live-activity filter draft to show on Preferences.
	Live *liveFilterDraft
}

// savedNotice confirms a completed form after Post/Redirect/Get, naming the
// section it belongs to when it isn't the whole page.
func savedNotice(saved string) (notice, area string) {
	switch saved {
	case "profile":
		return "Your profile was saved.", ""
	case "privacy":
		return "Your privacy settings were saved.", ""
	case "preferences":
		return "Your private preferences were saved.", ""
	case "categories":
		return "Your category preferences were saved.", "categories"
	case "token":
		return "API token revoked.", "tokens"
	case "connection":
		return "App disconnected. It can no longer use your account.", "connections"
	case "live":
		return "Your live activity settings were saved.", "live"
	}
	return "", ""
}

func (a *api) renderAccount(c echo.Context, status int, p accounts.Principal, section, message, notice, token string, views ...accountView) error {
	view := accountView{}
	if len(views) > 0 {
		view = views[0]
	}
	ctx := c.Request().Context()
	page := account.Page{Account: p.Account, CSRF: p.CSRF, Section: section, Error: message, Notice: notice, NoticeFor: view.NoticeFor, NewToken: token, TokenFormOpen: view.TokenFormOpen, TokenName: view.TokenName, TokenWrite: view.TokenWrite, TokenPublish: view.TokenPublish}
	page.Navigation = a.accountNavigation(c, p.Account.ID)
	switch section {
	case "profile":
		page.Activity, page.ActivityUnavailable = a.ownPublicActivity(c, p.Account.ID)
	case "preferences":
		if pref, err := a.accounts.LivePreferences(ctx, p.Account.ID); err == nil {
			page.LivePreferences = &pref
			if view.Live != nil {
				page.LivePreferences = &view.Live.preferences
				page.LiveEditor = view.Live.editor
			} else {
				page.LiveEditor = a.liveEditor(c, pref.Filters, true)
			}
		}
		page.CategoriesUnavailable = true
		if a.events != nil {
			catalog, err := a.optionalCategories(ctx)
			page.Categories = catalog.Items
			page.CategoriesUnavailable = err != nil
		}
	case "security":
		var err error
		if page.Tokens, err = a.accounts.Tokens(ctx, p.Account.ID); err != nil {
			return a.accountPageError(c, err)
		}
		if a.oauthEnabled() {
			page.ConnectionsEnabled = true
			if page.Connections, err = a.oauth.Grants(ctx, p.Account.ID); err != nil {
				return a.accountPageError(c, err)
			}
		}
	case "interests":
		values, queryErr := url.ParseQuery(c.Request().URL.RawQuery)
		values.Del("saved")
		page.EventInterests.ReturnURL = c.Request().URL.RequestURI()
		var err error = interests.ErrUnavailable
		stage := values.Get("stage")
		if queryErr != nil {
			err = &accounts.ValidationError{Field: "query", Message: "use valid interest collection filters"}
		} else if values.Has("stage") && (len(values["stage"]) != 1 || interests.Stage(stage) != nil) {
			err = &accounts.ValidationError{Field: "stage", Message: "choose Interested, Going, or Went"}
		} else {
			values.Del("stage")
			page.EventInterests.Stage = stage
			if a.interests != nil {
				page.EventInterests.List, err = a.interests.OwnByStage(ctx, p.Account.ID, stage, values)
			}
		}
		if err != nil {
			var validation *accounts.ValidationError
			page.EventInterests.InvalidQuery = errors.As(err, &validation)
			if status < 400 {
				status, _, page.EventInterests.Error, _ = accountError(err)
			} else {
				_, _, page.EventInterests.Error, _ = accountError(err)
			}
		}
		ids := []string{}
		for _, item := range page.EventInterests.List.Items {
			ids = append(ids, item.Event.ID)
		}
		page.EventInterests.Saves = a.saveView(c, ids)
		page.EventInterests.Interests = a.interestView(c, ids)
		page.EventInterests.Interests.ShowCollectionStages = page.EventInterests.Stage == ""
	}
	if token != "" {
		a.newTokenCookie(c, "") // Shown now; a refresh must not show it again.
	}
	return render(c, status, account.Settings(page))
}

// ownPublicActivity reads the owner's newest public actions for their profile.
// It reports unavailable rather than failing the page: the profile form must
// stay usable when public activity can't be read.
func (a *api) ownPublicActivity(c echo.Context, owner string) ([]account.PublicActivity, bool) {
	limit := url.Values{"limit": {strconv.Itoa(account.ProfileActivityLimit)}}
	var interested []interests.Item
	var recommended []recommendations.Item
	if a.interests != nil {
		list, err := a.interests.List(c.Request().Context(), owner, true, limit)
		if err != nil {
			return nil, true
		}
		interested = list.Items
	}
	if a.recommendations != nil {
		list, err := a.recommendations.Public(c.Request().Context(), owner, limit)
		if err != nil {
			return nil, true
		}
		recommended = list.Items
	}
	return account.RecentActivity(interested, recommended), false
}
func parseAccountForm(c echo.Context, allowed ...string) error {
	return parseBoundedAccountForm(c, 16384, allowed...)
}
func parseBoundedAccountForm(c echo.Context, maxBytes int64, allowed ...string) error {
	// Form values (including CSRF) must come from the bounded POST body, never
	// a query string that can leak into navigation history or access logs.
	if len(c.QueryParams()) > 0 {
		return &accounts.ValidationError{Field: "query", Message: "submit form fields in the request body"}
	}
	media, _, err := mime.ParseMediaType(c.Request().Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" {
		return &accounts.ValidationError{Field: "body", Message: "submit an ordinary form"}
	}
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, maxBytes)
	if err = c.Request().ParseForm(); err != nil {
		message := "use a form no larger than 16 KiB"
		if maxBytes > 16384 {
			message = "use a form no larger than 64 KiB"
		}
		return &accounts.ValidationError{Field: "body", Message: message}
	}
	for key, values := range c.Request().PostForm {
		if key == "csrf_token" {
			if len(values) != 1 {
				return errCSRF
			}
			continue
		}
		found := false
		for _, v := range allowed {
			if key == v {
				found = true
			}
		}
		if !found || (key != "category_ids" && key != "live_category_ids" && key != "live_artist_ids" && key != "live_venue_ids" && key != "live_connection_sources" && len(values) != 1) {
			return &accounts.ValidationError{Field: key, Message: "unsupported or repeated form field"}
		}
	}
	return nil
}

// updateAccountPage saves one account form: "profile" (name and bio),
// "privacy" (interest default and live activity name) or "preferences"
// (location and notifications, or categories when section=categories).
func (a *api) updateAccountPage(form string) echo.HandlerFunc {
	allowed := map[string][]string{
		"profile":     {"display_name", "bio"},
		"privacy":     {"interest_visibility", "activity_first_name"},
		"preferences": {"city", "country", "timezone", "category_ids", "email_reminders", "notifications_paused", "section"},
	}[form]
	return func(c echo.Context) error {
		privateAccountResponse(c)
		if err := parseAccountForm(c, allowed...); err != nil {
			return a.accountPageError(c, err)
		}
		p, err := a.principal(c, true)
		if err != nil {
			return a.accountPageError(c, err)
		}
		if err = a.checkWrite(c, p); err != nil {
			return a.accountPageError(c, err)
		}
		section, destination, view := form, "/me?saved=profile", accountView{}
		switch form {
		case "profile":
			name, bio := c.FormValue("display_name"), c.FormValue("bio")
			_, err = a.accounts.UpdateProfile(c.Request().Context(), p.Account.ID, accounts.ProfilePatch{DisplayName: &name, Bio: &bio})
			p.Account.DisplayName, p.Account.Bio = name, bio
		case "privacy":
			destination = "/me/privacy?saved=privacy"
			visibility, firstName := c.FormValue("interest_visibility"), c.FormValue("activity_first_name")
			_, err = a.accounts.UpdateProfile(c.Request().Context(), p.Account.ID, accounts.ProfilePatch{InterestVisibility: &visibility, ActivityFirstName: &firstName})
			p.Account.InterestVisibility, p.Account.ActivityFirstName = visibility, &firstName
		default:
			destination = "/me/preferences?saved=preferences"
			var patch accounts.PreferencesPatch
			if c.FormValue("section") == "categories" {
				destination, view.NoticeFor = "/me/preferences?saved=categories#categories", "categories"
				ids := c.Request().PostForm["category_ids"]
				if ids == nil {
					ids = []string{}
				}
				patch.CategoryIDs = &ids
				p.Account.Preferences.CategoryIDs = ids
			} else {
				city, country, zone := c.FormValue("city"), c.FormValue("country"), c.FormValue("timezone")
				email, paused := c.FormValue("email_reminders") == "on", c.FormValue("notifications_paused") == "on"
				// Digest delivery is unavailable. HTML never patches its stored choice,
				// including validation rerenders; the JSON contract remains unchanged.
				patch = accounts.PreferencesPatch{City: &city, Country: &country, Timezone: &zone, EmailReminders: &email, NotificationsPaused: &paused}
				p.Account.Preferences.City, p.Account.Preferences.Country, p.Account.Preferences.Timezone = city, country, zone
				p.Account.Preferences.EmailReminders, p.Account.Preferences.NotificationsPaused = email, paused
			}
			_, err = a.accounts.UpdatePreferences(c.Request().Context(), p.Account.ID, patch)
		}
		if err != nil {
			status, _, message, _ := accountError(err)
			return a.renderAccount(c, status, p, section, message, "", "", view)
		}
		return c.Redirect(303, destination)
	}
}
func (a *api) logoutPage(all bool) echo.HandlerFunc {
	return func(c echo.Context) error {
		privateAccountResponse(c)
		if err := parseAccountForm(c); err != nil {
			return a.accountPageError(c, err)
		}
		p, err := a.principal(c, true)
		if err != nil {
			return a.accountPageError(c, err)
		}
		if err = a.checkWrite(c, p); err != nil {
			return a.accountPageError(c, err)
		}
		if all {
			// Disconnect agents first: if that fails, the session still works to retry.
			if a.oauthEnabled() {
				err = a.oauth.RevokeAll(c.Request().Context(), p.Account.ID)
			}
			if err == nil {
				err = a.accounts.RevokeAll(c.Request().Context(), p.Account.ID)
			}
		} else {
			err = a.accounts.Revoke(c.Request().Context(), p.Account.ID, p.Credential.ID)
		}
		if err != nil {
			return a.accountPageError(c, err)
		}
		a.cookie(c, "session", "", 0)
		return c.Redirect(303, "/")
	}
}
func (a *api) createTokenPage(c echo.Context) error {
	privateAccountResponse(c)
	if err := parseAccountForm(c, "name", "write", "publish"); err != nil {
		return a.accountPageError(c, err)
	}
	p, err := a.principal(c, true)
	if err != nil {
		return a.accountPageError(c, err)
	}
	if err = a.checkWrite(c, p); err != nil {
		return a.accountPageError(c, err)
	}
	if err = a.accounts.Allow(c.Request().Context(), "tokens", p.Account.ID); err != nil {
		return a.accountPageError(c, err)
	}
	scopes := []string{accounts.ScopeRead}
	if c.FormValue("write") == "on" {
		scopes = append(scopes, accounts.ScopeWrite)
	}
	if c.FormValue("publish") == "on" {
		scopes = append(scopes, accounts.ScopePublish)
	}
	_, raw, err := a.accounts.CreateToken(c.Request().Context(), p.Account.ID, c.FormValue("name"), scopes)
	if err != nil {
		status, _, message, _ := accountError(err)
		return a.renderAccount(c, status, p, "security", message, "", "", accountView{TokenFormOpen: true, TokenName: c.FormValue("name"), TokenWrite: c.FormValue("write") == "on", TokenPublish: c.FormValue("publish") == "on"})
	}
	// Post/Redirect/Get: refreshing the result must not create another token.
	// The secret travels once in a short-lived cookie, never in the URL.
	a.newTokenCookie(c, raw)
	return c.Redirect(303, "/me/security#api-access")
}
func (a *api) revokeTokenPage(c echo.Context) error {
	privateAccountResponse(c)
	if err := parseAccountForm(c); err != nil {
		return a.accountPageError(c, err)
	}
	p, err := a.principal(c, true)
	if err != nil {
		return a.accountPageError(c, err)
	}
	if err = a.checkWrite(c, p); err != nil {
		return a.accountPageError(c, err)
	}
	if err = a.accounts.Revoke(c.Request().Context(), p.Account.ID, c.Param("credential_id")); err != nil {
		return a.accountPageError(c, err)
	}
	return c.Redirect(303, "/me/security?saved=token#api-access")
}
func (a *api) publicProfilePage(c echo.Context) error {
	privateAccountResponse(c)
	if !a.enabled() {
		return a.accountPageError(c, errDisabled)
	}
	p, err := a.accounts.Public(c.Request().Context(), c.Param("user_id"))
	if err != nil {
		return a.accountPageError(c, err)
	}
	list := interests.List{Items: []interests.Item{}}
	values := c.QueryParams()
	recommendationValues := url.Values{}
	if raw, ok := values["recommendation_cursor"]; ok {
		recommendationValues["cursor"] = raw
		values.Del("recommendation_cursor")
	}
	if raw, ok := values["limit"]; ok {
		recommendationValues["limit"] = raw
	}
	recommended := recommendations.List{Items: []recommendations.Item{}}
	recommendationError := ""
	if a.recommendations != nil {
		recommended, err = a.recommendations.Public(c.Request().Context(), p.ID, recommendationValues)
		if err != nil {
			return a.accountPageError(c, err)
		}
	} else {
		recommendationError = "Public recommendations are unavailable on this server."
	}
	message := ""
	if a.interests != nil {
		list, err = a.interests.List(c.Request().Context(), p.ID, true, values)
		if err != nil {
			return a.accountPageError(c, err)
		}
	} else {
		message = "Public event interest is unavailable on this server."
	}
	return render(c, 200, account.Public(p, list, c.Request().URL.RequestURI(), message, recommended, recommendationError))
}
