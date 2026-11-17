package digest

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// sinceKind is a kind of notification event that "Since the last digest"
// lists.
type sinceKind struct {
	kind notify.Kind
	// what names one item, and count the section's count of them.
	what, count string
}

var sinceKinds = []sinceKind{
	{notify.KindRotated, "Rotated", "Rotations"},
	{notify.KindDeleted, "Cleaned up", "Cleanups"},
	{notify.KindRotationFailed, "Rotation failed", "Rotation failures"},
	{notify.KindExpired, "Expired", expiredCount},
	{notify.KindBrokenBinding, "Broken binding", "Broken bindings"},
	{notify.KindDeletedInEntra, "Deleted in Entra", "Deleted in Entra"},
	{notify.KindOrphanReported, "Orphaned client secret", orphanedCount},
	{notify.KindOrphanDeleted, "Orphan deleted", "Orphaned client secrets deleted"},
}

// orphanedCount counts the orphaned client secrets found and left in Entra.
const orphanedCount = "Orphaned client secrets found"

// expiredCount counts the client secrets that expired.
const expiredCount = "Expired client secrets"

// The kinds of item "Coming up before the next digest" lists, and their
// counts.
const (
	whatRotation = "Rotation"
	whatCleanup  = "Cleanup"
	whatExpiry   = "Expiry"
)

var upcomingCounts = []struct{ what, count string }{
	{whatRotation, "Scheduled rotations"},
	{whatCleanup, "Cleanups"},
	{whatExpiry, "Unmanaged client secrets expiring"},
}

// maxErrorLength is how much of a rotation failure's error a digest
// quotes.
const maxErrorLength = 300

// build gathers what t's digest says, as of now, through q.
func (s *Scheduler) build(ctx context.Context, q *dbq.Queries, t target, now time.Time) (notify.DigestData, error) {
	loc, err := LoadTimeZone(t.timeZone)
	if err != nil {
		return notify.DigestData{}, err
	}
	data := notify.DigestData{
		OrganizationName: t.orgName, TeamName: t.teamName, Cadence: string(t.settings.Cadence), TimeZone: t.timeZone,
		PeriodStart: t.periodStart, PeriodEnd: t.periodEnd, NextDigestAt: t.nextAt,
	}
	if s.baseURL != "" {
		if t.teamID != nil {
			data.SettingsURL = s.baseURL + "/o/" + t.orgSlug + "/teams/" + t.teamID.String()
		} else {
			data.SettingsURL = s.baseURL + "/account"
		}
	}
	if data.Since, err = s.since(ctx, q, t); err != nil {
		return notify.DigestData{}, err
	}
	if data.Since.Skipped > 0 {
		data.Since.SkippedURL = s.skippedURL(t)
	}
	if data.Upcoming, err = s.upcoming(ctx, q, t, loc, now); err != nil {
		return notify.DigestData{}, err
	}
	return data, nil
}

