package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
)

// The digest handlers. authorize lets any Organization member read Team
// digests and the time zone (OrgMemberRoutes), change a Team digest
// (TeamRoutes), where package digest then checks the Team role inside the
// transaction that changes it, and read and change their own Organization
// digest (DigestRoutes). Only Organization admins change the time zone.

// GetOrganizationTimeZone implements GET /api/v1/orgs/{orgSlug}/time-zone.
func (s *Server) GetOrganizationTimeZone(ctx context.Context, _ api.GetOrganizationTimeZoneRequestObject) (api.GetOrganizationTimeZoneResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	tz, err := s.Digests.TimeZone(ctx, m)
	if err != nil {
		return digestFailure(err, orgNotFoundMessage)
	}
	return api.GetOrganizationTimeZone200JSONResponse{TimeZone: tz}, nil
}

// SetOrganizationTimeZone implements PUT /api/v1/orgs/{orgSlug}/time-zone.
func (s *Server) SetOrganizationTimeZone(ctx context.Context, req api.SetOrganizationTimeZoneRequestObject) (api.SetOrganizationTimeZoneResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	tz, err := s.Digests.SetTimeZone(ctx, m, req.Body.TimeZone)
	if err != nil {
		return digestFailure(err, orgNotFoundMessage)
	}
	return api.SetOrganizationTimeZone200JSONResponse{TimeZone: tz}, nil
}

// GetTeamDigest implements GET /api/v1/orgs/{orgSlug}/teams/{teamId}/digest.
func (s *Server) GetTeamDigest(ctx context.Context, req api.GetTeamDigestRequestObject) (api.GetTeamDigestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.Digests.TeamDigest(ctx, m, req.TeamId)
	if err != nil {
		return digestFailure(err, teamNotFound)
	}
	return api.GetTeamDigest200JSONResponse(teamDigestJSON(d)), nil
}

// SetTeamDigest implements PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/digest.
func (s *Server) SetTeamDigest(ctx context.Context, req api.SetTeamDigestRequestObject) (api.SetTeamDigestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	st, err := digestSettings(req.Body.Cadence, req.Body.Time, req.Body.Weekday, req.Body.MonthDay)
	if err != nil {
		return digestFailure(err, teamNotFound)
	}
	d, err := s.Digests.SetTeamDigest(ctx, m, req.TeamId, st)
	if err != nil {
		return digestFailure(err, teamNotFound)
	}
	return api.SetTeamDigest200JSONResponse(teamDigestJSON(d)), nil
}

// GetOrganizationDigest implements GET /api/v1/orgs/{orgSlug}/organization-digest.
func (s *Server) GetOrganizationDigest(ctx context.Context, _ api.GetOrganizationDigestRequestObject) (api.GetOrganizationDigestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.Digests.OrganizationDigest(ctx, m)
	if err != nil {
		return digestFailure(err, orgNotFoundMessage)
	}
	return api.GetOrganizationDigest200JSONResponse(organizationDigestJSON(d)), nil
}

// SetOrganizationDigest implements PUT /api/v1/orgs/{orgSlug}/organization-digest.
func (s *Server) SetOrganizationDigest(ctx context.Context, req api.SetOrganizationDigestRequestObject) (api.SetOrganizationDigestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	st, err := digestSettings(req.Body.Cadence, req.Body.Time, req.Body.Weekday, req.Body.MonthDay)
	if err != nil {
		return digestFailure(err, orgNotFoundMessage)
	}
	d, err := s.Digests.SetOrganizationDigest(ctx, m, st, req.Body.TimeZone)
	if err != nil {
		return digestFailure(err, orgNotFoundMessage)
	}
	return api.SetOrganizationDigest200JSONResponse(organizationDigestJSON(d)), nil
}

// SendTeamDigest implements POST /api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send.
func (s *Server) SendTeamDigest(ctx context.Context, req api.SendTeamDigestRequestObject) (api.SendTeamDigestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	sent, err := s.Digests.SendTeamDigest(ctx, m, req.TeamId, digest.Audience(req.Body.To), accountName(ctx))
	if err != nil {
		return digestFailure(err, teamNotFound)
	}
	return api.SendTeamDigest200JSONResponse(digestSentJSON(sent)), nil
}

// SendOrganizationDigest implements POST /api/v1/orgs/{orgSlug}/organization-digest/send.
func (s *Server) SendOrganizationDigest(ctx context.Context, req api.SendOrganizationDigestRequestObject) (api.SendOrganizationDigestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	sent, err := s.Digests.SendOrganizationDigest(ctx, m, digest.Audience(req.Body.To), accountName(ctx))
	if err != nil {
		return digestFailure(err, orgNotFoundMessage)
	}
	return api.SendOrganizationDigest200JSONResponse(digestSentJSON(sent)), nil
}

func digestSentJSON(s digest.Sent) api.DigestSent {
	return api.DigestSent{To: api.DigestAudience(s.To), Recipients: s.Recipients, BuiltAt: s.BuiltAt}
}

