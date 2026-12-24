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
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// sinceKind is a kind of notification event that "Since the last digest"
// counts.
type sinceKind struct {
	kind notify.Kind
	// count is the section's count of them.
	count string
	// action is the audit action that records the same, which the count
	// links to in the Team's Activity or the audit log, or empty if the
	// audit log doesn't record it.
	action audit.Action
	// filter is the master list filter nearest to what's counted, where
	// the count can't link to the audit log: for an Organization member
	// who isn't an Organization admin, or a kind it doesn't record.
	filter url.Values
}

var (
	// claimedApps are those a Team claims, so those that may have Rotation
	// bindings: a connection's, managed by self-rotation, never does.
	claimedApps = url.Values{"claimed": {"true"}}
	// expiredApps are those with an unmanaged client secret that has
	// expired, as Needs attention and the Overview count them.
	expiredApps = url.Values{"hasExpiredUnmanagedClientSecrets": {"true"}}
	// orphanedApps are those with any orphaned client secret still in
	// Entra, including connections' app registrations, whose orphans
	// "Since the last digest" counts too.
	orphanedApps = url.Values{"hasOrphanedClientSecrets": {"true"}}
	brokenApps   = url.Values{"bindingState": {"broken"}}
	pausedApps   = url.Values{"bindingState": {"paused"}}
)

var sinceKinds = []sinceKind{
	{notify.KindRotated, "Rotations", audit.BindingRotated, claimedApps},
	{notify.KindDeleted, "Cleanups", audit.ClientSecretCleanedUp, claimedApps},
	{notify.KindRotationFailed, "Rotation failures", audit.RotationFailed, claimedApps},
	// Expiries aren't audited.
	{notify.KindExpired, expiredCount, "", expiredApps},
	// A rotation failure doesn't make a binding failing until they repeat,
	// so rotation failures link to every claimed app registration; a
	// Broken or paused binding stays so until someone repairs or restores
	// it.
	{notify.KindBrokenBinding, "Broken bindings", audit.BindingBroken, brokenApps},
	{notify.KindDeletedInEntra, "Deleted in Entra", audit.BindingPaused, pausedApps},
	{notify.KindOrphanReported, orphanedCount, audit.OrphanReported, orphanedApps},
	// Deleted orphans are gone: no filter of the master list finds them.
	{notify.KindOrphanDeleted, "Orphaned client secrets deleted", audit.OrphanDeleted, nil},
	// Cleaned up, they're gone too, but only ever from claimed ones.
	{notify.KindExpiredCleanedUp, "Expired client secrets cleaned up", audit.ExpiredCleanedUp, claimedApps},
}

// orphanedCount counts the orphaned client secrets found and left in Entra.
const orphanedCount = "Orphaned client secrets found"

// expiredCount counts the client secrets that expired.
const expiredCount = "Expired client secrets"

// The kinds of thing "Coming up before the next digest" counts, and the
// master list filter each count links to, with the days until the last of
// them expires as the filter named within.
var upcomingCounts = []struct {
	count  string
	filter url.Values
	within string
}{
	{"Scheduled rotations", claimedApps, "expiringWithinDays"},
	{"Cleanups", claimedApps, "expiringWithinDays"},
	// The unmanaged client secrets themselves, as ListUpcomingExpiries
	// counts them, rather than app registrations with an unmanaged client
	// secret and some client secret expiring.
	{"Unmanaged client secrets expiring", nil, "unmanagedExpiringWithinDays"},
}

// build gathers what t's digest says, as of now, through q, and logs how
// long it took, so whether builds are worth caching can be measured.
func (s *Scheduler) build(ctx context.Context, q *dbq.Queries, t target, now time.Time) (notify.DigestData, error) {
	start := time.Now()
	data, err := s.buildData(ctx, q, t, now)
	if err != nil {
		return notify.DigestData{}, err
	}
	s.log.DebugContext(ctx, "built a digest", "organization_id", t.orgID, "digest", t.describe, "duration", time.Since(start))
	return data, nil
}