// since is the "Since the last digest" section: the period's events, once
// each, newest first.
func (s *Scheduler) since(ctx context.Context, q *dbq.Queries, t target) (notify.DigestSection, error) {
	kinds := make([]string, len(sinceKinds))
	for i, k := range sinceKinds {
		kinds[i] = string(k.kind)
	}
	rows, err := q.ListDigestEvents(ctx, dbq.ListDigestEventsParams{
		OrganizationID: t.orgID, Kinds: kinds, Since: t.periodStart, Until: t.periodEnd, ScopeTeamID: t.teamID,
	})
	if err != nil {
		return notify.DigestSection{}, fmt.Errorf("list the period's events: %w", err)
	}
	// Several events about the same thing, such as a binding failing to
	// rotate again, are one item: the latest.
	byKey := map[string]int{}
	var items []notify.DigestItem
	teams := map[uuid.UUID]bool{}
	unclaimed, skipped := false, 0
	for _, r := range rows {
		disc, item, err := sinceItem(notify.Kind(r.Kind), r.Data)
		if err != nil {
			// One event Lookout can't read mustn't hold up every digest
			// after it: leave it out, and say so.
			s.log.WarnContext(ctx, "a digest leaves out a notification event it can't read",
				"organization_id", t.orgID, "digest", t.describe, "event_id", r.ID, "kind", r.Kind, "error", err)
			skipped++
			continue
		}
		item.At = r.CreatedAt
		// The event's own columns name the app registration exactly; the
		// data's name and link are a fallback for events recorded before
		// it had them.
		appKey := cmp.Or(item.URL, item.AppRegistrationName)
		if r.AppRegistrationID != nil {
			appKey, item.URL = r.AppRegistrationID.String(), s.appURL(t, *r.AppRegistrationID)
		}
		if r.AppRegistrationName != nil && *r.AppRegistrationName != "" {
			item.AppRegistrationName = *r.AppRegistrationName
		}
		if t.teamID != nil {
			item.TeamName = ""
		}
		if r.TeamID != nil {
			teams[*r.TeamID] = true
		} else {
			unclaimed = true
		}
		key := r.Kind + "|" + appKey + "|" + disc
		if i, ok := byKey[key]; ok {
			items[i] = item
			continue
		}
		byKey[key] = len(items)
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b notify.DigestItem) int { return b.At.Compare(a.At) })

	sec := notify.DigestSection{Total: len(items), Counts: []notify.DigestCount{}, Items: []notify.DigestItem{}}
	for _, k := range sinceKinds {
		n := 0
		for _, it := range items {
			if it.What == k.what {
				n++
			}
		}
		if n > 0 {
			sec.Counts = append(sec.Counts, notify.DigestCount{Label: k.count, Count: n})
		}
	}
	sec.Items = items[:min(len(items), notify.MaxDigestItems)]
	sec.More = sec.Total - len(sec.Items)
	sec.Skipped = skipped
	if sec.Total > 0 {
		sec.ListURL, sec.ListLabel = s.sinceListURL(t, sec.Counts, teams, unclaimed)
	}
	return sec, nil
}

// sinceListURL is where "Since the last digest" links for the rest: the
// master list filtered as closely as its filters fit the section. That's
// by Team, for a Team digest or an Organization digest whose events are
// all about one Team's app registrations, and by kind: managed app
// registrations when every item is about a claimed app registration and
// none is an expiry, those with expired client secrets when every item is
// one expiring, and those with orphaned client secrets when every item is
// one found and left in Entra. When neither
// narrows an Organization digest at all, it links to the audit log for an
// Organization admin, which records every one of these but expiries, and
// otherwise to the Teams page. The label names where it links.
func (s *Scheduler) sinceListURL(t target, counts []notify.DigestCount, teams map[uuid.UUID]bool, unclaimed bool) (link, label string) {
	if s.baseURL == "" {
		return "", ""
	}
	expired, orphaned := 0, 0
	for _, c := range counts {
		switch c.Label {
		case expiredCount:
			expired = c.Count
		case orphanedCount:
			orphaned = c.Count
		}
	}
	filters := url.Values{}
	switch {
	case expired > 0 && len(counts) == 1:
		filters.Set("hasExpiredClientSecrets", "true")
	case orphaned > 0 && len(counts) == 1:
		filters.Set("hasOrphanedClientSecrets", "true")
	case expired == 0 && !unclaimed:
		// An orphaned client secret on a connection's app registration,
		// which no Team can claim, isn't managed.
		filters.Set("managed", "true")
	}
	teamID := t.teamID
	if teamID == nil && len(teams) == 1 && !unclaimed {
		for id := range teams {
			teamID = &id
		}
	}
	if teamID == nil && len(filters) == 0 {
		if t.admin {
			return s.baseURL + "/o/" + t.orgSlug + "/audit", "Open the audit log"
		}
		return s.baseURL + "/o/" + t.orgSlug + "/teams", "Open the Teams page"
	}
	filters.Set("sort", "nextExpiry")
	return s.masterListURL(t.orgSlug, teamID, filters), masterListLabel
}

