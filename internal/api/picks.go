package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/moderation"
	"github.com/sonastea/ticketopia/internal/picks"
	"github.com/sonastea/ticketopia/internal/saved"
	"github.com/sonastea/ticketopia/views/home"
)

// WithPicks serves pick swaps. They need accounts, and saving for "Saved it";
// links use AUTH_BASE_URL.
func WithPicks(repository picks.Repository) Option {
	return func(a *api) {
		a.picks = picks.New(repository, interestDetails{a}, pickSaver{a}, func() string { return a.authConfig.BaseURL }).WithClock(func() time.Time { return a.clock() })
	}
}

// pickSaver saves through the saved-events service, resolved per call so
// option order doesn't matter.
type pickSaver struct{ a *api }

func (s pickSaver) Save(ctx context.Context, owner, id string) (saved.Item, bool, error) {
	if s.a.saved == nil {
		return saved.Item{}, false, picks.ErrUnavailable
	}
	return s.a.saved.Save(ctx, owner, id)
}

func (a *api) picksEnabled() bool { return a.enabled() && a.picks != nil }

func (a *api) pickRoutes(e *echo.Echo) {
	e.GET("/api/v1/me/picks", a.picksHandler)
	e.POST("/api/v1/me/picks", a.createPickHandler)
	e.GET("/api/v1/me/picks/:pick_id", a.pickHandler)
	e.DELETE("/api/v1/me/picks/:pick_id", a.withdrawPickHandler)
	e.PUT("/api/v1/me/picks/:pick_id/reaction", a.reactPickHandler)
	e.GET("/api/v1/pick-links/:token", a.pickLinkHandler)
	e.GET("/p/:token", a.pickLinkPage)
	e.POST("/p/:token", a.pickLinkPage)
	e.GET("/me/picks", a.picksPage)
	e.GET("/me/picks/new", a.newPickPage)
	e.POST("/me/picks", a.createPickPage)
	e.GET("/me/picks/:pick_id", a.pickThreadPage)
	e.POST("/me/picks/:pick_id", a.pickThreadPage)
}

// pickPrincipal authenticates an owner-only picks request; writes need write
// access and reject query strings.
func (a *api) pickPrincipal(c echo.Context, write bool) (accounts.Principal, error) {
	p, err := a.principal(c, false)
	if err != nil {
		return p, err
	}
	if a.picks == nil {
		return p, picks.ErrUnavailable
	}
	if write {
		if len(c.QueryParams()) != 0 {
			return p, &accounts.ValidationError{Field: "query", Message: "this route does not accept query parameters"}
		}
		err = a.checkWrite(c, p)
	}
	return p, err
}

func (a *api) picksHandler(c echo.Context) error {
	p, err := a.pickPrincipal(c, false)
	if err != nil {
		return accountProblem(c, err)
	}
	list, err := a.picks.List(c.Request().Context(), p.Account.ID, c.QueryParams())
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, list)
}

func (a *api) createPickHandler(c echo.Context) error {
	p, err := a.pickPrincipal(c, true)
	if err != nil {
		return accountProblem(c, err)
	}
	var body struct {
		EventID string `json:"event_id"`
		Reason  string `json:"reason"`
		ReplyTo string `json:"reply_to"`
	}
	if err := decodeAccountJSON(c, &body); err != nil {
		return accountProblem(c, err)
	}
	created, err := a.picks.Create(c.Request().Context(), p.Account.ID, body.EventID, body.Reason, body.ReplyTo)
	if err != nil {
		return accountProblem(c, err)
	}
	c.Response().Header().Set("Location", "/api/v1/me/picks/"+created.Pick.ID)
	return c.JSON(201, created)
}

func (a *api) pickHandler(c echo.Context) error {
	p, err := a.pickPrincipal(c, false)
	if err == nil && len(c.QueryParams()) != 0 {
		err = &accounts.ValidationError{Field: "query", Message: "this route does not accept query parameters"}
	}
	if err != nil {
		return accountProblem(c, err)
	}
	t, err := a.picks.Get(c.Request().Context(), p.Account.ID, c.Param("pick_id"))
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, t)
}

func (a *api) withdrawPickHandler(c echo.Context) error {
	p, err := a.pickPrincipal(c, true)
	if err != nil {
		return accountProblem(c, err)
	}
	data, err := io.ReadAll(http.MaxBytesReader(c.Response(), c.Request().Body, 1))
	if err != nil || len(data) != 0 {
		return accountProblem(c, &accounts.ValidationError{Field: "body", Message: "send an empty request body"})
	}
	if err := a.picks.Withdraw(c.Request().Context(), p.Account.ID, c.Param("pick_id")); err != nil {
		return accountProblem(c, err)
	}
	return c.NoContent(204)
}