func (s *Scheduler) buildData(ctx context.Context, q *dbq.Queries, t target, now time.Time) (notify.DigestData, error) {
	if _, err := LoadTimeZone(t.timeZone); err != nil {
		return notify.DigestData{}, err
	}
	data := notify.DigestData{
		OrganizationName: t.orgName, TeamName: t.teamName, Cadence: string(t.settings.Cadence), TimeZone: t.timeZone,
		PeriodStart: t.periodStart, PeriodEnd: t.periodEnd, NextDigestAt: t.nextAt, BuiltAt: &now,
	}
	// An extra address can't change its settings: an Organization admin
	// does, so it has no settings link.
	if s.baseURL != "" && t.extraVersion == "" {
		if t.teamID != nil {
			data.SettingsURL = s.teamURL(t) + "?tab=notifications"
		} else {
			data.SettingsURL = s.baseURL + "/o/" + t.orgSlug + "/notifications"
		}
	}
	attention, err := s.attention(ctx, q, t, now)
	if err != nil {
		return notify.DigestData{}, err
	}
	data.Attention = &attention
	if data.Since, err = s.since(ctx, q, t); err != nil {
		return notify.DigestData{}, err
	}
	if data.Since.Skipped > 0 {
		data.Since.SkippedURL = s.skippedURL(t)
	}
	if data.Upcoming, err = s.upcoming(ctx, q, t, now); err != nil {
		return notify.DigestData{}, err
	}
	return data, nil
}

// needsAttention reports whether anything in data needs attention.
func needsAttention(data notify.DigestData) bool {
	return data.Attention != nil && len(data.Attention.Items)+data.Attention.More > 0
}

