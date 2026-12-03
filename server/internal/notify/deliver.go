package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
)

// Recipient is a person an event goes to.
type Recipient struct {
	Address string
	// AccountID is the person's Account, when the resolver knows it. Two
	// recipients with the same Account are the same person, whatever
	// their addresses.
	AccountID *uuid.UUID
	// Reason is why the path that found them reaches them, which the
	// email's footer says.
	Reason Reason
	// TeamID is the Team whose path found them, if it's a Team's: its
	// members (TeamMembers), the extra addresses its Team owners added to
	// one of its Rotation bindings (ExplicitAddresses), or its own extra
	// addresses (TeamExtraAddresses). A Team member's Opt-out removes them
	// from these paths only (Deliverer).
	TeamID *uuid.UUID
	// OptedOut is whether the recipient opted out of this path's email
	// for the event's group, as the resolver read it: an Organization
	// admin's Opt-out of the group of Organization admin email
	// (OrganizationAdmins). The Deliverer drops such a recipient before
	// Dedupe, so their other paths still reach them, and after it has read
	// who may be told a binding's vault (mayKnowVault).
	OptedOut bool
}

// Resolver finds some of an event's recipients. Each recipient path, such
// as explicit addresses, a Team's members or Subscribers, is a Resolver.
// Several may name the same person; the Deliverer keeps one.
type Resolver interface {
	Resolve(ctx context.Context, ev dbq.NotificationEvent) ([]Recipient, error)
}

// ExplicitAddresses resolves the addresses an event names, such as an
// Invitation's, with the reason its kind names them for (explicitReason).
// An event that goes to a Team's members names its Rotation bindings'
// extra addresses, which are that Team's path.
type ExplicitAddresses struct{}

// Resolve implements Resolver.
func (ExplicitAddresses) Resolve(_ context.Context, ev dbq.NotificationEvent) ([]Recipient, error) {
	reason := Reason{Kind: explicitReason(Kind(ev.Kind), ev.Data)}
	if reason.Kind == ReasonTeamRecipient || reason.Kind == ReasonRequester || reason.Kind == ReasonTeamAddress {
		reason.TeamName = explicitTeamName(ev.Data)
	}
	out := make([]Recipient, 0, len(ev.Addresses))
	for _, a := range ev.Addresses {
		out = append(out, Recipient{Address: a, Reason: reason, TeamID: ev.ToTeamMembersOf})
	}
	return out, nil
}

// OrganizationAdmins resolves every Organization admin of the event's
// Organization, if the event goes to them (Event.OrganizationAdmins), each
// marked OptedOut if they have an Opt-out of the event's group of
// Organization admin email (AdminGroupOf).
type OrganizationAdmins struct {
	Q *dbq.Queries
}

// Resolve implements Resolver.
func (r OrganizationAdmins) Resolve(ctx context.Context, ev dbq.NotificationEvent) ([]Recipient, error) {
	if !ev.ToOrganizationAdmins {
		return nil, nil
	}
	rows, err := r.Q.ListOrganizationAdminRecipients(ctx, dbq.ListOrganizationAdminRecipientsParams{
		OrganizationID: ev.OrganizationID, EmailGroup: string(AdminGroupOf(Kind(ev.Kind))),
	})
	if err != nil {
		return nil, fmt.Errorf("list Organization admins: %w", err)
	}
	out := make([]Recipient, len(rows))
	for i, row := range rows {
		out[i] = Recipient{Address: row.Address, AccountID: &row.ID, Reason: Reason{Kind: ReasonOrganizationAdmin}, OptedOut: row.OptedOut}
	}
	return out, nil
}

// TeamOwners resolves the Team owners of the Team the event names
// (Event.TeamOwnersOf), in the event's own Organization only. A Team
// deleted since the event was recorded has none.
type TeamOwners struct {
	Q *dbq.Queries
}

// Resolve implements Resolver.
func (r TeamOwners) Resolve(ctx context.Context, ev dbq.NotificationEvent) ([]Recipient, error) {
	if ev.ToTeamOwnersOf == nil {
		return nil, nil
	}
	rows, err := r.Q.ListTeamOwnerRecipients(ctx, dbq.ListTeamOwnerRecipientsParams{OrganizationID: ev.OrganizationID, TeamID: *ev.ToTeamOwnersOf})
	if err != nil {
		return nil, fmt.Errorf("list Team owners: %w", err)
	}
	out := make([]Recipient, len(rows))
	for i, row := range rows {
		out[i] = Recipient{Address: row.Address, AccountID: &row.ID, Reason: Reason{Kind: ReasonTeamOwner, TeamName: row.TeamName}}
	}
	return out, nil
}

