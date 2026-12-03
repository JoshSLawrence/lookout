package httpapi_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/subscriptions"
)

// The guard on lists (lists-at-scale.md §7, §9, slice 9): no endpoint
// returns a whole collection that can grow with the Organization. Every GET
// in openapi.yaml whose answer holds a list of objects takes `limit`, at
// most maxListLimit, unless it's in unpagedLists, which says why, and holds
// it to its bound where it has one. It walks the spec, so a new endpoint is
// caught, and so is one that loses its limit.

// maxListLimit is the most rows a page may have (§4.2).
const maxListLimit = 100

// unpagedKind is why a list of objects needn't take a limit.
type unpagedKind int

const (
	// capped: the server never returns more than most, and the schema's
	// maxItems says so, so the contract tests hold every answer to it.
	capped unpagedKind = iota + 1
	// small: it grows only with what's configured one at a time, or with
	// one object's own parts, not with the Organization's people, Teams or
	// app registrations (§3.4, "small by nature").
	small
	// accepted: it grows with something bigger than one object's parts,
	// such as a Team's members or Rotation bindings, or the Organization's
	// Teams, and is accepted unpaged while none of these hurts at today's
	// scale (decided 2 Dec 2026). Its why says what it grows with and why
	// that's acceptable; page one when it hurts, and take it out.
	accepted
)

type unpaged struct {
	kind unpagedKind
	// most is a capped list's bound, which its schema's maxItems must be.
	most uint64
	why  string
}