// digestFailure is failure, knowing package digest's errors too.
func digestFailure(err error, notFound string) (apiError, error) {
	if limited, ok := errors.AsType[*digest.SendRateLimitedError](err); ok {
		wait := max(int(limited.RetryAfter.Seconds()), 1)
		minutes := (wait + 59) / 60
		message := fmt.Sprintf("You've sent %d digests in this Organization in the last hour, and each one emails people. Try again in %d minutes.",
			digest.SendsPerAccount, minutes)
		if limited.PerDigest {
			message = fmt.Sprintf("This digest was sent to all its recipients %d times in the last hour, so they aren't emailed it again yet. "+
				"Try again in %d minutes, or send it to just yourself.", digest.SendsToRecipients, minutes)
		}
		return apiError{status: http.StatusTooManyRequests, code: "digest_sends_rate_limited", retryAfter: wait, message: message}, nil
	}
	switch {
	case errors.Is(err, digest.ErrInvalidAudience):
		return badRequest("Send the digest to recipients, everyone it goes to, or to self, just you."), nil
	case errors.Is(err, digest.ErrNoAddress):
		return apiError{status: http.StatusConflict, code: "no_email_address",
			message: "Your Account has no email address or username to send the digest to. Ask your Entra admin to give your account an email address, then sign in again."}, nil
	case errors.Is(err, digest.ErrNoRecipients):
		return apiError{status: http.StatusConflict, code: "no_recipients",
			message: "Nobody receives this digest yet, so there's no one to send it to. Send it to just yourself instead."}, nil
	}
	switch {
	case errors.Is(err, digest.ErrInvalidTimeZone):
		return apiError{status: http.StatusBadRequest, code: "invalid_time_zone",
			message: "Choose an IANA time zone, such as Europe/London, America/New_York or UTC."}, nil
	case errors.Is(err, digest.ErrInvalidSettings):
		return apiError{status: http.StatusBadRequest, code: "invalid_digest_settings",
			message: "Choose off, daily, weekly or monthly, a time of day as HH:MM, a day of the week, and a day of the month from 1 to 31."}, nil
	}
	return failure(err, notFound)
}

var weekdays = map[api.DigestWeekday]time.Weekday{
	api.Sunday: time.Sunday, api.Monday: time.Monday, api.Tuesday: time.Tuesday, api.Wednesday: time.Wednesday,
	api.Thursday: time.Thursday, api.Friday: time.Friday, api.Saturday: time.Saturday,
}

// digestSettings are the settings a request names, failing with
// digest.ErrInvalidSettings.
func digestSettings(cadence api.DigestCadence, at string, weekday api.DigestWeekday, monthDay api.DigestMonthDay) (digest.Settings, error) {
	wd, ok := weekdays[weekday]
	if !ok {
		return digest.Settings{}, digest.ErrInvalidSettings
	}
	t, err := time.Parse("15:04", at)
	if err != nil {
		return digest.Settings{}, fmt.Errorf("%w: %w", digest.ErrInvalidSettings, err)
	}
	st := digest.Settings{Cadence: digest.Cadence(cadence), Minute: t.Hour()*60 + t.Minute(), Weekday: wd, MonthDay: monthDay}
	return st, st.Validate()
}

func timeOfDay(minute int) string {
	return fmt.Sprintf("%02d:%02d", minute/60, minute%60)
}

func weekdayJSON(d time.Weekday) api.DigestWeekday {
	return api.DigestWeekday(strings.ToLower(d.String()))
}

func teamDigestJSON(d digest.TeamDigest) api.TeamDigest {
	return api.TeamDigest{
		Cadence: api.DigestCadence(d.Cadence), Time: timeOfDay(d.Minute), Weekday: weekdayJSON(d.Weekday), MonthDay: d.MonthDay,
		TimeZone: d.TimeZone, NextDigestAt: d.NextAt, CanManage: d.CanManage, CanSendToSelf: d.CanSendToSelf, Recipients: d.Recipients,
		Members: d.Members, MembersReceiving: d.MembersReceiving, ExtraAddresses: d.ExtraAddresses,
		SendsToRecipientsLeft: d.SendsToRecipientsLeft,
	}
}

func organizationDigestJSON(d digest.OrganizationDigest) api.OrganizationDigest {
	return api.OrganizationDigest{
		Cadence: api.DigestCadence(d.Cadence), Time: timeOfDay(d.Minute), Weekday: weekdayJSON(d.Weekday), MonthDay: d.MonthDay,
		TimeZone: d.TimeZone, NextDigestAt: d.NextAt, Recipients: d.Recipients, ExtraAddresses: d.ExtraAddresses,
		SendsToRecipientsLeft: d.SendsToRecipientsLeft,
	}
}

func (e apiError) VisitGetOrganizationTimeZoneResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitSetOrganizationTimeZoneResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitGetTeamDigestResponse(w http.ResponseWriter) error         { return e.visit(w) }
func (e apiError) VisitSetTeamDigestResponse(w http.ResponseWriter) error         { return e.visit(w) }
func (e apiError) VisitGetOrganizationDigestResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitSetOrganizationDigestResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitSendTeamDigestResponse(w http.ResponseWriter) error        { return e.visit(w) }
func (e apiError) VisitSendOrganizationDigestResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
