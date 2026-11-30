package api

import (
	"errors"
	"net/url"

	"github.com/labstack/echo/v4"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/follows"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/views/home"
)

// venueProfile reads the venue named by the route, rejecting any query.
func venueRouteID(c echo.Context) (string, error) {
	id, err := url.PathUnescape(c.Param("venue_id"))
	if err != nil {
		return "", &discovery.ValidationError{Field: "venue_id", Message: "invalid URL encoding"}
	}
	if c.Request().URL.RawQuery != "" || c.Request().URL.ForceQuery {
		return "", &discovery.ValidationError{Field: "query", Message: "a venue profile does not accept filters"}
	}
	return id, nil
}

func (a *api) venueProfile(c echo.Context) (models.VenueProfile, error) {
	id, err := venueRouteID(c)
	if err != nil {
		return models.VenueProfile{}, err
	}
	return a.events.VenueProfile(c.Request().Context(), id)
}

func (a *api) venueSaleTimingHandler(c echo.Context) error {
	id, err := venueRouteID(c)
	if err != nil {
		return problem(c, err)
	}
	sample, lead, err := a.events.VenueSaleTiming(c.Request().Context(), id)
	if err != nil {
		return problem(c, err)
	}
	return render(c, 200, home.VenueSaleTiming(sample, lead))
}

// venueProfileHandler is the public venue profile from stored listings only.
func (a *api) venueProfileHandler(c echo.Context) error {
	p, err := a.venueProfile(c)
	if err != nil {
		return problem(c, err)
	}
	return a.publicJSON(c, p, eventCachePolicy(false))
}

// venuePageHandler renders the venue page: the same profile, plus Follow for
// a signed-in person.
func (a *api) venuePageHandler(c echo.Context) error {
	page := home.VenuePage{URL: c.Request().URL.RequestURI()}
	p, err := a.venueProfile(c)
	status := 200
	if err != nil {
		status, page.Error = errorMessage(err)
		setRetryAfter(c, err)
	} else {
		page.Profile = p
		page.Follow = a.venueFollowView(c, p.Venue.ID)
	}
	return render(c, status, home.Venue(page))
}

// venueFollowView is the signed-in viewer's follow state for the venue. A
// signed-out viewer (or one whose follows can't load) gets a sign-in link or
// no control, never an error page.
func (a *api) venueFollowView(c echo.Context, id string) home.VenueFollow {
	v := home.VenueFollow{Enabled: a.follows != nil && a.enabled()}
	if !v.Enabled {
		return v
	}
	p, err := a.principal(c, true)
	if err != nil {
		return v
	}
	v.SignedIn, v.CSRF = true, p.CSRF
	if _, err := a.follows.Get(c.Request().Context(), p.Account.ID, "venue", id); err == nil {
		v.Followed = true
	} else if !errors.Is(err, follows.ErrNotFound) {
		v.Error = "Your follow couldn't load. Refresh to try again."
	}
	return v
}