// masterListLabel is the link to the master list.
const masterListLabel = "Open the master list"

// skippedURL is where the people t goes to can see the events it couldn't
// read: a Team digest's Team members, the Team's Activity; an Organization
// admin, the audit log. Anyone else can open neither, so it's empty for
// them, as it is without a base URL.
func (s *Scheduler) skippedURL(t target) string {
	switch {
	case s.baseURL == "":
		return ""
	case t.teamID != nil:
		return s.baseURL + "/o/" + t.orgSlug + "/teams/" + t.teamID.String() + "?tab=activity"
	case t.admin:
		return s.baseURL + "/o/" + t.orgSlug + "/audit"
	}
	return ""
}

// sinceItem is the digest item an event of kind k, with data raw, makes,
// with the app registration as the event's data names it, and what
// identifies what it's about within its app registration, so the digest
// lists it once.
func sinceItem(k notify.Kind, raw []byte) (string, notify.DigestItem, error) {
	var what string
	for _, sk := range sinceKinds {
		if sk.kind == k {
			what = sk.what
		}
	}
	item := notify.DigestItem{What: what}
	app := func(name, url string) string {
		item.AppRegistrationName, item.URL = name, url
		return ""
	}
	switch k {
	case notify.KindRotated:
		var d notify.RotatedData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", item, err
		}
		item.TeamName = d.TeamName
		how := "Rotated"
		if d.Forced {
			how = "Rotated, as someone asked,"
		}
		item.Detail = fmt.Sprintf("%s into the Key Vault secret %s in %s. The new client secret has key ID %s.",
			how, d.KeyVaultSecretName, d.VaultURI, d.NewKeyID)
		return app(d.AppRegistrationName, d.AppRegistrationURL) + "|" + d.NewKeyID, item, nil
	case notify.KindDeleted:
		var d notify.DeletedData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", item, err
		}
		item.TeamName = d.TeamName
		switch {
		case d.AlreadyGone:
			item.Detail = fmt.Sprintf("Stopped tracking the superseded client secret %s of the Key Vault secret %s: it was already gone from Entra.",
				clientSecretName(d.DisplayName, d.KeyID), d.KeyVaultSecretName)
		case d.Forced:
			item.Detail = fmt.Sprintf("Deleted the superseded client secret %s of the Key Vault secret %s from Entra before it expired, as someone asked.",
				clientSecretName(d.DisplayName, d.KeyID), d.KeyVaultSecretName)
		default:
			item.Detail = fmt.Sprintf("Deleted the superseded client secret %s of the Key Vault secret %s from Entra once it expired.",
				clientSecretName(d.DisplayName, d.KeyID), d.KeyVaultSecretName)
		}
		return app(d.AppRegistrationName, d.AppRegistrationURL) + "|" + d.KeyID, item, nil
	case notify.KindRotationFailed:
		var d notify.RotationFailedData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", item, err
		}
		item.TeamName = d.TeamName
		item.Detail = fmt.Sprintf("Rotation into the Key Vault secret %s in %s has failed %d times in a row, so the Rotation binding is failing: %s",
			d.KeyVaultSecretName, d.VaultURI, d.Failures, truncate(d.Error, maxErrorLength))
		return app(d.AppRegistrationName, d.AppRegistrationURL) + "|" + d.VaultURI + "|" + d.KeyVaultSecretName, item, nil
	case notify.KindExpired:
		var d notify.UnmanagedClientSecretData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", item, err
		}
		item.TeamName = d.TeamName
		item.Detail = fmt.Sprintf("The unmanaged client secret %s expired.", clientSecretName(d.DisplayName, d.KeyID))
		return app(d.AppRegistrationName, d.AppRegistrationURL) + "|" + d.KeyID, item, nil
	case notify.KindBrokenBinding:
		var d notify.BrokenBindingData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", item, err
		}
		item.TeamName = d.TeamName
		item.Detail = fmt.Sprintf("The current client secret (key ID %s) of the Key Vault secret %s is gone from Entra, so the Rotation binding is broken.",
			d.MissingKeyID, d.KeyVaultSecretName)
		return app(d.AppRegistrationName, d.AppRegistrationURL) + "|" + d.MissingKeyID, item, nil
	case notify.KindDeletedInEntra:
		var d notify.DeletedInEntraData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", item, err
		}
		item.TeamName = d.TeamName
		item.Detail = fmt.Sprintf("Deleted in Entra, so its Rotation bindings are paused: %s. Unless it's restored, Lookout drops it on %s.",
			strings.Join(d.Bindings, ", "), d.RestoreBy.UTC().Format("2 Jan 2006"))
		return app(d.AppRegistrationName, d.AppRegistrationURL), item, nil
	case notify.KindOrphanReported, notify.KindOrphanDeleted:
		var d notify.OrphanData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", item, err
		}
		item.TeamName = d.TeamName
		if k == notify.KindOrphanReported {
			item.Detail = fmt.Sprintf("Found the orphaned client secret %s: Lookout created it but never received its value. "+
				"Orphan handling is Report only, so it's still in Entra: delete it there.", clientSecretName(d.DisplayName, d.KeyID))
		} else {
			item.Detail = fmt.Sprintf("Deleted the orphaned client secret %s from Entra: Lookout created it but never received its value.",
				clientSecretName(d.DisplayName, d.KeyID))
		}
		return app(d.AppRegistrationName, d.AppRegistrationURL) + "|" + d.KeyID, item, nil
	}
	return "", item, fmt.Errorf("a digest doesn't list %s events", k)
}