// attention is what needs someone now, as the state is: Broken, failing
// and paused Rotation bindings, unmanaged client secrets that have expired
// or expire by the next digest, and orphaned client secrets still in
// Entra, under either Orphan handling, in t's Team or Organization (as
// GetAppRegistrationSummary counts them all); and, in an
// Organization admin's Organization digest, problems with its Entra
// connections, Mail connection, Key Vault connections and Registered vaults. All of them rank on one scale (each
// row's severity), most severe first, then soonest; it lists up to
// notify.MaxAttentionItems and counts the rest, linking to where they are.
func (s *Scheduler) attention(ctx context.Context, q *dbq.Queries, t target, now time.Time) (notify.DigestAttention, error) {
	type ranked struct {
		severity   int32
		item       notify.DigestAttentionItem
		connection string
	}
	var all []ranked
	// The app registrations' most severe MaxAttentionItems are all that
	// can be listed, whatever the connections' problems are.
	rows, err := q.ListDigestAttention(ctx, dbq.ListDigestAttentionParams{
		OrganizationID: t.orgID, TeamID: t.teamID, Now: now, Until: t.nextAt, MaxRows: notify.MaxAttentionItems,
		AttentionStates: entra.AttentionBindingStates(),
	})
	if err != nil {
		return notify.DigestAttention{}, fmt.Errorf("list what needs attention: %w", err)
	}
	appTotal := 0
	if len(rows) > 0 {
		appTotal = int(rows[0].Total)
	}
	for _, r := range rows {
		all = append(all, ranked{severity: r.Severity, item: s.attentionItem(t, r)})
	}
	if t.teamID == nil && t.admin {
		conns, err := q.ListConnectionAttention(ctx, dbq.ListConnectionAttentionParams{OrganizationID: t.orgID, Now: now, Until: t.nextAt})
		if err != nil {
			return notify.DigestAttention{}, fmt.Errorf("list connection problems: %w", err)
		}
		for _, c := range conns {
			all = append(all, ranked{severity: c.Severity, item: s.connectionItem(t, c), connection: c.Connection})
		}
	}
	// Connections first among equals: one failing stops every rotation it
	// serves.
	appsLast := func(r ranked) int {
		if r.connection != "" {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(all, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.severity, b.severity), cmp.Compare(appsLast(a), appsLast(b)), a.item.At.Compare(b.item.At))
	})
	connTotal := 0
	for _, r := range all {
		if r.connection != "" {
			connTotal++
		}
	}
	out := notify.DigestAttention{Items: []notify.DigestAttentionItem{}}
	listedApps, listedConns := 0, 0
	moreConns := map[string]int{}
	for _, r := range all {
		if len(out.Items) == notify.MaxAttentionItems {
			if r.connection != "" {
				moreConns[r.connection]++
			}
			continue
		}
		out.Items = append(out.Items, r.item)
		if r.connection != "" {
			listedConns++
		} else {
			listedApps++
		}
	}
	// What it leaves out for an exemption (D10), said under the list.
	silenced, err := q.CountDigestSilenced(ctx, dbq.CountDigestSilencedParams{OrganizationID: t.orgID, TeamID: t.teamID, Until: t.nextAt})
	if err != nil {
		return notify.DigestAttention{}, fmt.Errorf("count the exempt client secrets with expiry warnings off: %w", err)
	}
	if silenced > 0 {
		out.Silenced = int(silenced)
		out.SilencedURL = s.masterListURL(t.orgSlug, t.teamID, url.Values{"hasClientSecretsWithoutExpiryWarnings": {"true"}})
	}
	moreApps := appTotal - listedApps
	out.More = moreApps + connTotal - listedConns
	if out.More == 0 || s.baseURL == "" {
		return out, nil
	}
	org := s.baseURL + "/o/" + t.orgSlug
	switch {
	case moreApps == 0 && moreConns["entra"] > 0:
		out.MoreURL, out.MoreLabel = org+"/entra-tenants", "Open the Entra tenants page"
	case moreApps == 0 && moreConns["key_vault"] > 0:
		out.MoreURL, out.MoreLabel = org+keyVaultConnectionsPath, "Open the Key Vault connections"
	case moreApps == 0 && moreConns["vault"] > 0:
		out.MoreURL, out.MoreLabel = org+keyVaultsPath, "Open Key Vaults"
	case moreApps == 0:
		out.MoreURL, out.MoreLabel = org+"/email", "Open the Mail connection"
	default:
		out.MoreURL = s.masterListURL(t.orgSlug, t.teamID, url.Values{"sort": {"nextExpiry"}})
		out.MoreLabel = masterListLabel
		if t.teamID != nil {
			out.MoreLabel = "Open the " + t.teamName + " Team’s app registrations"
		}
		switch {
		case moreConns["entra"] > 0:
			out.AlsoURL, out.AlsoLabel = org+"/entra-tenants", "the Entra tenants page, for connection problems"
		case moreConns["key_vault"] > 0:
			out.AlsoURL, out.AlsoLabel = org+keyVaultConnectionsPath, "the Key Vault connections, for their problems"
		case moreConns["vault"] > 0:
			out.AlsoURL, out.AlsoLabel = org+keyVaultsPath, "Key Vaults, for the vaults’ problems"
		case moreConns["mail"] > 0:
			out.AlsoURL, out.AlsoLabel = org+"/email", "the Mail connection, for its problems"
		}
	}
	return out, nil
}

// attentionItem is the line of Needs attention about r.
func (s *Scheduler) attentionItem(t target, r dbq.ListDigestAttentionRow) notify.DigestAttentionItem {
	it := notify.DigestAttentionItem{
		Name: r.AppRegistrationName, At: r.At, AtIs: notify.AttentionSince, URL: s.appURL(t, r.AppRegistrationID),
	}
	if r.TeamName != nil {
		it.TeamName = *r.TeamName
	}
	// A row about a Rotation binding opens the app registration's page on
	// that binding: a digest lists several things, so it lands on the list.
	if r.BindingID != nil && it.URL != "" {
		it.URL += "?" + url.Values{"binding": {r.BindingID.String()}}.Encode()
	}
	switch r.Kind {
	case "broken":
		it.What, it.Detail, it.Danger = "Broken binding", "Key Vault secret "+r.Subject, true
	case "failing":
		it.What, it.Detail, it.Danger = "Rotation failing", "Key Vault secret "+r.Subject, true
	case "paused":
		// Danger, as the Deleted in Entra email's pill.
		it.What, it.Detail, it.Danger = "Deleted in Entra", "Key Vault secret "+r.Subject+", paused", true
	case "expired":
		it.What, it.Detail, it.AtIs, it.Danger = "Client secret expired", r.Subject+unmanagedOrExempt(r.Exempt), notify.AttentionExpired, true
	case "expiring":
		it.What, it.Detail, it.AtIs = "Client secret expiring", r.Subject+unmanagedOrExempt(r.Exempt), notify.AttentionExpires
	case "orphaned":
		it.What, it.Detail = "Orphaned client secret", r.Subject+", still in Entra"
	default:
		it.What = r.Kind
	}
	return it
}