// unpagedLists are the lists of objects that take no limit, by
// operationId and the list's place in the answer, each with why.
var unpagedLists = map[string]unpaged{
	// Capped by the server, and the schema says so.
	"exportOrganizationAudit (the body)": {capped, audit.MaxExportEntries,
		"a file to download, not a list to page: one that would hold more is refused, audit_export_too_large"},
	"getExtraAddressSettings suggestions": {capped, 50, "the 50 email domains the members use most"},
	"getOrganizationDigestExtra addresses": {capped, extraaddress.MaxPerOrganizationDigest,
		"a member's extra addresses for their Organization digest"},
	"getTeamEmail extraAddresses": {capped, extraaddress.MaxPerTeam, "a Team's extra addresses"},
	"getOrganizationAdminEmail extraAddresses": {capped, extraaddress.MaxPerOrganizationAdmins,
		"Organization admin email's extra addresses"},
	"listMySubscriptions subscriptions": {capped, subscriptions.MaxPerSubscriber,
		"a member's own Subscriptions, of which they may have no more"},
	"listBulkActions bulkActions": {capped, bulk.MaxListed,
		"the newest bulk actions, kept 30 days; the rows of each are a paged list"},
	"getAppRegistration claimRequests": {capped, claims.MaxRequests,
		"one app registration's pending claim requests, at most one a Team"},

	// Small by nature (§3.4).
	"listEntraTenants entraTenants":                    {kind: small, why: "the Entra tenants an Organization admin registers"},
	"listKeyVaultConnections connections":              {kind: small, why: "the Key Vault connections an Organization admin adds"},
	"listKeyVaultConnections entraConnections":         {kind: small, why: "the Entra tenants' connections, one each"},
	"getKeyVaultConnection uses.vaults":                {kind: small, why: "the Registered vaults one Key Vault connection reaches"},
	"listRegisteredVaults vaults":                      {kind: small, why: "the vaults an Organization admin registers"},
	"listTeamKeyVaults vaults":                         {kind: small, why: "the Registered vaults shared with one Team"},
	"getRegisteredVault vault.sharing.teams":           {kind: small, why: "the Teams an Organization admin selects for one vault; one for every Team is shared with All Teams"},
	"getAppRegistrationSummary connections.objects":    {kind: small, why: "the Organization's connections and Registered vaults with problems"},
	"getAppRegistration appRegistration.clientSecrets": {kind: small, why: "one app registration's client secrets, as few as Entra allows it"},
	"getAppRegistration appRegistration.certificates":  {kind: small, why: "one app registration's certificates, as few as Entra allows it"},
	"getAppRegistration appRegistration.selfRotation.supersededClientSecrets": {kind: small,
		why: "the client secrets one app registration's own rotation replaced, until they expire"},
	"getAppRegistration bindings":             {kind: small, why: "one app registration's Rotation bindings, at most one a client secret"},
	"previewAppRegistrationTransfer bindings": {kind: small, why: "one app registration's Rotation bindings, as getAppRegistration lists them"},
	"previewAppRegistrationTransfer blocked":  {kind: small, why: "some of one app registration's Rotation bindings"},
	"previewTransferRequest bindings":         {kind: small, why: "one app registration's Rotation bindings, as getAppRegistration lists them"},
	"previewTransferRequest blocked":          {kind: small, why: "some of one app registration's Rotation bindings"},
	"getAppRegistration clientSecretNotes":    {kind: small, why: "the Notes on one app registration's client secrets"},
	"getRotationBinding supersededClientSecrets": {kind: small,
		why: "the client secrets one Rotation binding replaced, until they expire"},
	"getEntraTenant selfRotation.supersededClientSecrets": {kind: small,
		why: "the client secrets an Entra connection's own rotation replaced, until they expire"},
	"getKeyVaultConnection selfRotation.supersededClientSecrets": {kind: small,
		why: "the client secrets a Key Vault connection's own rotation replaced, until they expire"},
	"getMailConnection selfRotation.supersededClientSecrets": {kind: small,
		why: "the client secrets the Mail connection's own rotation replaced, until they expire"},
	"getBulkAction skipped":               {kind: small, why: "a bulk action's skipped rows counted by reason, one a reason"},
	"getMe organizations":                 {kind: small, why: "the Organizations the signed-in Account is in"},
	"listMyInvitations invitations":       {kind: small, why: "the Invitations to the signed-in Account's address, at most one pending an Organization"},
	"listMyTeams teams":                   {kind: small, why: "the signed-in Account's own Teams"},
	"getMember teams":                     {kind: small, why: "one member's Teams"},
	"previewOwnershipTransfer teams":      {kind: small, why: "the Teams one member is a Team owner of"},
	"getTeam owners":                      {kind: small, why: "one Team's Team owners, the few who act for it; its members are a paged list"},
	"listOrganizationAuditActions groups": {kind: small, why: "the audit log's actions, which Lookout's code defines"},
	"listAllOrganizations organizations":  {kind: small, why: "the deployment's Organizations, for Platform operators"},
	"listPlatformOperators operators":     {kind: small, why: "the deployment's Platform operators"},

	// Accepted unpaged (§3.4): each grows with more than one object's parts,
	// and none hurts at today's scale (decided 2 Dec 2026). Each says what
	// it grows with and why that's acceptable for now.
	"getTeamEmail choices": {kind: accepted,
		why: "grows with a Team's members, a row a member, saved with the page's one Save; a Team stays small enough to load whole"},
	"listMyTeamEmail teams": {kind: accepted,
		why: "grows with the signed-in Account's own Teams, a row a Team; one person is on few Teams"},
	"getRegisteredVault teamBindings": {kind: accepted,
		why: "grows with the Teams that have Rotation bindings on one vault, a count a Team; Teams are few"},
	"getRegisteredVault teamDefaults": {kind: accepted,
		why: "grows with the Teams whose default Key Vault one vault is, a row a Team; Teams are few"},
	"getKeyVaultSettings teamDefaultVaultUris": {kind: accepted,
		why: "grows with the Teams whose default Key Vault is an unregistered vault, a row a Team; Teams are few"},
	"listRotationOverrides overrides": {kind: accepted,
		why: "grows with the Organization's Rotation bindings that set a value for themselves, which the Defaults page lists " +
			"before a Lock clears them; few bindings override a default"},
	"listRotationOverrides teamDefaults": {kind: accepted,
		why: "grows with the Teams that set a value for their Rotation bindings, a row a Team and value; Teams are few"},
	"listTeamRotationOverrides overrides": {kind: accepted,
		why: "grows with one Team's Rotation bindings that set a value for themselves, which its Rotation defaults list " +
			"before a Lock clears them; few of a Team's bindings override a default"},
	"listTeamRotationOverrides bindingVaults": {kind: accepted,
		why: "grows with the vaults one Team's Rotation bindings write to, that a Lock would move; a Team uses few vaults"},
}