func (a *api) reactPickHandler(c echo.Context) error {
	p, err := a.pickPrincipal(c, true)
	if err != nil {
		return accountProblem(c, err)
	}
	var body struct {
		Reaction string `json:"reaction"`
		Link     string `json:"link"`
	}
	if err := decodeAccountJSON(c, &body); err != nil {
		return accountProblem(c, err)
	}
	pick, err := a.picks.React(c.Request().Context(), p.Account.ID, c.Param("pick_id"), body.Link, body.Reaction)
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, pick)
}

func (a *api) pickLinkHandler(c echo.Context) error {
	p, err := a.pickPrincipal(c, false)
	if err == nil && len(c.QueryParams()) != 0 {
		err = &accounts.ValidationError{Field: "query", Message: "this route does not accept query parameters"}
	}
	if err != nil {
		return accountProblem(c, err)
	}
	pick, err := a.picks.Open(c.Request().Context(), p.Account.ID, c.Param("token"))
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, pick)
}

// pickReportHandler reports a pick's reason, as its recipient or with its
// unclaimed link. Reporting is private and never publishes anything.
func (a *api) pickReportHandler(c echo.Context) error {
	p, err := a.moderationWriter(c)
	if err != nil {
		return accountProblem(c, err)
	}
	var body struct {
		Reason  string `json:"reason"`
		Context string `json:"context"`
		Link    string `json:"link"`
	}
	if err = decodeAccountJSON(c, &body); err != nil {
		return accountProblem(c, err)
	}
	r, created, err := a.reportPick(c.Request().Context(), p.Account.ID, c.Param("pick_id"), body.Link, body.Reason, body.Context)
	if err != nil {
		return accountProblem(c, err)
	}
	status := 200
	if created {
		status = 201
	}
	c.Response().Header().Set("Location", "/api/v1/me/reports")
	return c.JSON(status, r)
}

// reportPick is the one path every pick report takes: rate-limited like post
// reports, with an optional link proving the reporter holds it.
func (a *api) reportPick(ctx context.Context, who, pick, link, reason, text string) (moderation.Report, bool, error) {
	var hash []byte
	if link != "" {
		token, err := picks.Token(link)
		if err != nil {
			return moderation.Report{}, false, err
		}
		hash = picks.Hash(token)
	}
	if err := a.accounts.Allow(ctx, "moderation-report", who); err != nil {
		return moderation.Report{}, false, err
	}
	return a.moderation.ReportPick(ctx, who, pick, hash, reason, text)
}

func (a *api) moderationPickCaseHandler(c echo.Context) error {
	p, err := a.moderationPrincipal(c, true, false)
	if err != nil {
		return accountProblem(c, err)
	}
	v, err := a.moderation.PickCase(c.Request().Context(), p.Account.ID, c.Param("pick_id"), c.QueryParams())
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, v)
}

func (a *api) moderationPickDecisionHandler(c echo.Context) error {
	p, err := a.moderationWriter(c)
	if err == nil {
		err = checkBrowser(p)
	}
	if err != nil {
		return accountProblem(c, err)
	}
	if err = a.moderation.RequireModerator(c.Request().Context(), p.Account.ID); err != nil {
		return accountProblem(c, err)
	}
	var input moderation.Review
	if err = decodeAccountJSON(c, &input); err != nil {
		return accountProblem(c, err)
	}
	o, err := a.moderation.DecidePick(c.Request().Context(), p.Account.ID, c.Param("pick_id"), input)
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(201, o)
}

// Web pages. Every form is a plain POST that works without JavaScript.

func (a *api) pickPageError(c echo.Context, err error, returnTo string) error {
	if errors.Is(err, accounts.ErrUnauthenticated) && c.Request().Method == "GET" {
		return c.Redirect(303, "/auth/sign-in?return_to="+url.QueryEscape(returnTo))
	}
	if errors.Is(err, accounts.ErrUnauthenticated) {
		status, _, message, _ := accountError(err)
		return render(c, status, home.PickFailure(message, returnTo))
	}
	return a.accountPageError(c, err)
}