// TeamMembers resolves every Team member, Team owners included, of the
// Team the event names (Event.TeamMembersOf), in the event's own
// Organization only. A Team deleted since the event was recorded has none.
type TeamMembers struct {
	Q *dbq.Queries
}

// Resolve implements Resolver.
func (r TeamMembers) Resolve(ctx context.Context, ev dbq.NotificationEvent) ([]Recipient, error) {
	if ev.ToTeamMembersOf == nil {
		return nil, nil
	}
	rows, err := r.Q.ListTeamMemberRecipients(ctx, dbq.ListTeamMemberRecipientsParams{OrganizationID: ev.OrganizationID, TeamID: *ev.ToTeamMembersOf})
	if err != nil {
		return nil, fmt.Errorf("list Team members: %w", err)
	}
	out := make([]Recipient, len(rows))
	for i, row := range rows {
		out[i] = Recipient{Address: row.Address, AccountID: &row.ID, Reason: Reason{Kind: ReasonTeamMember, TeamName: row.TeamName}, TeamID: ev.ToTeamMembersOf}
	}
	return out, nil
}

// Subscribers resolves the Subscribers whose Subscriptions match the
// event, matched as it's delivered, in the event's own Organization only:
// the Account of each matching Subscription, while it's an Organization
// member. Only events about an app registration (Event.AppRegistrationID)
// of a kind in SubscribableKinds can match.
type Subscribers struct {
	Q *dbq.Queries
}

// Resolve implements Resolver.
func (r Subscribers) Resolve(ctx context.Context, ev dbq.NotificationEvent) ([]Recipient, error) {
	if ev.AppRegistrationID == nil {
		return nil, nil
	}
	rows, err := r.Q.ListSubscriberRecipients(ctx, ev.ID)
	if err != nil {
		return nil, fmt.Errorf("match Subscriptions: %w", err)
	}
	// The reason never says what the Subscription matches.
	out := make([]Recipient, len(rows))
	for i, row := range rows {
		out[i] = Recipient{Address: row.Address, AccountID: &row.ID, Reason: Reason{Kind: ReasonSubscription}}
	}
	return out, nil
}

// TeamExtraAddresses resolves the extra addresses of the Team the event
// names (Event.TeamMembersOf) that receive the event's group (GroupOf), in
// the event's own Organization only. A kind in no group reaches none, and
// neither does an address that is now one of the Team's members' email or
// UPN: the member path reaches them, under their own choices.
type TeamExtraAddresses struct {
	Q *dbq.Queries
}

// Resolve implements Resolver.
func (r TeamExtraAddresses) Resolve(ctx context.Context, ev dbq.NotificationEvent) ([]Recipient, error) {
	group := GroupOf(Kind(ev.Kind))
	if ev.ToTeamMembersOf == nil || group == GroupNone {
		return nil, nil
	}
	rows, err := r.Q.ListTeamExtraAddressRecipients(ctx, dbq.ListTeamExtraAddressRecipientsParams{
		OrganizationID: ev.OrganizationID, TeamID: *ev.ToTeamMembersOf, EmailGroup: string(group),
	})
	if err != nil {
		return nil, fmt.Errorf("list the Team's extra addresses: %w", err)
	}
	out := make([]Recipient, len(rows))
	for i, row := range rows {
		out[i] = Recipient{Address: row.Address, Reason: Reason{Kind: ReasonTeamAddress, TeamName: row.TeamName}, TeamID: ev.ToTeamMembersOf}
	}
	return out, nil
}

// OrganizationAdminExtraAddresses resolves Organization admin email's extra
// addresses that receive the event's group of it (AdminGroupOf), if the
// event goes to Organization admins (Event.OrganizationAdmins), in the
// event's own Organization only. An address that is now an Organization
// admin's email or UPN gets nothing this way: the Organization admin path
// reaches them, under their own choices.
type OrganizationAdminExtraAddresses struct {
	Q *dbq.Queries
}