// unmanagedOrExempt is what an expired or expiring client secret is, after
// its name: exempt, when an exemption is in force on it, which keeps its
// expiry warnings, else unmanaged.
func unmanagedOrExempt(exempt bool) string {
	if exempt {
		return ", exempt"
	}
	return ", unmanaged"
}

// keyVaultsPath is where Organization admins see the Registered vaults, and
// keyVaultConnectionsPath the Key Vault connections, under the Organization's.
const (
	keyVaultsPath           = "/key-vaults"
	keyVaultConnectionsPath = keyVaultsPath + "/connections"
)

// checkProblems is what the checks of a Registered vault found, in a word or
// two, where that tells one cause from another.
var checkProblems = map[string]string{
	string(azure.KeyVaultUnreachable):     "unreachable",
	string(azure.KeyVaultFirewall):        "firewall",
	string(azure.KeyVaultForbidden):       "lacks permissions",
	string(azure.KeyVaultWrongTenant):     "wrong Entra tenant",
	string(azure.KeyVaultConnection):      "no token",
	string(vaulthealth.ProblemNotAllowed): "vault URI not allowed",
}

// connectionItem is the line of Needs attention about a connection's, or a
// Registered vault's, problem.
func (s *Scheduler) connectionItem(t target, c dbq.ListConnectionAttentionRow) notify.DigestAttentionItem {
	it := notify.DigestAttentionItem{Name: c.Name, Detail: "Entra connection", At: c.At, AtIs: notify.AttentionSince, Danger: true}
	// Each opens its own page: an Entra connection's is its Entra tenant's,
	// and the Mail connection's the Email page, where it is. An Entra
	// connection's Key Vault token isn't on its page: the Key Vaults page shows
	// the vaults it leaves out of reach.
	page := ""
	switch {
	case c.Connection == "entra" && c.Problem == "check_failing":
		page = keyVaultsPath
	case c.Connection == "mail":
		it.Name, it.Detail, page = "Mail connection", "", "/email"
	case c.RegisteredVaultID != nil:
		it.Detail, page = "Registered vault", keyVaultsPath+"/"+c.RegisteredVaultID.String()
	case c.KeyVaultConnectionID != nil:
		it.Detail, page = "Key Vault connection", keyVaultConnectionsPath+"/"+c.KeyVaultConnectionID.String()
	case c.TenantID != nil:
		page = "/entra-tenants/" + c.TenantID.String()
	default:
		page = "/entra-tenants"
	}
	if s.baseURL != "" {
		it.URL = s.baseURL + "/o/" + t.orgSlug + page
	}
	switch c.Problem {
	case "sync_failed":
		it.What = "Sync failing"
	case "write_insufficient":
		it.What = "Can’t sync (Write mode Insufficient)"
	case "client_secret_unreadable":
		it.What = "Client secret unreadable"
	case "self_rotation_failing":
		it.What = "Self-rotation failing"
	case "client_secret_expired":
		it.What, it.AtIs = "Client secret expired", notify.AttentionExpired
	case "client_secret_expiring":
		it.What, it.AtIs, it.Danger = "Client secret expiring", notify.AttentionExpires, false
	case "check_failing":
		it.What = "Failing"
		if c.Connection == "entra" {
			// Its syncs work, but it gets no Key Vault token.
			it.What = "No Key Vault token"
		}
		if c.RegisteredVaultID != nil && c.CheckProblem != nil {
			if word, ok := checkProblems[*c.CheckProblem]; ok {
				it.What += " (" + word + ")"
			}
		}
	case "orphaned_client_secret":
		// As for an app registration's orphaned client secret, naming it,
		// so several on one connection read apart.
		it.What, it.Danger = "Orphaned client secret", false
		if it.Detail == "" {
			it.Detail = c.Subject + ", still in Entra"
		} else {
			it.Detail += ", " + c.Subject + ", still in Entra"
		}
	default:
		it.What = c.Problem
	}
	return it
}