// pickLinkPage opens a pick from its link and handles its react and report
// forms. A signed-out visitor signs in first and comes back to the link.
func (a *api) pickLinkPage(c echo.Context) error {
	privateAccountResponse(c)
	token, err := picks.Token(c.Param("token"))
	if err != nil {
		return render(c, 404, home.PickLink(home.PickPage{Missing: true}))
	}
	path := picks.LinkPath(token)
	write := c.Request().Method == "POST"
	if write {
		if err := parseBoundedAccountForm(c, 32768, "action", "reaction", "reason", "context"); err != nil {
			return a.pickPageError(c, err, path)
		}
	} else if len(c.QueryParams()) != 0 {
		return c.Redirect(303, path)
	}
	if !a.picksEnabled() {
		return a.accountPageError(c, picks.ErrUnavailable)
	}
	p, err := a.principal(c, true)
	if err != nil {
		return a.pickPageError(c, err, path)
	}
	page := home.PickPage{CSRF: p.CSRF, Token: token}
	status := 200
	if write {
		if err = a.checkWrite(c, p); err != nil {
			return a.pickPageError(c, err, path)
		}
		var pick picks.Pick
		pick, err = a.picks.Open(c.Request().Context(), p.Account.ID, token)
		if err == nil {
			switch c.FormValue("action") {
			case "react":
				_, err = a.picks.React(c.Request().Context(), p.Account.ID, pick.ID, token, c.FormValue("reaction"))
			case "report":
				page.Report = home.ReportDraft{Reason: c.FormValue("reason"), Context: c.FormValue("context")}
				if a.moderation == nil {
					err = moderation.ErrUnavailable
				} else {
					_, _, err = a.reportPick(c.Request().Context(), p.Account.ID, pick.ID, token, page.Report.Reason, page.Report.Context)
				}
				if err == nil {
					return c.Redirect(303, "/me/reports")
				}
			default:
				err = &accounts.ValidationError{Field: "action", Message: "choose react or report"}
			}
		}
		if err == nil {
			return c.Redirect(303, home.PickURL(pick.ID))
		}
		status, _, page.Error, _ = accountError(err)
	}
	page.Pick, err = a.picks.Open(c.Request().Context(), p.Account.ID, token)
	switch {
	case errors.Is(err, picks.ErrClosed):
		page.Closed = true
		return render(c, 410, home.PickLink(page))
	case errors.Is(err, picks.ErrNotFound):
		page.Missing = true
		return render(c, 404, home.PickLink(page))
	case err != nil:
		return a.accountPageError(c, err)
	}
	return render(c, status, home.PickLink(page))
}

func (a *api) picksPage(c echo.Context) error {
	privateAccountResponse(c)
	page := home.PicksPage{Enabled: a.picksEnabled(), Box: c.QueryParam("box"), URL: c.Request().URL.RequestURI()}
	if !page.Enabled {
		return render(c, 200, home.Picks(page))
	}
	p, err := a.principal(c, true)
	if err != nil {
		return a.pickPageError(c, err, "/me/picks")
	}
	page.Navigation = a.accountNavigation(c, p.Account.ID)
	status := 200
	page.List, err = a.picks.List(c.Request().Context(), p.Account.ID, c.QueryParams())
	if err != nil {
		status, _, page.Error, _ = accountError(err)
	}
	return render(c, status, home.Picks(page))
}

// waitingPicks are received picks that can still get a pick back.
func (a *api) waitingPicks(ctx context.Context, owner string) []picks.Pick {
	list, err := a.picks.List(ctx, owner, url.Values{"limit": {"50"}})
	waiting := []picks.Pick{}
	if err != nil {
		return waiting
	}
	for _, p := range list.Items {
		if p.CanPickBack {
			waiting = append(waiting, p)
		}
	}
	return waiting
}

func (a *api) newPickPage(c echo.Context) error {
	privateAccountResponse(c)
	returnTo := c.Request().URL.RequestURI()
	if !a.picksEnabled() {
		return a.accountPageError(c, picks.ErrUnavailable)
	}
	p, err := a.principal(c, true)
	if err != nil {
		return a.pickPageError(c, err, safePickReturn(returnTo))
	}
	for key, values := range c.QueryParams() {
		if len(values) != 1 || (key != "event_id" && key != "reply_to") {
			return a.accountPageError(c, &accounts.ValidationError{Field: key, Message: "use one event_id and an optional reply_to"})
		}
	}
	page := home.NewPickPage{Navigation: a.accountNavigation(c, p.Account.ID), CSRF: p.CSRF, ReplyTo: c.QueryParam("reply_to")}
	if err := saved.ValidateID(c.QueryParam("event_id")); err != nil {
		return a.accountPageError(c, err)
	}
	detail, err := a.eventDetail(c.Request().Context(), c.QueryParam("event_id"))
	if err != nil {
		return a.accountPageError(c, err)
	}
	page.Event = detail.Item
	page.Waiting = a.waitingPicks(c.Request().Context(), p.Account.ID)
	return render(c, 200, home.NewPick(page))
}

// safePickReturn keeps a new-pick return path only when it's that page.
func safePickReturn(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Path != "/me/picks/new" || len(raw) > 1024 {
		return "/me/picks"
	}
	return u.RequestURI()
}

