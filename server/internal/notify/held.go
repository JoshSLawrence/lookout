package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// A bulk action must not turn into a hundred emails (bulk-actions.md §8.7).
// Each of its rows records its events as one action would, with the bulk
// action's ID (Event.BulkActionID), and Record holds them. Once the bulk
// action ends or stops, SendHeld sends them: the events of one kind, for the
// same recipients and saying the same but for the app registration each is
// about, as one email that lists them; the rest each as it is.

// merger merges the held events of one kind into one email.
type merger struct {
	// key is what an event says but for the app registration it's about:
	// events with the same key, kind and recipients merge.
	key func(raw []byte) (string, error)
	// merge is one event's data that says what each of raws says, about
	// all their app registrations.
	merge func(raws [][]byte) (any, error)
}

// mergers are the kinds whose held events merge, and how.
var mergers = map[Kind]merger{
	KindClaimRequestSubmitted: mergerOf(func(d *ClaimRequestSubmittedData) string {
		name := d.AppRegistrationName
		d.AppRegistrationName = ""
		return name
	}),
	KindClaimRequestDecided: mergerOf(func(d *ClaimRequestDecidedData) string {
		name := d.AppRegistrationName
		d.AppRegistrationName, d.AppRegistrationURL = "", ""
		return name
	}),
}

// hasAppRegistrations is the data of a kind whose emails can be about
// several app registrations.
type hasAppRegistrations interface {
	setAppRegistrations(names []string)
}

func (a *appRegistrations) setAppRegistrations(names []string) {
	a.Count = len(names)
	a.AppRegistrations = names[:min(len(names), MaxListedAppRegistrations)]
}

// mergerOf merges the held events of a kind whose data is T: cut takes from
// an event's data the app registration it's about, leaving what the email
// says of every one.
func mergerOf[T any, P interface {
	*T
	hasAppRegistrations
}](cut func(P) string) merger {
	decode := func(raw []byte) (P, string, error) {
		d := P(new(T))
		if err := json.Unmarshal(raw, d); err != nil {
			return nil, "", fmt.Errorf("decode a held notification: %w", err)
		}
		return d, cut(d), nil
	}
	return merger{
		key: func(raw []byte) (string, error) {
			d, _, err := decode(raw)
			if err != nil {
				return "", err
			}
			b, err := json.Marshal(d)
			return string(b), err
		},
		merge: func(raws [][]byte) (any, error) {
			var out P
			names := make([]string, 0, len(raws))
			for _, raw := range raws {
				d, name, err := decode(raw)
				if err != nil {
					return nil, err
				}
				if out == nil {
					out = d
				}
				names = append(names, name)
			}
			out.setAppRegistrations(names)
			return out, nil
		},
	}
}

// heldGroup is held events that go out as one email, or, without merge,
// each as it is.
type heldGroup struct {
	events []dbq.NotificationEvent
	merge  *merger
}

// groupHeld groups held events, in the order of each group's first: those
// of a kind that merges, for the same recipients, and about no one app
// registration that Subscriptions match on, saying the same but for the app
// registration, are one group; any other is a group of its own.
func groupHeld(held []dbq.NotificationEvent) ([]heldGroup, error) {
	var groups []heldGroup
	at := map[string]int{}
	for _, ev := range held {
		m, ok := mergers[Kind(ev.Kind)]
		if !ok || ev.AppRegistrationID != nil {
			groups = append(groups, heldGroup{events: []dbq.NotificationEvent{ev}})
			continue
		}
		says, err := m.key(ev.Data)
		if err != nil {
			return nil, err
		}
		addresses := slices.Clone(ev.Addresses)
		slices.Sort(addresses)
		k, err := json.Marshal([]any{ev.Kind, ev.ToOrganizationAdmins, ev.ToTeamOwnersOf, ev.ToTeamMembersOf, addresses, says})
		if err != nil {
			return nil, err
		}
		if i, ok := at[string(k)]; ok {
			groups[i].events = append(groups[i].events, ev)
			continue
		}
		at[string(k)] = len(groups)
		groups = append(groups, heldGroup{events: []dbq.NotificationEvent{ev}, merge: &m})
	}
	return groups, nil
}

// SendHeld sends, in tx, the events bulk action bulkActionID's rows recorded
// in the Organization and Record held (Event.BulkActionID): each group of
// one kind, for the same recipients, saying the same but for the app
// registration, as one new event that lists them, and every other on its
// own. Call it in the transaction that ends or stops the bulk action, once
// no row can record any more. It sends each held event once, however often
// it's called: two calls at once wait for each other.
//
// r may be nil, or have no River client, when nothing is held.
func (r *Recorder) SendHeld(ctx context.Context, tx pgx.Tx, orgID, bulkActionID uuid.UUID) error {
	q := dbq.New(tx)
	held, err := q.ListHeldNotificationEvents(ctx, dbq.ListHeldNotificationEventsParams{OrganizationID: orgID, BulkActionID: &bulkActionID})
	if err != nil {
		return fmt.Errorf("read the bulk action's emails: %w", err)
	}
	if len(held) == 0 {
		return nil
	}
	if r == nil || r.jobs == nil {
		return fmt.Errorf("bulk action %s has emails to send, and Lookout was started without the River client that queues them: a bug", bulkActionID)
	}
	groups, err := groupHeld(held)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(held))
	for _, g := range groups {
		for _, ev := range g.events {
			ids = append(ids, ev.ID)
		}
		send := g.events
		if g.merge != nil && len(g.events) > 1 {
			raws := make([][]byte, len(g.events))
			for i, ev := range g.events {
				raws[i] = ev.Data
			}
			data, err := g.merge.merge(raws)
			if err != nil {
				return err
			}
			first := g.events[0]
			merged, err := insertEventAs(ctx, q, orgID, Event{
				Kind: Kind(first.Kind), Addresses: first.Addresses, OrganizationAdmins: first.ToOrganizationAdmins,
				TeamOwnersOf: first.ToTeamOwnersOf, TeamMembersOf: first.ToTeamMembersOf, Data: data, BulkActionID: &bulkActionID,
			}, false)
			if err != nil {
				return err
			}
			send = []dbq.NotificationEvent{merged}
		}
		for _, ev := range send {
			if _, err := r.jobs.InsertTx(ctx, tx, DeliverArgs{EventID: ev.ID}, nil); err != nil {
				return fmt.Errorf("queue the bulk action's %s notification: %w", strings.ReplaceAll(ev.Kind, "_", " "), err)
			}
		}
	}
	if err := q.ReleaseHeldNotificationEvents(ctx, ids); err != nil {
		return fmt.Errorf("record that the bulk action's emails are sent: %w", err)
	}
	return nil
}