// since is the "Since the last digest" section: how many of each kind of
// event happened in the period, once each however many events there were
// about the same thing, each count linking to where they're listed.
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
	// rotate again, count once.
	seen := map[string]bool{}
	byKind := map[notify.Kind]int{}
	teams := map[uuid.UUID]bool{}
	unclaimed, skipped := false, 0
	for _, r := range rows {
		appKey, disc, err := sinceKey(notify.Kind(r.Kind), r.Data)
		if err != nil {
			// One event Lookout can't read mustn't hold up every digest
			// after it: leave it out, and say so.
			s.log.WarnContext(ctx, "a digest leaves out a notification event it can't read",
				"organization_id", t.orgID, "digest", t.describe, "event_id", r.ID, "kind", r.Kind, "error", err)
			skipped++
			continue
		}
		// The event's own columns name the app registration exactly; the
		// data's name and link are a fallback for events recorded before
		// it had them.
		if r.AppRegistrationID != nil {
			appKey = r.AppRegistrationID.String()
		}
		if r.TeamID != nil {
			teams[*r.TeamID] = true
		} else {
			unclaimed = true
		}
		key := r.Kind + "|" + appKey + "|" + disc
		if seen[key] {
			continue
		}
		seen[key] = true
		byKind[notify.Kind(r.Kind)]++
	}

	sec := notify.DigestSection{Counts: []notify.DigestCount{}, Skipped: skipped}
	for _, k := range sinceKinds {
		if n := byKind[k.kind]; n > 0 {
			sec.Total += n
			sec.Counts = append(sec.Counts, notify.DigestCount{Label: k.count, Count: n, URL: s.sinceCountURL(t, k)})
		}
	}
	if sec.Total > 0 {
		sec.ListURL, sec.ListLabel = s.sinceListURL(t, sec.Counts, teams, unclaimed)
	}
	return sec, nil
}

// sinceCountURL is where a count of kind k in "Since the last digest"
// links: the Team's Activity, for a Team digest, or the audit log, for an
// Organization admin's Organization digest, filtered to its action and
// exactly the period; otherwise, and for what the audit log doesn't
// record, the master list filtered as near as it can be.
func (s *Scheduler) sinceCountURL(t target, k sinceKind) string {
	switch {
	case s.baseURL == "":
		return ""
	case k.action != "" && t.teamID != nil:
		return s.teamActivityURL(t) + "&" + periodFilters(t, url.Values{"action": {string(k.action)}}).Encode()
	case k.action != "" && t.admin:
		return s.auditURL(t, url.Values{"action": {string(k.action)}})
	}
	filters := url.Values{"sort": {"nextExpiry"}}
	for key, v := range k.filter {
		filters[key] = v
	}
	return s.masterListURL(t.orgSlug, t.teamID, filters)
}

// sinceListURL is where "Since the last digest" links to see everything
// it counts, and the link's label: the Team's Activity, for a Team digest;
// the audit log for the period, for an Organization admin's Organization
// digest. Otherwise the master list, filtered as closely as its filters
// fit the section: by Team, when all of the section is about one Team's
// app registrations, and by kind: claimed app registrations when every
// count is about claimed ones and none is of expiries, those with expired
// client secrets when that's all it counts, and those with orphaned client
// secrets when every count is of those found and left in Entra. When
// neither narrows it at all, the Teams page.
func (s *Scheduler) sinceListURL(t target, counts []notify.DigestCount, teams map[uuid.UUID]bool, unclaimed bool) (link, label string) {
	switch {
	case s.baseURL == "":
		return "", ""
	case t.teamID != nil:
		return s.teamActivityURL(t), "See the " + t.teamName + " Team’s Activity"
	case t.admin:
		return s.auditURL(t, url.Values{}), "See the audit log"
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
		filters.Set("hasExpiredUnmanagedClientSecrets", "true")
	case orphaned > 0 && len(counts) == 1:
		filters.Set("hasOrphanedClientSecrets", "true")
	case expired == 0 && !unclaimed:
		// An orphaned client secret on a connection's app registration,
		// which no Team can claim, isn't claimed.
		filters.Set("claimed", "true")
	}
	var teamID *uuid.UUID
	if len(teams) == 1 && !unclaimed {
		for id := range teams {
			teamID = &id
		}
	}
	if teamID == nil && len(filters) == 0 {
		return s.baseURL + "/o/" + t.orgSlug + "/teams", "Open the Teams page"
	}
	filters.Set("sort", "nextExpiry")
	return s.masterListURL(t.orgSlug, teamID, filters), masterListLabel
}