// Resolve implements Resolver.
func (r OrganizationAdminExtraAddresses) Resolve(ctx context.Context, ev dbq.NotificationEvent) ([]Recipient, error) {
	group := AdminGroupOf(Kind(ev.Kind))
	if !ev.ToOrganizationAdmins || group == GroupNone {
		return nil, nil
	}
	rows, err := r.Q.ListOrganizationAdminExtraAddressRecipients(ctx, dbq.ListOrganizationAdminExtraAddressRecipientsParams{
		OrganizationID: ev.OrganizationID, EmailGroup: string(group),
	})
	if err != nil {
		return nil, fmt.Errorf("list Organization admin email's extra addresses: %w", err)
	}
	out := make([]Recipient, len(rows))
	for i, address := range rows {
		out[i] = Recipient{Address: address, Reason: Reason{Kind: ReasonOrganizationAdminAddress}}
	}
	return out, nil
}

// Resolvers returns every recipient path Lookout has: explicit addresses,
// Organization admins, Team owners, Team members, Subscribers, Team extra
// addresses and Organization admin email's extra addresses. The api and
// worker commands deliver through them. A person on several paths gets the
// first one's reason, so an extra address that another path also reaches,
// such as a Rotation binding's extra address, gets that path's: a mailbox
// on a Team's list and Organization admin email's gets one email, with the
// Team's footer.
func Resolvers(pool *pgxpool.Pool) []Resolver {
	q := dbq.New(pool)
	return []Resolver{
		ExplicitAddresses{}, OrganizationAdmins{Q: q}, TeamOwners{Q: q}, TeamMembers{Q: q}, Subscribers{Q: q},
		TeamExtraAddresses{Q: q}, OrganizationAdminExtraAddresses{Q: q},
	}
}

// AddressDomain is the domain of an email address, the part after its last
// @, ignoring case as mailboxes' domains do.
func AddressDomain(address string) string {
	a := addressKey(address)
	return a[strings.LastIndex(a, "@")+1:]
}

// addressKey identifies a person by address: mailboxes ignore case.
func addressKey(address string) string {
	return strings.ToLower(strings.TrimSpace(address))
}

// Dedupe keeps the first recipient for each person, in order, and so the
// first path's reason. Two recipients are the same person if they share an
// Account or an address, ignoring case, directly or through other
// recipients.
func Dedupe(rs []Recipient) []Recipient {
	// Union-find over the recipients' indexes: each set is one person.
	parent := make([]int, len(rs))
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		// The earlier recipient stays the root, so it's the one kept.
		if ra < rb {
			parent[rb] = ra
		} else if rb < ra {
			parent[ra] = rb
		}
	}
	byAddress := map[string]int{}
	byAccount := map[uuid.UUID]int{}
	for i, r := range rs {
		parent[i] = i
		key := addressKey(r.Address)
		if key == "" {
			continue
		}
		if j, ok := byAddress[key]; ok {
			union(j, i)
		} else {
			byAddress[key] = i
		}
		if r.AccountID != nil {
			if j, ok := byAccount[*r.AccountID]; ok {
				union(j, i)
			} else {
				byAccount[*r.AccountID] = i
			}
		}
	}
	var out []Recipient
	for i, r := range rs {
		if addressKey(r.Address) != "" && find(i) == i {
			out = append(out, r)
		}
	}
	return out
}

