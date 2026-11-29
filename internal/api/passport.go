package api

import (
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/labstack/echo/v4"
	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/passport"
	"github.com/sonastea/ticketopia/views/home"
)

func (a *api) passportRoutes(e *echo.Echo) {
	e.GET("/me/passport", a.passportPage)
	e.POST("/me/passport/next", a.passportNextPage)
	e.GET("/api/v1/me/passport", a.passportHandler)
	e.PUT("/api/v1/me/passport/next", a.setNextDiscoveryHandler)
	e.DELETE("/api/v1/me/passport/next", a.clearNextDiscoveryHandler)
}

// passportPrincipal authenticates an owner-only passport request. Writes
// take no query string and need write access.
func (a *api) passportPrincipal(c echo.Context, write bool) (accounts.Principal, error) {
	p, err := a.principal(c, false)
	if err != nil {
		return p, err
	}
	if a.passport == nil {
		return p, passport.ErrUnavailable
	}
	if len(c.QueryParams()) != 0 {
		return p, &accounts.ValidationError{Field: "query", Message: "this route does not accept query parameters"}
	}
	if write {
		err = a.checkWrite(c, p)
	}
	return p, err
}

func (a *api) passportHandler(c echo.Context) error {
	p, err := a.passportPrincipal(c, false)
	if err != nil {
		return accountProblem(c, err)
	}
	out, err := a.passport.Read(c.Request().Context(), p.Account.ID)
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, out)
}

func (a *api) setNextDiscoveryHandler(c echo.Context) error {
	p, err := a.passportPrincipal(c, true)
	if err != nil {
		return accountProblem(c, err)
	}
	var body struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	if err := decodeAccountJSON(c, &body); err != nil {
		return accountProblem(c, err)
	}
	out, err := a.passport.SetNext(c.Request().Context(), p.Account.ID, body.Kind, body.ID)
	if err != nil {
		return accountProblem(c, err)
	}
	return c.JSON(200, out)
}

func (a *api) clearNextDiscoveryHandler(c echo.Context) error {
	p, err := a.passportPrincipal(c, true)
	if err != nil {
		return accountProblem(c, err)
	}
	data, err := io.ReadAll(http.MaxBytesReader(c.Response(), c.Request().Body, 1))
	if err != nil || len(data) != 0 {
		return accountProblem(c, &accounts.ValidationError{Field: "body", Message: "send an empty request body"})
	}
	if err := a.passport.ClearNext(c.Request().Context(), p.Account.ID); err != nil {
		return accountProblem(c, err)
	}
	return c.NoContent(204)
}

func (a *api) passportPage(c echo.Context) error {
	privateAccountResponse(c)
	page := home.PassportPage{Enabled: a.enabled()}
	if !a.enabled() {
		return render(c, 200, home.Passport(page))
	}
	p, err := a.principal(c, true)
	if errors.Is(err, accounts.ErrUnauthenticated) {
		return c.Redirect(303, "/auth/sign-in?return_to="+url.QueryEscape("/me/passport"))
	}
	if err != nil {
		return a.accountPageError(c, err)
	}
	page.CSRF = p.CSRF
	page.Navigation = a.accountNavigation(c, p.Account.ID)
	status := 200
	switch {
	case len(c.QueryParams()) != 0:
		err = &accounts.ValidationError{Field: "query", Message: "this page does not accept query parameters"}
	case a.passport == nil:
		err = passport.ErrUnavailable
	default:
		page.Passport, err = a.passport.Read(c.Request().Context(), p.Account.ID)
	}
	if err != nil {
		status, _, page.Error, _ = accountError(err)
	}
	return render(c, status, home.Passport(page))
}

// passportNextPage sets or clears the next discovery from the page's plain
// forms, then returns to it.
func (a *api) passportNextPage(c echo.Context) error {
	privateAccountResponse(c)
	failure := func(err error) error {
		status, _, message, _ := accountError(err)
		return render(c, status, home.PassportFailure(message))
	}
	if err := parseAccountForm(c, "action", "kind", "id"); err != nil {
		return failure(err)
	}
	p, err := a.principal(c, true)
	if err != nil {
		return failure(err)
	}
	if err := a.checkWrite(c, p); err != nil {
		return failure(err)
	}
	if a.passport == nil {
		return failure(passport.ErrUnavailable)
	}
	switch c.FormValue("action") {
	case "set":
		err = a.passport.Choose(c.Request().Context(), p.Account.ID, c.FormValue("kind"), c.FormValue("id"))
	case "clear":
		err = a.passport.ClearNext(c.Request().Context(), p.Account.ID)
	default:
		err = &accounts.ValidationError{Field: "action", Message: "choose set or clear"}
	}
	if err != nil {
		return failure(err)
	}
	return c.Redirect(303, "/me/passport#next-discovery")
}