// masterListLabel is the link to the master list.
const masterListLabel = "Open the master list"

// teamURL is t's Team's page.
func (s *Scheduler) teamURL(t target) string {
	return s.baseURL + "/o/" + t.orgSlug + "/teams/" + t.teamID.String()
}

// teamActivityURL is t's Team's Activity, unfiltered.
func (s *Scheduler) teamActivityURL(t target) string {
	return s.teamURL(t) + "?tab=activity"
}

// auditURL is the Organization's audit log, filtered by filters and to
// exactly t's period.
func (s *Scheduler) auditURL(t target, filters url.Values) string {
	return s.baseURL + "/o/" + t.orgSlug + "/audit?" + periodFilters(t, filters).Encode()
}

// momentFormat is how a link writes an exact moment for the audit log's and
// Activity's since and until: UTC, to the millisecond, which browsers parse.
const momentFormat = "2006-01-02T15:04:05.000Z07:00"

// periodFilters is filters and t's period, exactly, whatever the reader's
// time zone: since its start, included, until its end, not. The audit log
// and Activity take them ahead of their whole days, from and to.
func periodFilters(t target, filters url.Values) url.Values {
	v := url.Values{}
	for k, vs := range filters {
		v[k] = vs
	}
	// The link's moments are to the millisecond, and the period's to the
	// microsecond, as an on-demand digest's ends now: since rounds down and
	// until up, so the link never leaves out what the digest counted.
	v.Set("since", t.periodStart.UTC().Truncate(time.Millisecond).Format(momentFormat))
	v.Set("until", ceilMillisecond(t.periodEnd.UTC()).Format(momentFormat))
	return v
}

// ceilMillisecond is t rounded up to the millisecond.
func ceilMillisecond(t time.Time) time.Time {
	if down := t.Truncate(time.Millisecond); down.Before(t) {
		return down.Add(time.Millisecond)
	}
	return t
}

// skippedURL is where the people t goes to can see the events it couldn't
// read: a Team digest's Team members, the Team's Activity; an Organization
// admin, the audit log. Anyone else can open neither, so it's empty for
// them, as it is without a base URL.
func (s *Scheduler) skippedURL(t target) string {
	switch {
	case s.baseURL == "":
		return ""
	case t.teamID != nil:
		return s.teamActivityURL(t)
	case t.admin:
		return s.baseURL + "/o/" + t.orgSlug + "/audit"
	}
	return ""
}

// sinceKey is what identifies what an event of kind k, with data raw, is
// about, so a digest counts it once: its app registration, as the event's
// data names it, and what within it.
func sinceKey(k notify.Kind, raw []byte) (app, disc string, err error) {
	appKey := func(name, url string) string { return cmp.Or(url, name) }
	switch k {
	case notify.KindRotated:
		var d notify.RotatedData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", "", err
		}
		return appKey(d.AppRegistrationName, d.AppRegistrationURL), d.NewKeyID, nil
	case notify.KindDeleted:
		var d notify.DeletedData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", "", err
		}
		return appKey(d.AppRegistrationName, d.AppRegistrationURL), d.KeyID, nil
	case notify.KindRotationFailed:
		var d notify.RotationFailedData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", "", err
		}
		return appKey(d.AppRegistrationName, d.AppRegistrationURL), d.VaultURI + "|" + d.KeyVaultSecretName, nil
	case notify.KindExpired, notify.KindExpiredCleanedUp:
		var d notify.UnmanagedClientSecretData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", "", err
		}
		return appKey(d.AppRegistrationName, d.AppRegistrationURL), d.KeyID, nil
	case notify.KindBrokenBinding:
		var d notify.BrokenBindingData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", "", err
		}
		return appKey(d.AppRegistrationName, d.AppRegistrationURL), d.MissingKeyID, nil
	case notify.KindDeletedInEntra:
		var d notify.DeletedInEntraData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", "", err
		}
		return appKey(d.AppRegistrationName, d.AppRegistrationURL), "", nil
	case notify.KindOrphanReported, notify.KindOrphanDeleted:
		var d notify.OrphanData
		if err := json.Unmarshal(raw, &d); err != nil {
			return "", "", err
		}
		return appKey(d.AppRegistrationName, d.AppRegistrationURL), d.KeyID, nil
	}
	return "", "", fmt.Errorf("a digest doesn't count %s events", k)
}