// withoutOptOuts is rs without the paths that reach someone who opted out
// of them for the event's group:
//
//   - The Organization admin path to an Organization admin who opted out of
//     the event's group of Organization admin email (AdminGroupOf), which
//     OrganizationAdmins marks OptedOut. An extra address of Organization
//     admin email that is an Organization admin's email or UPN reaches no
//     one already (OrganizationAdminExtraAddresses).
//   - The Team paths that reach a Team member who opted out of the event's
//     group (GroupOf) for the event's Team: the member themselves on the
//     members path, and any extra address on one of the Team's Rotation
//     bindings that is their email or UPN, ignoring case, so a Team owner
//     can't override a member's choice by listing their address.
//
// It leaves every other path to them: their own Subscriptions, the
// Organization admin path for a Team's Opt-out and a Team's paths for an
// Organization admin's, the Team owner path, and explicit addresses of
// events that don't go to a Team's members, such as a Team digest someone
// sends to themselves.
func (d *Deliverer) withoutOptOuts(ctx context.Context, ev dbq.NotificationEvent, rs []Recipient) ([]Recipient, error) {
	if slices.ContainsFunc(rs, func(r Recipient) bool { return r.OptedOut }) {
		rs = slices.DeleteFunc(slices.Clone(rs), func(r Recipient) bool { return r.OptedOut })
	}
	group := GroupOf(Kind(ev.Kind))
	if group == GroupNone || ev.ToTeamMembersOf == nil {
		return rs, nil
	}
	team := *ev.ToTeamMembersOf
	onTeamPath := func(r Recipient) bool { return r.TeamID != nil && *r.TeamID == team }
	if !slices.ContainsFunc(rs, onTeamPath) {
		return rs, nil
	}
	rows, err := d.q.ListTeamEmailOptOuts(ctx, dbq.ListTeamEmailOptOutsParams{
		OrganizationID: ev.OrganizationID, TeamID: team, EmailGroup: string(group),
	})
	if err != nil {
		return nil, fmt.Errorf("read the Opt-outs of notification event %s: %w", ev.ID, err)
	}
	if len(rows) == 0 {
		return rs, nil
	}
	accounts := map[uuid.UUID]bool{}
	addresses := map[string]bool{}
	for _, row := range rows {
		accounts[row.ID] = true
		for _, a := range []*string{row.Email, row.Upn} {
			if a != nil && addressKey(*a) != "" {
				addresses[addressKey(*a)] = true
			}
		}
	}
	out := make([]Recipient, 0, len(rs))
	for _, r := range rs {
		if onTeamPath(r) && ((r.AccountID != nil && accounts[*r.AccountID]) || addresses[addressKey(r.Address)]) {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// withinAllowedDomains is rs without the extra addresses outside the
// Organization's Allowed domains (AllowedDomains): a Rotation binding's
// (ReasonTeamRecipient), a Team's (ReasonTeamAddress), the Organization
// digest's (ReasonOrganizationDigestAddress) and Organization admin
// email's (ReasonOrganizationAdminAddress), first notices included.
// Package extraaddress refuses such an address when it's added; this
// checks again as Lookout sends, so removing a domain stops the email to
// addresses in it at once. It runs before Dedupe, so a person a blocked
// extra address names still gets the email by any other path, with that
// path's reason.
func (d *Deliverer) withinAllowedDomains(ctx context.Context, log *slog.Logger, ev dbq.NotificationEvent, rs []Recipient) ([]Recipient, error) {
	if !slices.ContainsFunc(rs, isExtraAddress) {
		return rs, nil
	}
	allowed, err := ReadAllowedDomains(ctx, d.q, ev.OrganizationID)
	if err != nil {
		return nil, fmt.Errorf("notification event %s: %w", ev.ID, err)
	}
	out := make([]Recipient, 0, len(rs))
	for _, r := range rs {
		if isExtraAddress(r) && !allowed.Allows(r.Address) {
			log.InfoContext(ctx, "not emailing an extra address outside the Organization's Allowed domains", "recipient", r.Address, "reason", r.Reason.Kind)
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// isExtraAddress reports whether r is an extra address: one a Team owner
// or an Organization admin added for a mailbox with no Account, which only
// the Allowed domains let Lookout email.
func isExtraAddress(r Recipient) bool {
	switch r.Reason.Kind {
	case ReasonTeamRecipient, ReasonTeamAddress, ReasonOrganizationDigestAddress, ReasonOrganizationAdminAddress:
		return true
	}
	return false
}

// mayKnowVault is who, by address, may be told which vault a Rotation
// binding is on, and so why its rotation failed, which may name its
// Registered vault (ADR-0013): Organization admins, the members of the Team
// the event goes to, the extra addresses that Team chose, and Organization
// admin email's extra addresses, which an Organization admin chose to read
// what Organization admins read, of those that resolved found. Anyone else
// an event reaches, such as by a Subscription, may not.
//
// It goes by who they are, not by the path their email takes: an Opt-out, or
// the order of the paths, can leave a Team member, or an Organization
// admin, only their own Subscription. So it reads the paths of people with
// an Account before Opt-outs (resolved), and extra addresses as they're
// emailed (reached): one that gets nothing of the Team's isn't told by
// another path either. Every path of an Account's has the same address:
// its email, or else its UPN.
func mayKnowVault(resolved, reached []Recipient) map[string]bool {
	keys := map[string]bool{}
	for _, r := range resolved {
		switch r.Reason.Kind {
		case ReasonOrganizationAdmin, ReasonTeamOwner, ReasonTeamMember:
			keys[addressKey(r.Address)] = true
		}
	}
	for _, r := range reached {
		switch r.Reason.Kind {
		case ReasonTeamRecipient, ReasonTeamAddress, ReasonOrganizationAdminAddress:
			keys[addressKey(r.Address)] = true
		}
	}
	return keys
}

// Deliverer delivers recorded events.
type Deliverer struct {
	// PublicBaseURL is LOOKOUT_PUBLIC_BASE_URL. Every email's footer links
	// to Lookout and to the Organization's Notifications page under it;
	// without it, the footer has no links.
	PublicBaseURL string

	q         *dbq.Queries
	conns     Connections
	mailer    mail.Mailer
	resolvers []Resolver
	log       *slog.Logger
}

// NewDeliverer returns a Deliverer that sends through mailer with each
// Organization's Mail connection from conns, to the recipients resolvers
// find. With no resolvers it uses ExplicitAddresses.
func NewDeliverer(pool *pgxpool.Pool, conns Connections, mailer mail.Mailer, log *slog.Logger, resolvers ...Resolver) *Deliverer {
	if len(resolvers) == 0 {
		resolvers = []Resolver{ExplicitAddresses{}}
	}
	if log == nil {
		log = discardLogger
	}
	return &Deliverer{q: dbq.New(pool), conns: conns, mailer: mailer, resolvers: resolvers, log: log}
}

// ErrRetry means some recipients couldn't be reached this time and will be
// tried again.
var ErrRetry = errors.New("some notification emails couldn't be sent and will be retried")

// InterruptedAfter is how long a delivery can stay claimed (status
// sending) before a later attempt decides the attempt that claimed it was
// interrupted. Sending one email takes well under a minute.
const InterruptedAfter = 15 * time.Minute

// credentials are a Mail connection, or why there isn't a usable one.
type credentials struct {
	conn mail.Connection
	err  error
	// timeout bounds each send through conn, for a person who waits on it.
	// If it's zero, only the mailer's own timeouts do.
	timeout time.Duration
}

// Deliver sends an event's emails that haven't been sent. Each recipient
// gets one delivery row. Each send first claims the row (status sending),
// so a row is sent at most once per claim, and a claim is never repeated:
// a row an interrupted attempt left claimed may have been sent, so it's
// marked unknown, not sent again. Delivery is therefore at most once, not
// exactly once, and Deliver is safe to repeat.
//
// Deliver returns ErrRetry if a recipient failed in a way that might pass,
// unless final is set, in which case it gives up on them. It returns other
// errors, which River also retries, when it can't read or record state,
// including the Mail connection. A failure that won't pass, such as no Mail
// connection or a client secret the master key can't decrypt, fails the
// recipient at once.
func (d *Deliverer) Deliver(ctx context.Context, eventID uuid.UUID, final bool) error {
	return d.deliver(ctx, eventID, final, nil)
}

// deliver is Deliver, with the Mail connection already read if creds isn't
// nil.
func (d *Deliverer) deliver(ctx context.Context, eventID uuid.UUID, final bool, creds *credentials) error {
	ev, err := d.q.GetNotificationEvent(ctx, eventID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Its Organization was deleted, or the event was purged.
		return nil
	}
	if err != nil {
		return fmt.Errorf("read notification event %s: %w", eventID, err)
	}
	log := d.log.With("event_id", ev.ID, "organization_id", ev.OrganizationID, "kind", ev.Kind)

	var all []Recipient
	for _, r := range d.resolvers {
		rs, err := r.Resolve(ctx, ev)
		if err != nil {
			return fmt.Errorf("resolve recipients of notification event %s: %w", ev.ID, err)
		}
		all = append(all, rs...)
	}
	// Opt-outs come out before Dedupe: Dedupe keeps one path for each
	// person, and dropping that one afterwards would also drop the email
	// another path, such as their own Subscription, asked for.
	resolved := all
	all, err = d.withoutOptOuts(ctx, ev, all)
	if err != nil {
		return err
	}
	all, err = d.withinAllowedDomains(ctx, log, ev, all)
	if err != nil {
		return err
	}
	for _, r := range Dedupe(all) {
		if err := d.q.InsertNotificationDelivery(ctx, dbq.InsertNotificationDeliveryParams{
			EventID:        ev.ID,
			OrganizationID: ev.OrganizationID,
			Recipient:      strings.TrimSpace(r.Address),
			RecipientKey:   addressKey(r.Address),
			Reason:         nonEmpty(string(r.Reason.Kind)),
			ReasonTeam:     nonEmpty(r.Reason.TeamName),
		}); err != nil {
			return fmt.Errorf("record a delivery of notification event %s: %w", ev.ID, err)
		}
	}

	// An earlier attempt that claimed a delivery and never finished may
	// have sent it. On the last attempt, give up on every such delivery;
	// before then, only on those claimed long enough ago.
	var olderThan *int32
	if !final {
		secs := int32(InterruptedAfter / time.Second)
		olderThan = &secs
	}
	unknown, err := d.q.MarkInterruptedDeliveriesUnknown(ctx, dbq.MarkInterruptedDeliveriesUnknownParams{EventID: ev.ID, ClaimedSecsAgo: olderThan})
	if err != nil {
		return fmt.Errorf("check for interrupted deliveries of notification event %s: %w", ev.ID, err)
	}
	for _, id := range unknown {
		log.WarnContext(ctx, "an earlier attempt was interrupted while sending a notification email; not sending it again", "delivery_id", id)
	}

	retry, err := d.sendPending(ctx, log, ev, mayKnowVault(resolved, all), final, creds)
	if err != nil {
		return err
	}
	if !final {
		// Deliveries claimed too recently to call interrupted wait for a
		// later attempt.
		claimed, err := d.q.CountSendingDeliveries(ctx, ev.ID)
		if err != nil {
			return fmt.Errorf("count claimed deliveries of notification event %s: %w", ev.ID, err)
		}
		retry = retry || claimed > 0
	}
	if retry {
		return ErrRetry
	}
	return nil
}

// sendPending claims and sends each pending delivery of ev, telling only
// those in knowVault why a rotation failed (mayKnowVault). It reports
// whether any should be retried.
func (d *Deliverer) sendPending(ctx context.Context, log *slog.Logger, ev dbq.NotificationEvent, knowVault map[string]bool, final bool, creds *credentials) (bool, error) {
	pending, err := d.q.ListPendingDeliveries(ctx, ev.ID)
	if err != nil {
		return false, fmt.Errorf("list deliveries of notification event %s: %w", ev.ID, err)
	}
	if len(pending) == 0 {
		return false, nil
	}

	if creds == nil {
		conn, err := d.conns.Credentials(ctx, ev.OrganizationID)
		creds = &credentials{conn: conn, err: err}
	}
	connErr := creds.err
	switch {
	case connErr == nil:
	case errors.Is(connErr, mailconn.ErrNotConfigured):
		connErr = mail.Permanent(errors.New("this Organization has no Mail connection: an Organization admin must set one up before Lookout can send email"))
	case errors.Is(connErr, secretbox.ErrOpen):
		connErr = mail.Permanent(connErr)
	default:
		// Such as the database being unreachable: River retries the job.
		return false, fmt.Errorf("read the Mail connection of notification event %s: %w", ev.ID, connErr)
	}

	// The footer links to the Organization's Notifications page by its
	// slug as it is now, and tells extra addresses to write to its
	// Notification contact as it is now. An Organization deleted meanwhile
	// takes its events with it, so it has none only in a race; the footer
	// then links to the Account page.
	org, err := d.q.GetOrganizationFooter(ctx, ev.OrganizationID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("read the Organization of notification event %s: %w", ev.ID, err)
	}

	// Outcomes are recorded even if ctx is cancelled mid-send, by a client
	// disconnecting or a job timeout, so no row is left claimed: each within
	// RecordTimeout of its own, so that a job still recording isn't rescued.
	retry, sent := false, false
	defer func() {
		// Email went out through the Mail connection, so its client secret
		// decrypts: it no longer needs attention for that.
		if sent {
			rec, cancel := context.WithTimeout(context.WithoutCancel(ctx), RecordTimeout)
			defer cancel()
			if err := d.q.ClearMailConnectionUnreadableOf(rec, ev.OrganizationID); err != nil {
				log.WarnContext(ctx, "couldn't clear the Mail connection's unreadable mark", "error", err)
			}
		}
	}()
	for _, dl := range pending {
		if _, err := d.q.ClaimDelivery(ctx, dl.ID); errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return false, fmt.Errorf("claim a delivery of notification event %s: %w", ev.ID, err)
		}
		subject, err := d.send(ctx, creds.conn, connErr, creds.timeout, ev, org, dl, knowVault[dl.RecipientKey])
		if err == nil {
			rec, cancel := context.WithTimeout(context.WithoutCancel(ctx), RecordTimeout)
			markErr := d.q.MarkDeliverySent(rec, dbq.MarkDeliverySentParams{ID: dl.ID, Subject: subject})
			cancel()
			if markErr != nil {
				return false, fmt.Errorf("record a sent notification email: %w", markErr)
			}
			log.InfoContext(ctx, "sent a notification email", "delivery_id", dl.ID, "recipient", dl.Recipient)
			sent = true
			continue
		}
		status := StatusFailed
		if !mail.IsPermanent(err) && !final {
			status, retry = StatusPending, true
		}
		rec, cancel := context.WithTimeout(context.WithoutCancel(ctx), RecordTimeout)
		markErr := d.q.MarkDeliveryFailedAttempt(rec, dbq.MarkDeliveryFailedAttemptParams{
			ID: dl.ID, Subject: subject, Status: status, LastError: err.Error(),
		})
		cancel()
		if markErr != nil {
			return false, fmt.Errorf("record a failed notification email: %w", markErr)
		}
		log.WarnContext(ctx, "couldn't send a notification email", "delivery_id", dl.ID, "recipient", dl.Recipient,
			"will_retry", status == StatusPending, "error", err)
	}
	return retry, nil
}

// send renders the event, of the Organization org, for one delivery and
// sends it, returning the subject it rendered. Its Message-ID comes from
// the delivery's ID, and its footer's reason from the delivery's. A Team
// member's Needs attention email says whether they're a Team owner of the
// Team, as they are now. knowsVault is whether they may be told why a
// rotation failed, as of now too. A positive timeout bounds the send itself.
func (d *Deliverer) send(ctx context.Context, conn mail.Connection, connErr error, timeout time.Duration, ev dbq.NotificationEvent, org dbq.GetOrganizationFooterRow, dl dbq.NotificationDelivery, knowsVault bool) (string, error) {
	reason := deliveryReason(dl)
	sc := sendContext{BaseURL: d.PublicBaseURL, OrgSlug: org.Slug, WithholdError: !knowsVault}
	if org.NotificationContact != nil {
		sc.Contact = *org.NotificationContact
	}
	if ev.ToTeamMembersOf != nil && reason.Kind == ReasonTeamMember {
		sc.TeamID = ev.ToTeamMembersOf.String()
		if GroupOf(Kind(ev.Kind)) == GroupAttention {
			owner, err := d.q.IsTeamOwnerAddress(ctx, dbq.IsTeamOwnerAddressParams{
				OrganizationID: ev.OrganizationID, TeamID: *ev.ToTeamMembersOf, RecipientKey: dl.RecipientKey,
			})
			if err != nil {
				return "", fmt.Errorf("check whether %s is a Team owner: %w", dl.Recipient, err)
			}
			sc.TeamOwner = owner
		}
	}
	msg, err := render(Kind(ev.Kind), ev.Data, dl.Recipient, reason, sc, time.Now())
	if err != nil {
		return "", mail.Permanent(err)
	}
	if connErr != nil {
		return msg.Subject, connErr
	}
	msg.ID = "lookout-delivery-" + dl.ID.String()
	if timeout <= 0 {
		return msg.Subject, d.mailer.Send(ctx, conn, msg)
	}
	sendCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err = d.mailer.Send(sendCtx, conn, msg)
	// Only the error tells whether an answer came: the deadline can also pass
	// while the rest of one, such as a refusal, is read.
	if errors.Is(err, context.DeadlineExceeded) && sendCtx.Err() != nil && ctx.Err() == nil {
		err = fmt.Errorf("no answer within %s, so the email may still arrive: check that Lookout can reach login.microsoftonline.com and graph.microsoft.com, then try again: %w", timeout, err)
	}
	return msg.Subject, err
}

// deliveryReason is the reason recorded with a delivery.
func deliveryReason(dl dbq.NotificationDelivery) Reason {
	var r Reason
	if dl.Reason != nil {
		r.Kind = ReasonKind(*dl.Reason)
	}
	if dl.ReasonTeam != nil {
		r.TeamName = *dl.ReasonTeam
	}
	return r
}

// nonEmpty is s, or nil if it's empty.
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