func (a *api) createPickPage(c echo.Context) error {
	privateAccountResponse(c)
	if err := parseBoundedAccountForm(c, 16384, "event_id", "reason", "reply_to"); err != nil {
		return a.accountPageError(c, err)
	}
	if !a.picksEnabled() {
		return a.accountPageError(c, picks.ErrUnavailable)
	}
	p, err := a.principal(c, true)
	if err == nil {
		err = a.checkWrite(c, p)
	}
	if err != nil {
		return a.pickPageError(c, err, "/me/picks")
	}
	page := home.NewPickPage{Navigation: a.accountNavigation(c, p.Account.ID), CSRF: p.CSRF, Reason: c.FormValue("reason"), ReplyTo: c.FormValue("reply_to")}
	created, err := a.picks.Create(c.Request().Context(), p.Account.ID, c.FormValue("event_id"), page.Reason, page.ReplyTo)
	if err == nil {
		if created.LinkURL == "" {
			return c.Redirect(303, home.PickURL(created.Pick.ID))
		}
		// The link is shown in this response only, never in a URL.
		return render(c, 201, home.PickCreated(home.PickCreatedPage{Navigation: page.Navigation, Created: created}))
	}
	status, _, message, _ := accountError(err)
	page.Error = message
	detail, derr := a.eventDetail(c.Request().Context(), c.FormValue("event_id"))
	if derr != nil {
		return render(c, status, home.PickFailure(message, "/me/picks"))
	}
	page.Event = detail.Item
	page.Waiting = a.waitingPicks(c.Request().Context(), p.Account.ID)
	return render(c, status, home.NewPick(page))
}

// pickThreadPage shows a pick the person sent or received and handles its
// react, withdraw and report forms.
func (a *api) pickThreadPage(c echo.Context) error {
	privateAccountResponse(c)
	id := c.Param("pick_id")
	path := home.PickURL(id)
	if !accounts.ValidID(id) {
		return a.accountPageError(c, picks.ErrNotFound)
	}
	write := c.Request().Method == "POST"
	if write {
		if err := parseBoundedAccountForm(c, 32768, "action", "reaction", "reason", "context"); err != nil {
			return a.pickPageError(c, err, path)
		}
	} else if len(c.QueryParams()) != 0 {
		return c.Redirect(303, path)
	}
	if !a.picksEnabled() {
		return a.accountPageError(c, picks.ErrUnavailable)
	}
	p, err := a.principal(c, true)
	if err != nil {
		return a.pickPageError(c, err, path)
	}
	page := home.PickThreadPage{Navigation: a.accountNavigation(c, p.Account.ID), CSRF: p.CSRF}
	status := 200
	if write {
		if err = a.checkWrite(c, p); err == nil {
			switch c.FormValue("action") {
			case "react":
				_, err = a.picks.React(c.Request().Context(), p.Account.ID, id, "", c.FormValue("reaction"))
			case "withdraw":
				err = a.picks.Withdraw(c.Request().Context(), p.Account.ID, id)
			case "report":
				page.Report = home.ReportDraft{Reason: c.FormValue("reason"), Context: c.FormValue("context")}
				if a.moderation == nil {
					err = moderation.ErrUnavailable
				} else {
					_, _, err = a.reportPick(c.Request().Context(), p.Account.ID, id, "", page.Report.Reason, page.Report.Context)
				}
				if err == nil {
					return c.Redirect(303, "/me/reports")
				}
			default:
				err = &accounts.ValidationError{Field: "action", Message: "choose react, withdraw or report"}
			}
		}
		if err == nil {
			return c.Redirect(303, path)
		}
		status, _, page.Error, _ = accountError(err)
	}
	page.Thread, err = a.picks.Get(c.Request().Context(), p.Account.ID, id)
	if err != nil {
		return a.accountPageError(c, err)
	}
	if page.Thread.Pick.CanPickBack {
		page.Saved = a.upcomingSaved(c.Request().Context(), p.Account.ID, 6)
	}
	return render(c, status, home.PickThread(page))
}

// upcomingSaved lists up to n of the person's saved events that haven't
// passed, newest saved first, as pick-back ideas. Failures list none.
func (a *api) upcomingSaved(ctx context.Context, owner string, n int) []models.Event {
	out := []models.Event{}
	if a.saved == nil {
		return out
	}
	list, err := a.saved.List(ctx, owner, url.Values{"limit": {"50"}})
	if err != nil {
		return out
	}
	now := a.clock()
	for _, item := range list.Items {
		if models.PhaseOf(item.Event, now) == models.PhaseAfter {
			continue
		}
		out = append(out, item.Event)
		if len(out) == n {
			break
		}
	}
	return out
}