// upcoming is the "Coming up before the next digest" section: how many
// scheduled rotations, cleanups and unmanaged expiries are due before t's
// next send time, each linking to the master list filtered to match.
func (s *Scheduler) upcoming(ctx context.Context, q *dbq.Queries, t target, now time.Time) (notify.DigestSection, error) {
	threshold, err := builtinThresholdDays()
	if err != nil {
		return notify.DigestSection{}, err
	}
	// Each query returns its first row only: with how many there are in
	// all, and the latest expiry among them.
	type found struct {
		total  int
		latest time.Time
	}
	var counts [3]found
	rotations, err := q.ListUpcomingRotations(ctx, dbq.ListUpcomingRotationsParams{
		OrganizationID: t.orgID, TeamID: t.teamID, Until: t.nextAt, BuiltinThresholdDays: threshold, MaxRows: 1,
	})
	if err != nil {
		return notify.DigestSection{}, fmt.Errorf("list upcoming rotations: %w", err)
	}
	if len(rotations) > 0 {
		counts[0] = found{int(rotations[0].Total), rotations[0].LatestEndAt}
	}
	cleanups, err := q.ListUpcomingCleanups(ctx, dbq.ListUpcomingCleanupsParams{
		OrganizationID: t.orgID, TeamID: t.teamID, Until: t.nextAt, BuiltinGracePeriodDays: rotationpolicy.BuiltinGracePeriodDays, MaxRows: 1,
	})
	if err != nil {
		return notify.DigestSection{}, fmt.Errorf("list upcoming cleanups: %w", err)
	}
	if len(cleanups) > 0 {
		counts[1] = found{int(cleanups[0].Total), cleanups[0].LatestEndAt}
	}
	expiries, err := q.ListUpcomingExpiries(ctx, dbq.ListUpcomingExpiriesParams{
		OrganizationID: t.orgID, TeamID: t.teamID, Now: now, Until: t.nextAt, MaxRows: 1,
	})
	if err != nil {
		return notify.DigestSection{}, fmt.Errorf("list upcoming expiries: %w", err)
	}
	if len(expiries) > 0 {
		counts[2] = found{int(expiries[0].Total), expiries[0].LatestEndAt}
	}

	// The master list of app registrations with a client secret that
	// expires by the latest of these: each one's client secret expires by
	// then.
	within := func(latest time.Time) string {
		days := int(math.Ceil(latest.Sub(now).Hours() / 24))
		return strconv.Itoa(max(1, min(days, 3650)))
	}
	sec := notify.DigestSection{Counts: []notify.DigestCount{}}
	var latest time.Time
	for i, c := range upcomingCounts {
		f := counts[i]
		if f.total == 0 {
			continue
		}
		sec.Total += f.total
		latest = later(latest, f.latest)
		filters := url.Values{c.within: {within(f.latest)}, "sort": {"nextExpiry"}}
		for k, v := range c.filter {
			filters[k] = v
		}
		sec.Counts = append(sec.Counts, notify.DigestCount{Label: c.count, Count: f.total, URL: s.masterListURL(t.orgSlug, t.teamID, filters)})
	}
	if sec.Total > 0 {
		sec.ListURL = s.masterListURL(t.orgSlug, t.teamID, url.Values{"expiringWithinDays": {within(latest)}, "sort": {"nextExpiry"}})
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

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