// TestListEndpointsTakeALimit is the guard: each GET's answer in
// openapi.yaml is walked for lists of objects, outside another list (a
// row's own lists are part of the row), and each must be on an endpoint
// that takes `limit`, of at most maxListLimit, or be in unpagedLists. An
// entry that's no longer needed, or names no list, fails too, so the list
// only shrinks and stays true.
func TestListEndpointsTakeALimit(t *testing.T) {
	parallel(t)
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	paged := 0
	for path, item := range spec.Paths.Map() {
		op := item.Get
		if op == nil {
			continue
		}
		res := op.Responses.Status(200)
		if res == nil || res.Value == nil {
			continue
		}
		body := res.Value.Content.Get("application/json")
		if body == nil {
			continue
		}
		lists := map[string]*openapi3.Schema{}
		objectLists(body.Schema, "", map[*openapi3.Schema]bool{}, lists)
		limit := op.Parameters.GetByInAndName("query", "limit")
		for _, at := range slices.Sorted(maps.Keys(lists)) {
			if at == "" {
				at = "(the body)"
			}
			key := op.OperationID + " " + at
			found[key] = true
			u, exempt := unpagedLists[key]
			switch {
			case limit != nil:
				paged++
				checkLimit(t, key, limit)
				if exempt {
					t.Errorf("%s takes a limit now: take it out of unpagedLists", key)
				}
			case !exempt:
				t.Errorf("GET %s answers a list of objects, %s, with no limit. Take limit (1 to %d, 25 by default) and cursor, "+
					"and answer total and nextCursor, as lists-at-scale.md §9 has every list; or, if it can never grow with the "+
					"Organization, add it to unpagedLists, saying why, with maxItems in openapi.yaml where the server caps it",
					path, at, maxListLimit)
			case u.why == "":
				t.Errorf("%s is in unpagedLists with no reason: say why it needs no limit", key)
			case u.kind == capped:
				schema := lists[strings.TrimPrefix(at, "(the body)")]
				if schema.MaxItems == nil || *schema.MaxItems != u.most {
					t.Errorf("%s is capped at %d, and its schema's maxItems is %v: they must agree, so the contract tests hold the server to it",
						key, u.most, schema.MaxItems)
				}
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(unpagedLists)) {
		if !found[key] {
			t.Errorf("unpagedLists has %s, which openapi.yaml doesn't answer: take it out", key)
		}
	}
	// It found the lists it's for: those that page, at least.
	if paged < 10 {
		t.Errorf("found %d lists that take a limit: the walk is broken", paged)
	}
}

// checkLimit checks that limit is an integer from 1 to at most
// maxListLimit.
func checkLimit(t *testing.T, key string, limit *openapi3.Parameter) {
	t.Helper()
	s := limit.Schema
	if s == nil || s.Value == nil || !s.Value.Type.Is("integer") || s.Value.Min == nil || *s.Value.Min != 1 ||
		s.Value.Max == nil || *s.Value.Max > maxListLimit {
		t.Errorf("%s's limit isn't an integer from 1 to at most %d", key, maxListLimit)
	}
}

// objectLists adds to lists each list of objects in s, by its place: the
// JSON path of its property, "" for s itself. It doesn't look inside a list
// for more: those are a row's own.
func objectLists(s *openapi3.SchemaRef, at string, seen map[*openapi3.Schema]bool, lists map[string]*openapi3.Schema) {
	if s == nil || s.Value == nil || seen[s.Value] {
		return
	}
	v := s.Value
	seen[v] = true
	defer delete(seen, v)
	for _, sub := range slices.Concat(v.AllOf, v.OneOf, v.AnyOf) {
		objectLists(sub, at, seen, lists)
	}
	if v.Type.Is("array") {
		if isObject(v.Items) {
			lists[at] = v
		}
		return
	}
	for name, p := range v.Properties {
		next := name
		if at != "" {
			next = at + "." + name
		}
		objectLists(p, next, seen, lists)
	}
}

// isObject reports whether s is an object, or one of several.
func isObject(s *openapi3.SchemaRef) bool {
	if s == nil || s.Value == nil {
		return false
	}
	if s.Value.Type.Is("object") || len(s.Value.Properties) > 0 {
		return true
	}
	for _, sub := range slices.Concat(s.Value.AllOf, s.Value.OneOf, s.Value.AnyOf) {
		if isObject(sub) {
			return true
		}
	}
	return false
}