// upcoming is the "Coming up before the next digest" section: what's due
// before t's next send time, soonest first.
func (s *Scheduler) upcoming(ctx context.Context, q *dbq.Queries, t target, loc *time.Location, now time.Time) (notify.DigestSection, error) {
	threshold, err := builtinThresholdDays()
	if err != nil {
		return notify.DigestSection{}, err
	}
	day := func(at time.Time) string { return at.In(loc).Format("2 Jan 2006") }
	team := func(name *string) string {
		if t.teamID != nil || name == nil {
			return ""
		}
		return *name
	}
	totals := map[string]int{}
	var items []notify.DigestItem
	var latest time.Time

	rotations, err := q.ListUpcomingRotations(ctx, dbq.ListUpcomingRotationsParams{
		OrganizationID: t.orgID, TeamID: t.teamID, Until: t.nextAt, BuiltinThresholdDays: threshold, MaxRows: notify.MaxDigestItems,
	})
	if err != nil {
		return notify.DigestSection{}, fmt.Errorf("list upcoming rotations: %w", err)
	}
	for _, r := range rotations {
		totals[whatRotation], latest = int(r.Total), later(latest, r.LatestEndAt)
		items = append(items, notify.DigestItem{
			What: whatRotation, At: r.DueAt, AppRegistrationName: r.AppRegistrationName, TeamName: team(r.TeamName),
			Detail: fmt.Sprintf("Lookout rotates the Key Vault secret %s in %s: its current client secret %s expires on %s.",
				r.KeyVaultSecretName, r.VaultUri, clientSecretName(deref(r.DisplayName), r.KeyID.String()), day(r.EndAt)),
			URL: s.appURL(t, r.AppRegistrationID),
		})
	}

	cleanups, err := q.ListUpcomingCleanups(ctx, dbq.ListUpcomingCleanupsParams{
		OrganizationID: t.orgID, TeamID: t.teamID, Until: t.nextAt, MaxRows: notify.MaxDigestItems,
	})
	if err != nil {
		return notify.DigestSection{}, fmt.Errorf("list upcoming cleanups: %w", err)
	}
	for _, r := range cleanups {
		totals[whatCleanup], latest = int(r.Total), later(latest, r.LatestEndAt)
		items = append(items, notify.DigestItem{
			What: whatCleanup, At: r.EndAt, AppRegistrationName: r.AppRegistrationName, TeamName: team(r.TeamName),
			Detail: fmt.Sprintf("Cleanup deletes the superseded client secret %s of the Key Vault secret %s from Entra when it expires.",
				clientSecretName(deref(r.DisplayName), r.KeyID.String()), r.KeyVaultSecretName),
			URL: s.appURL(t, r.AppRegistrationID),
		})
	}

	expiries, err := q.ListUpcomingExpiries(ctx, dbq.ListUpcomingExpiriesParams{
		OrganizationID: t.orgID, TeamID: t.teamID, Now: now, Until: t.nextAt, MaxRows: notify.MaxDigestItems,
	})
	if err != nil {
		return notify.DigestSection{}, fmt.Errorf("list upcoming expiries: %w", err)
	}
	for _, r := range expiries {
		totals[whatExpiry], latest = int(r.Total), later(latest, r.LatestEndAt)
		items = append(items, notify.DigestItem{
			What: whatExpiry, At: r.EndAt, AppRegistrationName: r.AppRegistrationName, TeamName: team(r.TeamName),
			Detail: fmt.Sprintf("The unmanaged client secret %s expires. No Rotation binding manages it.",
				clientSecretName(deref(r.DisplayName), r.KeyID.String())),
			URL: s.appURL(t, r.AppRegistrationID),
		})
	}

	slices.SortStableFunc(items, func(a, b notify.DigestItem) int { return a.At.Compare(b.At) })
	sec := notify.DigestSection{Counts: []notify.DigestCount{}, Items: []notify.DigestItem{}}
	for _, c := range upcomingCounts {
		if n := totals[c.what]; n > 0 {
			sec.Total += n
			sec.Counts = append(sec.Counts, notify.DigestCount{Label: c.count, Count: n})
		}
	}
	sec.Items = items[:min(len(items), notify.MaxDigestItems)]
	sec.More = sec.Total - len(sec.Items)
	if sec.Total > 0 {
		// The master list of app registrations with a client secret that
		// expires by the latest of these: each item's client secret expires
		// by then.
		days := int(math.Ceil(latest.Sub(now).Hours() / 24))
		days = max(1, min(days, 3650))
		sec.ListURL = s.masterListURL(t.orgSlug, t.teamID, url.Values{"expiringWithinDays": {strconv.Itoa(days)}, "sort": {"nextExpiry"}})
		sec.ListLabel = masterListLabel
	}
	return sec, nil
}

// masterListURL is the Organization's master list, filtered to a Team, if
// teamID isn't nil, and by filters.
func (s *Scheduler) masterListURL(orgSlug string, teamID *uuid.UUID, filters url.Values) string {
	if s.baseURL == "" {
		return ""
	}
	v := url.Values{}
	for k, vs := range filters {
		v[k] = vs
	}
	if teamID != nil {
		v.Set("teamId", teamID.String())
	}
	u := s.baseURL + "/o/" + orgSlug + "/app-registrations"
	if len(v) > 0 {
		u += "?" + v.Encode()
	}
	return u
}

// appURL is an app registration's page in Lookout.
func (s *Scheduler) appURL(t target, appID uuid.UUID) string {
	if s.baseURL == "" {
		return ""
	}
	return s.baseURL + "/o/" + t.orgSlug + "/app-registrations/" + appID.String()
}

// clientSecretName names a client secret by its display name and key ID.
func clientSecretName(displayName, keyID string) string {
	if displayName == "" {
		return "with key ID " + keyID
	}
	return displayName + " (key ID " + keyID + ")"
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
