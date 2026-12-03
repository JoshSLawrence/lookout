package httpapi

import (
	"encoding/json"
	"fmt"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
)

// The master list's search, filters and order are parsed in one place, here:
// the list endpoint's query string and a bulk action's selection, which is
// the same parameters as an object, both become an api.AppRegistrationListQuery
// and then a listQuery through parseListQuery. So "all that match" is the
// list's rows by construction (bulk-actions.md §4.5): a filter added to the
// list works for select all without a line of bulk code.
// TestListQueryCoversTheListsParameters holds the two shapes together.

// listQuery is the master list's search, filters and order.
type listQuery struct {
	filter     entra.Filter
	sort       entra.Sort
	descending bool
}

// listQueryOf is the list endpoint's parameters as an
// api.AppRegistrationListQuery: every one of them but cursor and limit, by
// the name the two share. One the query has no place for fails, rather than
// being dropped, so neither can gain a filter the other lacks.
func listQueryOf(p api.ListAppRegistrationsParams) (api.AppRegistrationListQuery, error) {
	var q api.AppRegistrationListQuery
	raw, err := json.Marshal(p)
	if err != nil {
		return q, fmt.Errorf("read the list's parameters: %w", err)
	}
	if err := json.Unmarshal(raw, &q); err != nil {
		return q, fmt.Errorf("read the list's parameters: %w", err)
	}
	given, err := jsonKeys(raw)
	if err != nil {
		return q, err
	}
	back, err := json.Marshal(q)
	if err != nil {
		return q, fmt.Errorf("read the list's parameters: %w", err)
	}
	kept, err := jsonKeys(back)
	if err != nil {
		return q, err
	}
	for k := range given {
		if k != "cursor" && k != "limit" && !kept[k] {
			return q, fmt.Errorf("the list's parameter %q has no place in AppRegistrationListQuery: add it to openapi.yaml", k)
		}
	}
	return q, nil
}

// jsonKeys are the keys of a JSON object.
func jsonKeys(raw []byte) (map[string]bool, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("read the list's parameters: %w", err)
	}
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out, nil
}

// parseListQuery is the master list's search, filters and order from q, or
// the message of a 400 that says what's wrong. entra checks the filters'
// bounds as it builds the query (entra.ErrInvalidFilter).
func parseListQuery(q api.AppRegistrationListQuery) (listQuery, string) {
	// No sort is by name, or best match first with a search: entra
	// decides, for the list and a bulk action's selection alike.
	out := listQuery{
		filter: entra.Filter{
			EntraTenantID:                         q.EntraTenantId,
			TeamID:                                q.TeamId,
			Claimed:                               q.Claimed,
			Managed:                               q.Managed,
			HasUnmanagedClientSecrets:             q.HasUnmanagedClientSecrets,
			HasExemptClientSecrets:                q.HasExemptClientSecrets,
			HasClientSecretsWithoutExpiryWarnings: q.HasClientSecretsWithoutExpiryWarnings,
			MinClientSecrets:                      q.MinClientSecrets,
			MaxClientSecrets:                      q.MaxClientSecrets,
			ExpiringWithinDays:                    q.ExpiringWithinDays,
			HasExpiredClientSecrets:               q.HasExpiredClientSecrets,
			HasOrphanedClientSecrets:              q.HasOrphanedClientSecrets,
			WriteAccess:                           q.WriteAccess,
			HasExpiredUnmanagedClientSecrets:      q.HasExpiredUnmanagedClientSecrets,
			UnmanagedExpiringWithinDays:           q.UnmanagedExpiringWithinDays,
			HasOrphanedAttentionClientSecrets:     q.HasOrphanedAttentionClientSecrets,
			HasSupersededClientSecrets:            q.HasSupersededClientSecrets,
			RotatingWithinDays:                    q.RotatingWithinDays,
		},
	}
	if q.BindingState != nil {
		out.filter.BindingState = entra.BindingState(*q.BindingState)
	}
	if q.Management != nil {
		for _, m := range *q.Management {
			out.filter.Management = append(out.filter.Management, entra.Management(m))
		}
	}
	if q.Name != nil {
		out.filter.Name = *q.Name
	}
	if q.Sort != nil {
		out.sort = entra.Sort(*q.Sort)
	}
	if q.Order != nil {
		if *q.Order != api.ListQueryOrderAsc && *q.Order != api.ListQueryOrderDesc {
			return listQuery{}, "order must be asc or desc."
		}
		out.descending = *q.Order == api.ListQueryOrderDesc
	}
	if out.sort != "" && !out.sort.Valid() {
		return listQuery{}, "sort must be name, nextExpiry or clientSecretCount."
	}
	return out, ""
}
