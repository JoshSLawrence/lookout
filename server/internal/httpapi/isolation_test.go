package httpapi_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// isolationEndpoints lists every endpoint that reaches into an
// Organization, or names one or its objects, for TestOrganizationIsolation.
// Every operation in openapi.yaml must be here or in notOrgScoped, or
// throughSlug reports whether path is under the Organization slug.
func throughSlug(path, slug string) bool {
	rest, ok := strings.CutPrefix(path, httpapi.OrgPrefix+slug)
	return ok && (rest == "" || strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, "?"))
}

// TestIsolationCoversEveryEndpoint fails.
//
// Most endpoints need only orgScoped. Give an endpoint its own attacks
// function when it names an Organization or its objects some other way,
// such as in the request body or under /api/v1/me/.
var isolationEndpoints = []isolationEndpoint{
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/members", nil),
	{
		// Searching your own Organization for another's member, by name,
		// finds nothing of them.
		method: http.MethodGet, path: "/api/v1/orgs/{orgSlug}/member-search",
		attacks: func(from, to *orgFixture) []attack {
			q := "/member-search?q=" + url.QueryEscape(to.memberName)
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + q, want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + q, want: []int{http.StatusOK}},
			}
		},
	},
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/members/{accountId}/role", func(*orgFixture) any {
		return api.SetMemberRoleRequest{Role: api.RoleAdmin}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/members/{accountId}", nil),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/members/{accountId}", nil).with(func(from, to *orgFixture) []attack {
		// Removing someone from your own Organization can't make an Account
		// from another one a Team owner.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/members/" + from.memberID.String() +
				"?replacementOwner=" + from.teamID.String() + ":" + to.memberID.String(),
			want: []int{http.StatusForbidden, http.StatusConflict},
		}}
	}),
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer", "targetAccountId={adminId}", nil).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/members/" + from.admin.accountID.String() + "/ownership-transfer?targetAccountId=" + to.memberID.String(),
			want: []int{http.StatusForbidden, http.StatusConflict},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer", func(to *orgFixture) any {
		return api.TransferOwnershipRequest{TargetAccountId: to.admin.accountID, TeamIds: []uuid.UUID{to.teamID}}
	}).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/members/" + from.admin.accountID.String() + "/ownership-transfer",
			body: api.TransferOwnershipRequest{TargetAccountId: to.memberID, TeamIds: []uuid.UUID{from.teamID}},
			want: []int{http.StatusForbidden, http.StatusConflict},
		}}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/teams", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/teams", func(*orgFixture) any {
		return api.CreateTeamRequest{Name: "Attacker " + uuid.NewString()[:8]}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/teams/{teamId}", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/teams/{teamId}/delete", func(to *orgFixture) any {
		return api.DeleteTeamRequest{ConfirmName: to.teamName}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/teams/{teamId}/members", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/teams/{teamId}/members", func(to *orgFixture) any {
		return api.AddTeamMemberRequest{AccountId: to.memberID, Role: api.TeamRoleOwner}
	}).with(func(from, to *orgFixture) []attack {
		// An Account from another Organization can't join your own Team.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/teams/" + from.teamID.String() + "/members",
			body: api.AddTeamMemberRequest{AccountId: to.memberID, Role: api.TeamRoleOwner},
			want: []int{http.StatusForbidden, http.StatusNotFound},
		}}
	}),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}/role", func(*orgFixture) any {
		return api.SetTeamMemberRoleRequest{Role: api.TeamRoleOwner}
	}).with(func(from, to *orgFixture) []attack {
		// Nor take over as its Team owner.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/teams/" + from.teamID.String() + "/members/" + from.admin.accountID.String() + "/role",
			body: api.SetTeamMemberRoleRequest{Role: api.TeamRoleMember, ReplacementOwnerId: &to.memberID},
			want: []int{http.StatusForbidden, http.StatusConflict},
		}}
	}),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}", nil).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/teams/" + from.teamID.String() + "/members/" + from.admin.accountID.String() +
				"?replacementOwnerId=" + to.memberID.String(),
			want: []int{http.StatusForbidden, http.StatusConflict},
		}}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/invitations", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/invitations", func(*orgFixture) any {
		return api.CreateInvitationRequest{Email: "attacker-" + uuid.NewString()[:8] + "@contoso.example"}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/invitations/{invitationId}/resend", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/invitations/{invitationId}/role", func(*orgFixture) any {
		return api.SetInvitationRoleRequest{Role: api.RoleAdmin}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit", nil),
	// Filtering an audit log by another Organization's Team, app
	// registration, Entra tenant, Key Vault connection or admin finds
	// nothing of it.
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit", "teamId={teamId}", nil),
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit", "appRegistrationId={appRegistrationId}", nil),
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit", "entraTenantId={tenantId}", nil),
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit", "keyVaultConnectionId={connectionId}", nil),
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit", "actor={adminId}", nil),
	// Downloading the audit log, filtered or not, holds nothing of another
	// Organization's.
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit/export", "format=csv", nil),
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit/export", "format=json&teamId={teamId}", nil),
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit/export", "format=csv&actor={adminId}", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit/actions", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/teams/{teamId}/activity", nil).with(func(from, to *orgFixture) []attack {
		// Filtering your own Team's Activity by another Organization's app
		// registration, Entra tenant or admin finds nothing of it.
		own := "/api/v1/orgs/" + from.slug + "/teams/" + from.teamID.String() + "/activity?"
		return []attack{
			{path: own + "appRegistrationId=" + to.appRegistrationID.String(), want: []int{http.StatusOK}},
			{path: own + "entraTenantId=" + to.tenantID.String(), want: []int{http.StatusOK}},
			{path: own + "actor=" + to.admin.accountID.String(), want: []int{http.StatusOK}},
		}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/activity", nil).with(func(from, to *orgFixture) []attack {
		// Nor your own app registration's by another Organization's Team.
		own := "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/activity?"
		return []attack{
			{path: own + "teamId=" + to.teamID.String(), want: []int{http.StatusOK}},
			{path: own + "actor=" + to.admin.accountID.String(), want: []int{http.StatusOK}},
		}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/entra-tenants", nil),
	{
		// Registering another Organization's Entra tenant is refused, even
		// with a working connection there, and the refusal names nothing of
		// that Organization, not even that it has the tenant.
		method: http.MethodPost, path: "/api/v1/orgs/{orgSlug}/entra-tenants",
		attacks: func(from, to *orgFixture) []attack {
			body := api.RegisterEntraTenantRequest{
				TenantId: to.tenantID, DisplayName: "Attacker", ClientId: to.connectionClientID, ClientSecret: new(to.connectionSecret),
			}
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/entra-tenants", body: body, want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + "/entra-tenants", body: body, want: []int{http.StatusConflict, http.StatusForbidden}},
			}
		},
	},
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", nil),
	orgScoped(http.MethodPatch, "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", func(*orgFixture) any {
		return api.UpdateEntraTenantRequest{DisplayName: new("Hijacked"), UsersMaySignIn: new(true), ClientSecret: new("attacker-secret")}
	}),
	{
		method: http.MethodDelete, path: "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}",
		attacks: func(from, to *orgFixture) []attack {
			rest := "/entra-tenants/" + to.tenantID.String() + "?confirm=" + url.QueryEscape(to.tenantName)
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + rest, want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + rest, want: []int{http.StatusNotFound, http.StatusForbidden}},
			}
		},
	},
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/test", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation", func(*orgFixture) any {
		return api.SetSelfRotationRequest{Enabled: false}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/unregistered-vaults", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/key-vault-settings", nil),
	orgScoped(http.MethodPatch, "/api/v1/orgs/{orgSlug}/key-vault-settings", func(*orgFixture) any {
		// Stale, so it leaves the attacker's own at the version the next
		// names.
		return api.UpdateKeyVaultSettingsRequest{Version: 1, UnregisteredVaults: api.UnregisteredVaultsRegisteredOnly}
	}).with(func(from, to *orgFixture) []attack {
		// Another Organization's Entra connection isn't one to choose, nor is
		// its Key Vault connection.
		choose := func(c *api.VaultConnectionRef) attack {
			return attack{
				path: "/api/v1/orgs/" + from.slug + "/key-vault-settings",
				body: api.UpdateKeyVaultSettingsRequest{Version: 2, UnregisteredVaults: api.UnregisteredVaultsAllowed, UnregisteredVaultConnection: c},
				want: []int{http.StatusNotFound, http.StatusForbidden},
			}
		}
		return []attack{choose(entraRef(to.tenantID)), choose(keyVaultRef(to.keyVaultConnectionID))}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/key-vault-connections", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/key-vault-connections", func(*orgFixture) any {
		return api.CreateKeyVaultConnectionRequest{
			DisplayName: "Attacker " + uuid.NewString()[:8], TenantId: uuid.New(), ClientId: uuid.New(), ClientSecret: new("attacker-secret"),
		}
	}).with(func(from, to *orgFixture) []attack {
		// With the client ID of another Organization's Key Vault connection,
		// or app registration, it's the attacker's own connection, and changes
		// nothing there. Nothing it answers tells whose it is too.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/key-vault-connections",
			body: api.CreateKeyVaultConnectionRequest{
				DisplayName: "Attacker " + uuid.NewString()[:8], TenantId: uuid.New(), ClientId: to.claimedAppID, ClientSecret: new("attacker-secret"),
			},
			want: []int{http.StatusCreated, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", nil),
	orgScoped(http.MethodPatch, "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", func(*orgFixture) any {
		return api.UpdateKeyVaultConnectionRequest{Version: 1, DisplayName: new("Hijacked"), ClientSecret: new("attacker-secret")}
	}),
	{
		method: http.MethodDelete, path: "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}",
		attacks: func(from, to *orgFixture) []attack {
			rest := "/key-vault-connections/" + to.keyVaultConnectionID.String() + "?confirm=" + url.QueryEscape(to.keyVaultConnectionName)
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + rest, want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + rest, want: []int{http.StatusNotFound, http.StatusForbidden}},
			}
		},
	},
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/self-rotation", func(*orgFixture) any {
		return api.SetSelfRotationRequest{Enabled: false}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/key-vaults", nil),
	{
		// Registering a vault with another Organization's Entra connection or
		// Key Vault connection, or sharing one with its Team, finds none.
		method: http.MethodPost, path: "/api/v1/orgs/{orgSlug}/key-vaults",
		attacks: func(from, to *orgFixture) []attack {
			body := func(connection *api.VaultConnectionRef, team uuid.UUID) api.RegisterKeyVaultRequest {
				return api.RegisterKeyVaultRequest{
					Name: "Attacker", VaultUri: "https://kv-attacker.vault.azure.net/", Connection: *connection,
					Sharing: api.SetRegisteredVaultSharing{TeamIds: &[]uuid.UUID{team}},
				}
			}
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/key-vaults", body: body(entraRef(to.tenantID), to.teamID), want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + "/key-vaults", body: body(entraRef(to.tenantID), from.teamID), want: []int{http.StatusNotFound, http.StatusForbidden}},
				{path: "/api/v1/orgs/" + from.slug + "/key-vaults", body: body(keyVaultRef(to.keyVaultConnectionID), from.teamID), want: []int{http.StatusNotFound, http.StatusForbidden}},
				{path: "/api/v1/orgs/" + from.slug + "/key-vaults", body: body(entraRef(from.tenantID), to.teamID), want: []int{http.StatusNotFound, http.StatusForbidden}},
			}
		},
	},
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/teams/{teamId}/key-vaults", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/bindings", nil),
	orgScoped(http.MethodPatch, "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", func(*orgFixture) any {
		return api.UpdateRegisteredVaultRequest{Version: 1, Name: new("Hijacked"), Sharing: &api.SetRegisteredVaultSharing{AllTeams: true}}
	}).with(func(from, to *orgFixture) []attack {
		own := "/api/v1/orgs/" + from.slug + "/key-vaults/" + from.vaultID.String()
		return []attack{
			{path: own, body: api.UpdateRegisteredVaultRequest{Version: 1, Connection: entraRef(to.tenantID)}, want: []int{http.StatusNotFound, http.StatusForbidden}},
			{path: own, body: api.UpdateRegisteredVaultRequest{Version: 1, Connection: keyVaultRef(to.keyVaultConnectionID)}, want: []int{http.StatusNotFound, http.StatusForbidden}},
			{path: own, body: api.UpdateRegisteredVaultRequest{Version: 1, Sharing: &api.SetRegisteredVaultSharing{TeamIds: &[]uuid.UUID{to.teamID}}},
				want: []int{http.StatusNotFound, http.StatusForbidden}},
		}
	}),
	{
		method: http.MethodDelete, path: "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}",
		attacks: func(from, to *orgFixture) []attack {
			rest := "/key-vaults/" + to.vaultID.String() + "?confirm=" + url.QueryEscape(to.vaultName)
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + rest, want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + rest, want: []int{http.StatusNotFound, http.StatusForbidden}},
			}
		},
	},
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/test", nil),
	{
		// Filtering the mirror by another Organization's Entra tenant finds
		// nothing.
		method: http.MethodGet, path: "/api/v1/orgs/{orgSlug}/app-registrations",
		attacks: func(from, to *orgFixture) []attack {
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/app-registrations", want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + "/app-registrations?entraTenantId=" + to.tenantID.String(), want: []int{http.StatusOK}},
				{path: "/api/v1/orgs/" + from.slug + "/app-registrations"},
			}
		},
	},
	{
		// Counting another Organization's Team is as if it didn't exist.
		method: http.MethodGet, path: "/api/v1/orgs/{orgSlug}/app-registration-summary",
		attacks: func(from, to *orgFixture) []attack {
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/app-registration-summary", want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + "/app-registration-summary?teamId=" + to.teamID.String(), want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + "/app-registration-summary"},
			}
		},
	},
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/refresh", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/note", func(*orgFixture) any {
		return api.SetNoteRequest{Body: "Hijacked", Version: 1}
	}),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/note", func(*orgFixture) any {
		return api.SetNoteRequest{Body: "Hijacked", Version: 1}
	}).with(func(from, to *orgFixture) []attack {
		// Your own app registration doesn't reach another Organization's
		// client secret.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() +
				"/client-secrets/" + to.clientSecretID.String() + "/note",
			body: api.SetNoteRequest{Body: "Hijacked", Version: 1},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim", func(to *orgFixture) any {
		return api.ClaimAppRegistrationRequest{TeamId: to.teamID}
	}).with(func(from, to *orgFixture) []attack {
		// Your own app registration can't be claimed for another
		// Organization's Team.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.requestedAppID.String() + "/claim",
			body: api.ClaimAppRegistrationRequest{TeamId: to.teamID},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/release", nil),
	orgScopedQuery(http.MethodGet, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer-preview", "teamId={teamId}", nil).
		with(func(from, to *orgFixture) []attack {
			// Your own app registration's transfer can't name another
			// Organization's Team.
			return []attack{{
				path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/transfer-preview?teamId=" + to.teamID.String(),
				want: []int{http.StatusNotFound, http.StatusConflict},
			}}
		}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer", func(to *orgFixture) any {
		return api.TransferAppRegistrationRequest{TeamId: to.teamID, Fingerprint: "x"}
	}).with(func(from, to *orgFixture) []attack {
		// Nor be transferred to it.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/transfer",
			body: api.TransferAppRegistrationRequest{TeamId: to.teamID, Fingerprint: "x"},
			want: []int{http.StatusNotFound, http.StatusConflict},
		}}
	}),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption", func(*orgFixture) any {
		return api.SetExemptionRequest{Reason: "Hijacked", ExpiryWarnings: true}
	}),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption", func(*orgFixture) any {
		return api.SetExemptionRequest{Reason: "Hijacked", ExpiryWarnings: true}
	}).with(func(from, to *orgFixture) []attack {
		// Your own app registration doesn't reach another Organization's
		// client secret.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() +
				"/client-secrets/" + to.clientSecretID.String() + "/exemption",
			body: api.SetExemptionRequest{Reason: "Hijacked", ExpiryWarnings: true},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption", nil).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() +
				"/client-secrets/" + to.clientSecretID.String() + "/exemption",
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings", func(to *orgFixture) any {
		return api.CreateRotationBindingRequest{
			ClientSecretId: new(to.clientSecretID), VaultUri: new("https://attacker-vault.vault.azure.net/"), KeyVaultSecretName: "hijacked",
			AdoptCurrentValue: new(true), Schedule: lockedSchedule(),
		}
	}).with(func(from, to *orgFixture) []attack {
		// Your own app registration doesn't reach another Organization's
		// client secret, nor its vault and Key Vault secret name.
		return []attack{
			{
				path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings",
				body: api.CreateRotationBindingRequest{
					ClientSecretId: new(to.clientSecretID), VaultUri: new("https://attacker-vault.vault.azure.net/"), KeyVaultSecretName: "hijacked",
					AdoptCurrentValue: new(true), Schedule: lockedSchedule(),
				},
				want: []int{http.StatusNotFound, http.StatusForbidden},
			},
			// Nor its Registered vault.
			{
				path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings",
				body: api.CreateRotationBindingRequest{
					ClientSecretId: new(from.clientSecretID), RegisteredVaultId: &to.vaultID, KeyVaultSecretName: "hijacked", AdoptCurrentValue: new(true),
					Schedule: lockedSchedule(),
				},
				want: []int{http.StatusForbidden},
			},
			// Nor, with a new client secret, its app registration, through your
			// own Organization.
			{
				path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + to.appRegistrationID.String() + "/bindings",
				body: api.CreateRotationBindingRequest{
					StartFrom: new(api.New), VaultUri: new("https://attacker-vault.vault.azure.net/"), KeyVaultSecretName: "hijacked",
					Schedule: lockedSchedule(),
				},
				want: []int{http.StatusNotFound},
			},
		}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}", nil).with(func(from, to *orgFixture) []attack {
		// Your own app registration, or your own Organization with the other's
		// app registration, doesn't reach another Organization's binding.
		own := "/api/v1/orgs/" + from.slug + "/app-registrations/"
		return []attack{
			{path: own + from.appRegistrationID.String() + "/bindings/" + to.bindingID.String(), want: []int{http.StatusNotFound}},
			{path: own + to.appRegistrationID.String() + "/bindings/" + to.bindingID.String(), want: []int{http.StatusNotFound}},
			{path: own + to.appRegistrationID.String() + "/bindings/" + from.bindingID.String(), want: []int{http.StatusNotFound}},
		}
	}),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}", func(*orgFixture) any {
		return api.UpdateRotationBindingRequest{VaultUri: new("https://attacker-vault.vault.azure.net/"), KeyVaultSecretName: "hijacked", Schedule: lockedSchedule()}
	}).with(func(from, to *orgFixture) []attack {
		// Nor does it reach another Organization's binding.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings/" + to.bindingID.String(),
			body: api.UpdateRotationBindingRequest{VaultUri: new("https://attacker-vault.vault.azure.net/"), KeyVaultSecretName: "hijacked", Schedule: lockedSchedule()},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}, {
			// Nor does your own move to its Registered vault.
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings/" + from.bindingID.String(),
			body: api.UpdateRotationBindingRequest{RegisteredVaultId: &to.vaultID, KeyVaultSecretName: from.keyVaultSecretID, Schedule: lockedSchedule()},
			want: []int{http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}", nil).with(func(from, to *orgFixture) []attack {
		// Neither your own app registration nor the other's, through your
		// own Organization, reaches another Organization's binding.
		own := "/api/v1/orgs/" + from.slug + "/app-registrations/"
		return []attack{
			{path: own + from.appRegistrationID.String() + "/bindings/" + to.bindingID.String(), want: []int{http.StatusNotFound, http.StatusForbidden}},
			{path: own + to.appRegistrationID.String() + "/bindings/" + to.bindingID.String(), want: []int{http.StatusNotFound}},
		}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate", nil).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings/" + to.bindingID.String() + "/rotate",
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now", nil).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings/" + to.bindingID.String() + "/write-now",
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup", func(*orgFixture) any {
		return api.ForceCleanupRequest{ConfirmAppRegistrationName: "Hijacked"}
	}).with(func(from, to *orgFixture) []attack {
		// Your own app registration doesn't reach another Organization's
		// binding or its superseded client secret.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings/" + to.bindingID.String() +
				"/client-secrets/" + to.clientSecretKeyID.String() + "/cleanup",
			body: api.ForceCleanupRequest{ConfirmAppRegistrationName: from.appName},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}, {
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings/" + from.bindingID.String() +
				"/client-secrets/" + to.clientSecretKeyID.String() + "/cleanup",
			body: api.ForceCleanupRequest{ConfirmAppRegistrationName: from.appName},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired", func(to *orgFixture) any {
		return api.CleanUpExpiredRequest{KeyIds: []uuid.UUID{to.clientSecretKeyID}}
	}).with(func(from, to *orgFixture) []attack {
		// Your own app registration doesn't reach another Organization's
		// client secret: it isn't one of yours, so there's nothing to clean
		// up.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/client-secrets/clean-up-expired",
			body: api.CleanUpExpiredRequest{KeyIds: []uuid.UUID{to.clientSecretKeyID}},
			want: []int{http.StatusNotFound, http.StatusForbidden, http.StatusConflict},
		}}
	}),
	// Bulk actions: another Organization's isn't found, and its rows can't
	// be selected, by ID or by a query, from one's own.
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/bulk-actions", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/bulk-actions", func(to *orgFixture) any {
		return api.PrepareBulkActionRequest{
			Action: "app_registrations.clean_up_expired", Selection: api.BulkSelection{Ids: &[]uuid.UUID{to.appRegistrationID}},
		}
	}).with(func(from, to *orgFixture) []attack {
		// One's own slug with the other's app registration, by ID: none of
		// the rows is the Organization's. TestBulkSelectionIsTheList covers
		// a query, which selects only the Organization's own rows.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/bulk-actions",
			body: api.PrepareBulkActionRequest{
				Action: "app_registrations.clean_up_expired", Selection: api.BulkSelection{Ids: &[]uuid.UUID{to.appRegistrationID}},
			},
			want: []int{http.StatusNotFound},
		}, {
			path: "/api/v1/orgs/" + from.slug + "/bulk-actions",
			body: api.PrepareBulkActionRequest{
				Action: "rotation_bindings.update_to_defaults", Selection: api.BulkSelection{Ids: &[]uuid.UUID{to.bindingID}},
			},
			want: []int{http.StatusNotFound},
		}}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/items", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start", func(*orgFixture) any {
		return api.StartBulkActionRequest{}
	}).with(func(from, to *orgFixture) []attack {
		// One's own bulk Claim can't claim for another Organization's Team:
		// to the admin who prepared it, there's no such Team; to another
		// admin, it isn't theirs to start, and to anyone else, it isn't
		// there.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/bulk-actions/" + from.claimBulkActionID.String() + "/start",
			body: api.StartBulkActionRequest{TeamId: &to.teamID},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/stop", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair", func(to *orgFixture) any {
		return api.RepairRotationBindingRequest{ClientSecretId: to.clientSecretID}
	}).with(func(from, to *orgFixture) []attack {
		// Nor can a repair adopt another Organization's client secret.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings/" + to.bindingID.String() + "/repair",
			body: api.RepairRotationBindingRequest{ClientSecretId: from.clientSecretID},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}, {
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings/" + from.bindingID.String() + "/repair",
			body: api.RepairRotationBindingRequest{ClientSecretId: to.clientSecretID},
			want: []int{http.StatusNotFound, http.StatusForbidden, http.StatusConflict},
		}}
	}),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/note", func(*orgFixture) any {
		return api.SetNoteRequest{Body: "Hijacked", Version: 1}
	}).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.appRegistrationID.String() + "/bindings/" + to.bindingID.String() + "/note",
			body: api.SetNoteRequest{Body: "Hijacked", Version: 1},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim-requests", func(to *orgFixture) any {
		return api.CreateClaimRequestRequest{TeamId: to.teamID, Justification: "Hijacked"}
	}).with(func(from, to *orgFixture) []attack {
		// Nor requested for one.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/app-registrations/" + from.requestedAppID.String() + "/claim-requests",
			body: api.CreateClaimRequestRequest{TeamId: to.teamID, Justification: "Hijacked"},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	{
		// Filtering your own claim requests by another Organization's app
		// registration finds nothing.
		method: http.MethodGet, path: "/api/v1/orgs/{orgSlug}/claim-requests",
		attacks: func(from, to *orgFixture) []attack {
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/claim-requests", want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + "/claim-requests?status=decided&appRegistrationId=" + to.requestedAppID.String(), want: []int{http.StatusOK}},
				{path: "/api/v1/orgs/" + from.slug + "/claim-requests?appRegistrationId=" + to.requestedAppID.String()},
			}
		},
	},
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/approve", func(*orgFixture) any {
		return api.DecideClaimRequestRequest{}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/deny", func(*orgFixture) any {
		return api.DecideClaimRequestRequest{Reason: new("Hijacked")}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/cancel", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/preview", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/accept", func(*orgFixture) any {
		return api.AcceptTransferRequestRequest{Fingerprint: "x"}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/decline", func(*orgFixture) any {
		return api.DeclineTransferRequestRequest{Reason: new("Hijacked")}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/cancel", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/orphan-handling", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/orphan-handling", func(*orgFixture) any {
		return api.OrphanHandling{Handling: api.ReportOnly}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/teams/{teamId}/membership-requests", func(*orgFixture) any {
		return api.CreateMembershipRequestRequest{Message: new("Hijacked")}
	}),
	{
		// Filtering your own Membership requests by another Organization's
		// Team finds nothing.
		method: http.MethodGet, path: "/api/v1/orgs/{orgSlug}/membership-requests",
		attacks: func(from, to *orgFixture) []attack {
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/membership-requests", want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + "/membership-requests?teamId=" + to.joinTeamID.String(), want: []int{http.StatusOK}},
				{path: "/api/v1/orgs/" + from.slug + "/membership-requests?status=decided&teamId=" + to.joinTeamID.String(), want: []int{http.StatusOK}},
			}
		},
	},
	{
		// Requests, a tab at a time, filtered by another Organization's
		// Team or searched for its names, find nothing of it.
		method: http.MethodGet, path: "/api/v1/orgs/{orgSlug}/requests",
		attacks: func(from, to *orgFixture) []attack {
			ok := []int{http.StatusOK}
			base := "/api/v1/orgs/" + from.slug + "/requests?"
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/requests", want: []int{http.StatusNotFound}},
				{path: base + "teamId=" + to.joinTeamID.String(), want: ok},
				{path: base + "tab=yours&teamId=" + to.teamID.String(), want: ok},
				{path: base + "tab=decided&kind=claim&teamId=" + to.teamID.String(), want: ok},
				{path: base + "q=" + url.QueryEscape(to.requestedAppName), want: ok},
				{path: base + "q=" + url.QueryEscape(to.joinTeamName), want: ok},
				{path: base + "tab=teams&q=" + url.QueryEscape(to.memberName), want: ok},
			}
		},
	},
	{
		method: http.MethodGet, path: "/api/v1/orgs/{orgSlug}/requests/counts",
		attacks: func(from, to *orgFixture) []attack {
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/requests/counts", want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + "/requests/counts?kind=membership&teamId=" + to.joinTeamID.String(), want: []int{http.StatusOK}},
			}
		},
	},
	{
		// The Rotation bindings that differ from the current defaults,
		// filtered by another Organization's Team or searched for its
		// names, find nothing of it, as do their counts.
		method: http.MethodGet, path: "/api/v1/orgs/{orgSlug}/rotation-bindings",
		attacks: func(from, to *orgFixture) []attack {
			mayList := []int{http.StatusOK, http.StatusForbidden}
			base := "/api/v1/orgs/" + from.slug + "/rotation-bindings?"
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/rotation-bindings", want: []int{http.StatusNotFound}},
				{path: base, want: mayList},
				{path: base + "teamId=" + to.teamID.String(), want: mayList},
				{path: base + "q=" + url.QueryEscape(to.vaultName), want: mayList},
			}
		},
	},
	{
		method: http.MethodGet, path: "/api/v1/orgs/{orgSlug}/rotation-bindings/counts",
		attacks: func(from, to *orgFixture) []attack {
			return []attack{
				{path: "/api/v1/orgs/" + to.slug + "/rotation-bindings/counts", want: []int{http.StatusNotFound}},
				{path: "/api/v1/orgs/" + from.slug + "/rotation-bindings/counts?teamId=" + to.teamID.String(), want: []int{http.StatusOK, http.StatusForbidden}},
			}
		},
	},
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve", func(*orgFixture) any {
		return api.DecideMembershipRequestRequest{}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny", func(*orgFixture) any {
		return api.DecideMembershipRequestRequest{Reason: new("Hijacked")}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/cancel", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/time-zone", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/time-zone", func(*orgFixture) any {
		return api.OrganizationTimeZone{TimeZone: "Asia/Tokyo"}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults", func(*orgFixture) any {
		return api.SetTeamRotationDefaultsRequest{Own: api.TeamDefaultValues{RotationThresholdDays: new(21)}}
	}).with(func(from, to *orgFixture) []attack {
		// Nor can your own Team's default Key Vault be another
		// Organization's vault, Locked so its bindings would have to use it.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/teams/" + from.teamID.String() + "/rotation-defaults",
			body: api.SetTeamRotationDefaultsRequest{
				Vault: &api.SetTeamDefaultVault{RegisteredVaultId: &to.vaultID}, VaultLocked: new(true), Version: 1,
			},
			want: []int{http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/teams/{teamId}/digest", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/teams/{teamId}/digest", func(*orgFixture) any {
		return api.SetTeamDigestRequest{Cadence: api.Daily, Time: "06:15", Weekday: api.Friday, MonthDay: 1}
	}),
	// Opt-outs: a member's own Teams' email, and who gets a Team's.
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/team-email", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/teams/{teamId}/email", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/teams/{teamId}/email/me", func(*orgFixture) any {
		return api.TeamEmailReceives{Digest: false, Routine: false, Attention: true}
	}),
	// A member's own Organization digest: the request names no
	// Organization's objects, so only the slug can reach another one.
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/organization-digest", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/organization-digest", func(*orgFixture) any {
		return api.SetOrganizationDigestRequest{Cadence: api.Daily, Time: "06:15", Weekday: api.Friday, MonthDay: 1, TimeZone: "Asia/Tokyo"}
	}),
	// Sending a digest now emails its recipients.
	// A Team's extra addresses: adding one to another Organization's Team,
	// or reaching its address through your own Team.
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses", func(to *orgFixture) any {
		return api.AddTeamExtraAddressRequest{Address: "attacker-list@" + notify.AddressDomain(to.mail.SenderMailbox)}
	}),
	orgScoped(http.MethodPatch, "/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}", func(*orgFixture) any {
		return api.TeamEmailReceives{Digest: false, Routine: true, Attention: true}
	}).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/teams/" + from.teamID.String() + "/email/addresses/" + to.extraAddressID.String(),
			body: api.TeamEmailReceives{Digest: false, Routine: true, Attention: true}, want: []int{http.StatusNotFound},
		}}
	}),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}", nil).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/teams/" + from.teamID.String() + "/email/addresses/" + to.extraAddressID.String(),
			want: []int{http.StatusNotFound},
		}}
	}),
	// The Organization digest's extra addresses: reading another
	// Organization's, adding one to it, or reaching its address through
	// your own Organization.
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/organization-digest/extra", nil),
	// The Allowed domains and the Notification contact: reading another
	// Organization's, or opening it to any domain.
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/extra-address-settings", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/extra-address-settings", func(*orgFixture) any {
		contact := "attacker@contoso.example"
		return api.SetExtraAddressSettingsRequest{AnyDomain: true, Domains: []string{"attacker.example"}, NotificationContact: &contact}
	}),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/organization-digest/extra/schedule", func(*orgFixture) any {
		return api.SetTeamDigestRequest{Cadence: api.Daily, Time: "06:15", Weekday: api.Friday, MonthDay: 1}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses", func(to *orgFixture) any {
		return api.AddOrganizationDigestExtraAddressRequest{
			Address: "attacker-digest@" + notify.AddressDomain(to.mail.SenderMailbox), Version: api.OrganizationDigestExtraVersionAdmin,
		}
	}),
	orgScoped(http.MethodPatch, "/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}", func(*orgFixture) any {
		return api.SetOrganizationDigestExtraAddressRequest{Version: api.OrganizationDigestExtraVersionAdmin}
	}).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/organization-digest/extra/addresses/" + to.orgExtraAddressID.String(),
			// 404 to an Organization admin of from; 403 to a member, who
			// may not reach the route at all.
			body: api.SetOrganizationDigestExtraAddressRequest{Version: api.OrganizationDigestExtraVersionAdmin},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}", nil).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/organization-digest/extra/addresses/" + to.orgExtraAddressID.String(),
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	// Organization admin email's extra addresses: reading another
	// Organization's, adding one to it, or reaching its address through
	// your own Organization.
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/organization-admin-email", nil),
	// Organization admins' Opt-outs of it: reading another Organization's
	// choices, or your own there, or choosing there.
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/organization-admin-email/choices", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/organization-admin-email/me", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/organization-admin-email/me", func(*orgFixture) any {
		return api.OrganizationAdminEmailReceives{}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/organization-admin-email/addresses", func(to *orgFixture) any {
		return api.AddOrganizationAdminExtraAddressRequest{Address: "attacker-admins@" + notify.AddressDomain(to.mail.SenderMailbox)}
	}),
	orgScoped(http.MethodPatch, "/api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}", func(*orgFixture) any {
		return api.OrganizationAdminEmailReceives{Routine: true, Attention: true, ClaimRequests: true}
	}).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/organization-admin-email/addresses/" + to.adminExtraAddressID.String(),
			// 404 to an Organization admin of from; 403 to a member, who
			// may not reach the route at all.
			body: api.OrganizationAdminEmailReceives{Routine: true, Attention: true, ClaimRequests: true},
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}", nil).with(func(from, to *orgFixture) []attack {
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/organization-admin-email/addresses/" + to.adminExtraAddressID.String(),
			want: []int{http.StatusNotFound, http.StatusForbidden},
		}}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send", func(*orgFixture) any {
		return api.SendDigestRequest{To: api.Recipients}
	}).with(func(from, to *orgFixture) []attack {
		// A Team member may send their own Team's digest to themselves,
		// never another Organization's Team's, through either slug.
		self := api.SendDigestRequest{To: api.Self}
		return []attack{
			{path: "/api/v1/orgs/" + to.slug + "/teams/" + to.teamID.String() + "/digest/send", body: self, want: []int{http.StatusNotFound}},
			{path: "/api/v1/orgs/" + from.slug + "/teams/" + to.teamID.String() + "/digest/send", body: self, want: []int{http.StatusNotFound, http.StatusForbidden}},
		}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/organization-digest/send", func(*orgFixture) any {
		return api.SendDigestRequest{To: api.Recipients}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/defaults/overrides", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/defaults", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/defaults", func(*orgFixture) any {
		// Valid, within every fixture Entra tenant's passwordLifetime
		// policy, and different from the target's, sync interval included,
		// so a write would show.
		d := builtinDefaults()
		d.Lifetime.MaxDays = 365
		d.RotationThreshold = api.DaysDefault{Days: lockedSchedule().RotationThresholdDays, Locked: true}
		d.SyncIntervalSeconds = 45
		return d
	}).with(func(from, _ *orgFixture) []attack {
		// Defaults that only the target's Entra tenants' policies would
		// refuse are checked against the attacker's own Entra tenants, and
		// a refusal names none of the target's (the leak check).
		d := builtinDefaults()
		d.Lifetime = api.LifetimeDefault{Days: 730, MaxDays: 730}
		d.RotationThreshold = api.DaysDefault{Days: 22}
		return []attack{{path: "/api/v1/orgs/" + from.slug + "/defaults", body: d}}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/mail-connection", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/mail-connection", func(*orgFixture) any {
		secret := "attacker-client-secret"
		return api.SetMailConnectionRequest{TenantId: uuid.New(), ClientId: uuid.New(), SenderMailbox: "attacker@contoso.example", ClientSecret: &secret}
	}),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/mail-connection/self-rotation", func(*orgFixture) any {
		return api.SetSelfRotationRequest{Enabled: false}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/mail-connection/test", func(*orgFixture) any {
		return api.SendTestEmailRequest{To: "attacker@contoso.example"}
	}),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/notification-deliveries", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/subscriptions", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/subscriptions", subscriptionOn).with(func(from, to *orgFixture) []attack {
		// A rule in your own Organization can't name another's Entra
		// tenant, Team, app registration or client secret.
		var out []attack
		for _, b := range crossOrgRules(to) {
			out = append(out, attack{path: "/api/v1/orgs/" + from.slug + "/subscriptions", body: b, want: []int{http.StatusNotFound}})
		}
		return out
	}),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}", subscriptionOn).with(func(from, to *orgFixture) []attack {
		// Nor reach another Organization's Subscription through your own.
		return []attack{{
			path: "/api/v1/orgs/" + from.slug + "/subscriptions/" + to.subscriptionID.String(),
			body: subscriptionOn(from), want: []int{http.StatusNotFound},
		}}
	}),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}", nil).with(func(from, to *orgFixture) []attack {
		return []attack{{path: "/api/v1/orgs/" + from.slug + "/subscriptions/" + to.subscriptionID.String(), want: []int{http.StatusNotFound}}}
	}),
	{
		// Previewing a rule that names another Organization's objects finds
		// nothing, and says nothing of them.
		method: http.MethodPost, path: "/api/v1/orgs/{orgSlug}/subscription-preview",
		attacks: func(from, to *orgFixture) []attack {
			out := []attack{{path: "/api/v1/orgs/" + to.slug + "/subscription-preview", body: api.SubscriptionRule{}, want: []int{http.StatusNotFound}}}
			for _, b := range crossOrgRules(to) {
				out = append(out, attack{path: "/api/v1/orgs/" + from.slug + "/subscription-preview", body: b.Rule, want: []int{http.StatusNotFound}})
			}
			return out
		},
	},
	{
		method: http.MethodPut, path: "/api/v1/me/default-organization",
		attacks: func(_, to *orgFixture) []attack {
			return []attack{{path: "/api/v1/me/default-organization", body: api.SetDefaultOrganizationRequest{Slug: to.slug}, want: []int{http.StatusNotFound}}}
		},
	},
	{
		method: http.MethodGet, path: "/api/v1/me",
		attacks: func(_, _ *orgFixture) []attack {
			return []attack{{path: "/api/v1/me", want: []int{http.StatusOK}}}
		},
	},
	{
		method: http.MethodGet, path: "/api/v1/me/invitations",
		attacks: func(_, _ *orgFixture) []attack {
			return []attack{{path: "/api/v1/me/invitations"}}
		},
	},
	{
		// Only the Account's own Teams, in its own Organizations.
		method: http.MethodGet, path: "/api/v1/me/teams",
		attacks: func(_, _ *orgFixture) []attack {
			return []attack{{path: "/api/v1/me/teams", want: []int{http.StatusOK}}}
		},
	},
	{
		method: http.MethodPost, path: "/api/v1/me/invitations/{invitationId}/accept",
		attacks: func(_, to *orgFixture) []attack {
			return []attack{{path: "/api/v1/me/invitations/" + to.invitationID.String() + "/accept", want: []int{http.StatusNotFound}}}
		},
	},
	{
		method: http.MethodPost, path: "/api/v1/me/invitations/{invitationId}/decline",
		attacks: func(_, to *orgFixture) []attack {
			return []attack{{path: "/api/v1/me/invitations/" + to.invitationID.String() + "/decline", want: []int{http.StatusNotFound}}}
		},
	},
}

// notOrgScoped are the operations that touch no Organization's data and
// take no Organization or object of one, so TestOrganizationIsolation has
// nothing to attack. Each says why. Think twice before adding to it.
var notOrgScoped = map[string]string{
	"GET /api/v1/meta":                "deployment metadata",
	"GET /api/v1/auth/login":          "starts sign-in; no session or Organization",
	"GET /api/v1/auth/callback":       "finishes sign-in; lands on the page it started from, which the web app checks like any other, or in the Account's own Default Organization",
	"GET /api/v1/auth/fake/authorize": "the fake identity provider's page",
	"POST /api/v1/auth/logout":        "ends the caller's own session",
	// The operator console is platform-level by design: it lists every
	// Organization but nothing inside one.
	// TestOnlyPlatformOperatorsUseTheConsole covers who may use it.
	"GET /api/v1/platform/organizations":            "platform-level, Platform operators only",
	"POST /api/v1/platform/organizations":           "platform-level, Platform operators only",
	"GET /api/v1/platform/operators":                "platform-level, Platform operators only",
	"POST /api/v1/platform/operators":               "platform-level, Platform operators only",
	"DELETE /api/v1/platform/operators/{accountId}": "platform-level, Platform operators only",
	"GET /api/v1/platform/audit":                    "platform-level, Platform operators only; only platform actions",
}

type isolationEndpoint struct {
	method, path string
	// attacks are the requests an Account in from sends to try to reach to.
	attacks func(from, to *orgFixture) []attack
}

// with adds attacks, such as ones that name the other Organization's
// Accounts from inside the attacker's own.
func (ep isolationEndpoint) with(more func(from, to *orgFixture) []attack) isolationEndpoint {
	base := ep.attacks
	ep.attacks = func(from, to *orgFixture) []attack { return append(base(from, to), more(from, to)...) }
	return ep
}

// attack is one request, which must be valid: the test fails on a 400,
// which would mean the handler never ran. If want is empty, any other
// status is fine; the test still checks the response leaks nothing of the
// target Organization.
type attack struct {
	path string
	body any
	want []int
}

// orgScoped is an endpoint under /api/v1/orgs/{orgSlug}. It's attacked
// twice: with the target Organization's slug, which must answer 404 as if
// it didn't exist; and with the attacker's own slug but the target's IDs,
// which mustn't find them.
func orgScoped(method, path string, body func(to *orgFixture) any) isolationEndpoint {
	return orgScopedQuery(method, path, "", body)
}

// orgScopedQuery is orgScoped for an endpoint that needs a query string,
// which may hold the path's placeholders, and {adminId} for the target
// Organization's admin.
func orgScopedQuery(method, path, query string, body func(to *orgFixture) any) isolationEndpoint {
	fill := func(slug string, to *orgFixture) string {
		target := path
		if query != "" {
			target += "?" + query
		}
		return strings.NewReplacer(
			"{orgSlug}", slug,
			"{accountId}", to.memberID.String(),
			"{invitationId}", to.invitationID.String(),
			"{teamId}", to.teamID.String(),
			"{tenantId}", to.tenantID.String(),
			"{adminId}", to.admin.accountID.String(),
			"{appRegistrationId}", to.appRegistrationID.String(),
			"{clientSecretId}", to.clientSecretID.String(),
			"{claimRequestId}", to.claimRequestID.String(),
			"{membershipRequestId}", to.membershipRequestID.String(),
			"{transferRequestId}", to.transferRequestID.String(),
			"{bindingId}", to.bindingID.String(),
			"{keyId}", to.clientSecretKeyID.String(),
			"{subscriptionId}", to.subscriptionID.String(),
			"{addressId}", to.extraAddressID.String(),
			"{vaultId}", to.vaultID.String(),
			"{connectionId}", to.keyVaultConnectionID.String(),
			"{bulkActionId}", to.bulkActionID.String(),
		).Replace(target)
	}
	hasIDs := strings.Contains(path, "{accountId}") || strings.Contains(path, "{invitationId}") ||
		strings.Contains(path, "{teamId}") || strings.Contains(path, "{tenantId}") ||
		strings.Contains(path, "{appRegistrationId}") || strings.Contains(path, "{clientSecretId}") ||
		strings.Contains(path, "{claimRequestId}") || strings.Contains(path, "{membershipRequestId}") ||
		strings.Contains(path, "{transferRequestId}") || strings.Contains(path, "{bindingId}") || strings.Contains(path, "{keyId}") ||
		strings.Contains(path, "{subscriptionId}") || strings.Contains(path, "{addressId}") ||
		strings.Contains(path, "{vaultId}") || strings.Contains(path, "{connectionId}") || strings.Contains(path, "{bulkActionId}")
	return isolationEndpoint{method: method, path: path, attacks: func(from, to *orgFixture) []attack {
		var b any
		if body != nil {
			b = body(to)
		}
		own := attack{path: fill(from.slug, to), body: b}
		if hasIDs {
			own.want = []int{http.StatusNotFound, http.StatusForbidden}
		}
		return []attack{
			{path: fill(to.slug, to), body: b, want: []int{http.StatusNotFound}},
			own,
		}
	}}
}

// lockedSchedule is a Rotation schedule both Organizations' defaults allow: they
// lock the Heads-up email to its value at first, and the rotation once an attack
// has saved its attacker's own defaults. So a refusal is never for its values.
func lockedSchedule() api.RotationSchedule {
	s := builtinSchedule()
	s.HeadsUpOffsetDays, s.RotationThresholdDays = 77, 21
	return s
}

// orgFixture is one Organization in the isolation test, with an Organization
// admin, a member who isn't, a pending Invitation, a Team that both own, an
// Entra tenant whose app registration the Team claims and another it has a
// pending claim request for, and a Mail connection that has sent a test
// email.
type orgFixture struct {
	id, memberID, invitationID, teamID uuid.UUID
	slug, name, inviteEmail, teamName  string
	// memberName is the display name of the member memberID names, which
	// no other Organization's member has.
	memberName    string
	admin, member *browser
	// An Entra tenant, synced from the fake Graph, one of its app
	// registrations, and one of that app registration's client secrets.
	tenantID          uuid.UUID
	appRegistrationID uuid.UUID
	clientSecretID    uuid.UUID
	// clientSecretKeyID is that client secret's key ID: superseded once
	// the binding below has rotated.
	clientSecretKeyID   uuid.UUID
	tenantName, appName string
	connectionClientID  uuid.UUID
	connectionSecret    string
	// The app registration the Team has a pending claim request for, the
	// request, and its justification.
	requestedAppID, claimRequestID uuid.UUID
	requestedAppName               string
	// A second Team, which the member has a pending Membership request to
	// join, and the request.
	joinTeamID, membershipRequestID uuid.UUID
	joinTeamName                    string
	// A Transfer request of the claimed app registration from the Team to
	// the second, which its Team owners declined.
	transferRequestID uuid.UUID
	// The Mail connection, and the address its test email went to.
	mail          api.SetMailConnectionRequest
	testRecipient string
	// A Rotation binding on the claimed app registration, with a Note, and
	// the app registration's default.
	bindingID                  uuid.UUID
	vaultURI, keyVaultSecretID string
	// A Registered vault, at the binding's vault URI, shared with the Team.
	vaultID   uuid.UUID
	vaultName string
	// keyVaultConnectionID is a Key Vault connection, whose client ID is
	// keyVaultClientID. claimedAppID is the client ID of the app registration
	// its Team claims.
	keyVaultConnectionID   uuid.UUID
	keyVaultConnectionName string
	keyVaultClientID       uuid.UUID
	claimedAppID           uuid.UUID
	// The Organization admin's own Subscription, on the claimed app
	// registration.
	subscriptionID uuid.UUID
	// bulkActionID is a bulk action its admin prepared, of every app
	// registration, and claimBulkActionID a bulk Claim of them.
	bulkActionID, claimBulkActionID uuid.UUID
	// One of the Team's extra addresses.
	extraAddressID uuid.UUID
	extraAddress   string
	// One of the Organization digest's extra addresses.
	orgExtraAddressID uuid.UUID
	orgExtraAddress   string
	// One of Organization admin email's extra addresses.
	adminExtraAddressID uuid.UUID
	adminExtraAddress   string
}

// subscriptionOn is a Subscription to Expired on the fixture's claimed app
// registration.
func subscriptionOn(f *orgFixture) any {
	return api.SubscriptionRequest{
		EventKinds: []api.SubscriptionEventKind{api.SubscriptionEventKind(notify.KindExpired)},
		Rule:       api.SubscriptionRule{AppRegistrationIds: &[]uuid.UUID{f.appRegistrationID}},
	}
}

// crossOrgRules are Subscriptions whose rules name each kind of object of
// the fixture's Organization.
func crossOrgRules(f *orgFixture) []api.SubscriptionRequest {
	kinds := []api.SubscriptionEventKind{api.SubscriptionEventKind(notify.KindExpired)}
	return []api.SubscriptionRequest{
		{EventKinds: kinds, Rule: api.SubscriptionRule{EntraTenantIds: &[]uuid.UUID{f.tenantID}}},
		{EventKinds: kinds, Rule: api.SubscriptionRule{TeamIds: &[]uuid.UUID{f.teamID}}},
		{EventKinds: kinds, Rule: api.SubscriptionRule{AppRegistrationIds: &[]uuid.UUID{f.appRegistrationID}}},
		{EventKinds: kinds, Rule: api.SubscriptionRule{ClientSecret: &api.SubscriptionClientSecret{
			AppRegistrationId: f.appRegistrationID, KeyId: f.clientSecretKeyID,
		}}},
	}
}

// secrets are the things that no response to anyone outside the
// Organization may contain.
func (f *orgFixture) secrets() []string {
	return []string{
		f.id.String(), f.memberID.String(), f.memberName, f.invitationID.String(), f.inviteEmail, f.name, f.teamID.String(), f.teamName,
		f.tenantID.String(), f.tenantName, f.appName, f.connectionClientID.String(),
		f.appRegistrationID.String(), f.clientSecretID.String(), f.noteText(),
		f.requestedAppID.String(), f.requestedAppName, f.claimRequestID.String(), f.justification(),
		f.joinTeamID.String(), f.joinTeamName, f.membershipRequestID.String(), f.joinMessage(), f.transferRequestID.String(),
		f.mail.TenantId.String(), f.mail.ClientId.String(), f.mail.SenderMailbox, *f.mail.ClientSecret, f.testRecipient,
		f.bindingID.String(), f.vaultURI, f.keyVaultSecretID, f.clientSecretKeyID.String(),
		f.subscriptionID.String(), f.extraAddressID.String(), f.extraAddress,
		f.orgExtraAddressID.String(), f.orgExtraAddress,
		f.adminExtraAddressID.String(), f.adminExtraAddress,
		f.vaultID.String(), f.vaultName,
		f.keyVaultConnectionID.String(), f.keyVaultConnectionName, f.keyVaultClientID.String(), f.keyVaultClientSecret(),
	}
}

// keyVaultClientSecret is the client secret of each Organization's Key Vault
// connection.
func (f *orgFixture) keyVaultClientSecret() string { return "vault-writer-secret-of-" + f.slug }

// justification is the justification of each Organization's claim
// request.
func (f *orgFixture) justification() string {
	return "The " + f.teamName + " Team runs it"
}

// joinMessage is the message of each Organization's Membership request.
func (f *orgFixture) joinMessage() string {
	return "Let me into " + f.joinTeamName
}

// noteText is the Note each Organization keeps on its app registration.
func (f *orgFixture) noteText() string {
	return "Owned by the " + f.teamName + " Team"
}

// setUpMail gives the fixture's Organization a Mail connection and sends a
// test email through it.
func (h *harness) setUpMail(f *orgFixture) {
	h.t.Helper()
	secret := "client-secret-of-" + f.slug
	f.mail = api.SetMailConnectionRequest{TenantId: uuid.New(), ClientId: uuid.New(), SenderMailbox: "lookout-" + f.slug + "@contoso.example", ClientSecret: &secret}
	wantStatus(h.t, h.call(f.admin, http.MethodPut, "/api/v1/orgs/"+f.slug+"/mail-connection", f.mail), http.StatusOK)
	f.testRecipient = "test-" + f.slug + "@contoso.example"
	wantStatus(h.t, h.call(f.admin, http.MethodPost, "/api/v1/orgs/"+f.slug+"/mail-connection/test", api.SendTestEmailRequest{To: f.testRecipient}), http.StatusOK)
}

// TestOrganizationIsolation proves that an Account in one Organization can't
// read or change another through any endpoint, whatever its role there and
// even as a Platform operator.
func TestOrganizationIsolation(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")

	// Alpha: Avery (Platform operator) is its Organization admin, Blake a
	// member.
	h.createOrg(avery, "Alpha Widgets", "alpha")
	blake := h.join(avery, "alpha", "member")
	alpha := &orgFixture{
		slug: "alpha", name: "Alpha Widgets", admin: avery, member: blake, memberID: blake.accountID, memberName: fakeIdentity("member").DisplayName,
		inviteEmail: "pending-alpha@contoso.example",
	}
	alpha.invitationID = h.invite(avery, "alpha", alpha.inviteEmail).Id

	// Bravo: Avery creates it, hands it to Dana and leaves, so Avery is a
	// Platform operator who isn't a member. Its plain member, Erin, never
	// signs in.
	h.createOrg(avery, "Bravo Gadgets", "bravo")
	dana := h.join(avery, "bravo", "invitee")
	wantStatus(t, h.setRole(avery, "bravo", dana.accountID, api.RoleAdmin), http.StatusOK)
	wantStatus(t, h.call(avery, http.MethodDelete, "/api/v1/orgs/bravo/members/"+avery.accountID.String(), nil), http.StatusNoContent)
	bravo := &orgFixture{slug: "bravo", name: "Bravo Gadgets", admin: dana, inviteEmail: "pending-bravo@fabrikam.example"}
	bravo.invitationID = h.invite(dana, "bravo", bravo.inviteEmail).Id
	bravo.memberName = "Erin Member"
	bravo.memberID = h.seedMember(t, "bravo", bravo.memberName)

	// Both have saved, Locked defaults, so there's something to read and
	// change.
	for _, f := range []*orgFixture{alpha, bravo} {
		d := builtinDefaults()
		d.HeadsUpOffset = api.DaysDefault{Days: lockedSchedule().HeadsUpOffsetDays, Locked: true}
		wantStatus(t, h.setDefaults(f.admin, f.slug, d), http.StatusOK)
	}

	alpha.teamName, bravo.teamName = "Alpha Payments", "Bravo Billing"
	for _, f := range []*orgFixture{alpha, bravo} {
		if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = $1`, f.slug).Scan(&f.id); err != nil {
			t.Fatal(err)
		}
		f.teamID = h.createTeam(f.admin, f.slug, f.teamName).Id
		wantStatus(t, h.addTeamMember(f.admin, f.slug, f.teamID, f.memberID, api.TeamRoleOwner), http.StatusCreated)
		h.setUpMail(f)
		// The Team has an extra address, in the Mail connection's domain.
		f.extraAddress = "list-" + f.slug + "@" + notify.AddressDomain(f.mail.SenderMailbox)
		res := h.call(f.admin, http.MethodPost, "/api/v1/orgs/"+f.slug+"/teams/"+f.teamID.String()+"/email/addresses",
			api.AddTeamExtraAddressRequest{Address: f.extraAddress})
		wantStatus(t, res, http.StatusCreated)
		f.extraAddressID = decode[api.TeamExtraAddressAdded](t, res).ExtraAddress.Id
		// And the Organization digest has one.
		f.orgExtraAddress = "digest-" + f.slug + "@" + notify.AddressDomain(f.mail.SenderMailbox)
		res = h.call(f.admin, http.MethodPost, "/api/v1/orgs/"+f.slug+"/organization-digest/extra/addresses",
			api.AddOrganizationDigestExtraAddressRequest{Address: f.orgExtraAddress, Version: api.OrganizationDigestExtraVersionAdmin})
		wantStatus(t, res, http.StatusCreated)
		f.orgExtraAddressID = decode[api.OrganizationDigestExtraAddressAdded](t, res).ExtraAddress.Id
		// And Organization admin email has one.
		f.adminExtraAddress = "admins-" + f.slug + "@" + notify.AddressDomain(f.mail.SenderMailbox)
		res = h.call(f.admin, http.MethodPost, "/api/v1/orgs/"+f.slug+"/organization-admin-email/addresses",
			api.AddOrganizationAdminExtraAddressRequest{Address: f.adminExtraAddress})
		wantStatus(t, res, http.StatusCreated)
		f.adminExtraAddressID = decode[api.OrganizationAdminExtraAddressAdded](t, res).ExtraAddress.Id
		// A second Team, which the member has asked to join. Bravo's member
		// never signs in, so the request goes straight in.
		f.joinTeamName = f.teamName + " Joiners"
		f.joinTeamID = h.createTeam(f.admin, f.slug, f.joinTeamName).Id
		if err := h.pool.QueryRow(t.Context(), `INSERT INTO membership_requests (organization_id, team_id, team_name, requested_by, message)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`, f.id, f.joinTeamID, f.joinTeamName, f.memberID, f.joinMessage()).Scan(&f.membershipRequestID); err != nil {
			t.Fatal(err)
		}
	}

	// Each registers one of the fake Graph's Entra tenants, which syncs.
	for _, reg := range []struct {
		f         *orgFixture
		seed      azure.FakeTenantSeed
		app       string
		requested string
	}{
		{alpha, azure.FakeTenants[0], "Contoso Payroll API", "Contoso HR Portal"},
		{bravo, azure.FakeTenants[1], "Fabrikam Orders", "Fabrikam Website"},
	} {
		f := reg.f
		f.tenantID, f.connectionClientID, f.appName = reg.seed.TenantID, reg.seed.ClientID, reg.app
		f.connectionSecret = reg.seed.ClientSecret
		f.tenantName = reg.seed.DisplayName + " tenant of " + f.slug
		h.registerFakeTenant(f.admin, f.slug, reg.seed, f.tenantName)
		h.sync(f.tenantID)
		app := findApp(h.appRegistrations(f.admin, f.slug, ""), f.appName)
		if app == nil || len(app.ClientSecrets) == 0 {
			t.Fatalf("%s's Entra tenant didn't sync %q with its client secrets", f.slug, f.appName)
		}
		f.appRegistrationID, f.clientSecretID, f.clientSecretKeyID = app.Id, app.ClientSecrets[0].Id, app.ClientSecrets[0].KeyId
		// Each has Notes to read and change, at version 1.
		wantStatus(t, h.setNote(f.admin, f.slug, app.Id, nil, f.noteText(), 0), http.StatusOK)
		wantStatus(t, h.setNote(f.admin, f.slug, app.Id, &f.clientSecretID, f.noteText(), 0), http.StatusOK)
		// Its Team claims that app registration, to release, and has a
		// pending claim request for another, to approve, deny or cancel.
		claimPath := "/api/v1/orgs/" + f.slug + "/app-registrations/"
		wantStatus(t, h.call(f.admin, http.MethodPost, claimPath+app.Id.String()+"/claim",
			api.ClaimAppRegistrationRequest{TeamId: f.teamID}), http.StatusOK)
		// The claimed app registration has a Rotation binding, with a Note.
		h.allowUnregisteredVaults(f.admin, f.slug)
		f.vaultURI = "https://" + f.slug + "-isolated.vault.azure.net/"
		f.keyVaultSecretID = f.slug + "-isolated-client-secret"
		res := h.call(f.admin, http.MethodPost, claimPath+app.Id.String()+"/bindings", api.CreateRotationBindingRequest{
			ClientSecretId: new(f.clientSecretID), VaultUri: new(f.vaultURI), KeyVaultSecretName: f.keyVaultSecretID,
			Note: new(f.noteText()), Schedule: lockedSchedule(),
		})
		wantStatus(t, res, http.StatusCreated)
		f.bindingID = decode[api.RotationBinding](t, res).Id
		// Its vault is registered, and shared with the Team.
		f.vaultName = "Vault of " + f.teamName
		res = h.call(f.admin, http.MethodPost, "/api/v1/orgs/"+f.slug+"/key-vaults", api.RegisterKeyVaultRequest{
			Name: f.vaultName, VaultUri: f.vaultURI, Connection: *entraRef(f.tenantID), Sharing: api.SetRegisteredVaultSharing{TeamIds: &[]uuid.UUID{f.teamID}},
		})
		wantStatus(t, res, http.StatusCreated)
		f.vaultID = decode[api.RegisteredVault](t, res).Id
		// It has a Key Vault connection.
		f.keyVaultConnectionName, f.keyVaultClientID, f.claimedAppID = "Vault writer of "+f.slug, uuid.New(), app.AppId
		res = h.call(f.admin, http.MethodPost, "/api/v1/orgs/"+f.slug+"/key-vault-connections", api.CreateKeyVaultConnectionRequest{
			DisplayName: f.keyVaultConnectionName, TenantId: f.tenantID, ClientId: f.keyVaultClientID, ClientSecret: new(f.keyVaultClientSecret()),
		})
		wantStatus(t, res, http.StatusCreated)
		f.keyVaultConnectionID = decode[api.KeyVaultConnection](t, res).Id
		// Its Team's default Key Vault is its vault.
		wantStatus(t, h.call(f.admin, http.MethodPut, "/api/v1/orgs/"+f.slug+"/teams/"+f.teamID.String()+"/rotation-defaults",
			api.SetTeamRotationDefaultsRequest{Vault: &api.SetTeamDefaultVault{VaultUri: &f.vaultURI}, Version: 0}), http.StatusOK)
		requested := findApp(h.appRegistrations(f.admin, f.slug, ""), reg.requested)
		f.requestedAppID, f.requestedAppName = requested.Id, requested.DisplayName
		res = h.call(f.admin, http.MethodPost, claimPath+requested.Id.String()+"/claim-requests",
			api.CreateClaimRequestRequest{TeamId: f.teamID, Justification: f.justification()})
		wantStatus(t, res, http.StatusCreated)
		f.claimRequestID = decode[api.ClaimRequest](t, res).Id
		// The Team once offered the claimed app registration to the second.
		if err := h.pool.QueryRow(t.Context(), `INSERT INTO transfer_requests (organization_id, app_registration_id, from_team_id,
				from_team_name, to_team_id, to_team_name, requested_by, status, decided_at, reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 'declined', now(), 'Not ours') RETURNING id`,
			f.id, app.Id, f.teamID, f.teamName, f.joinTeamID, f.joinTeamName, f.admin.accountID).Scan(&f.transferRequestID); err != nil {
			t.Fatal(err)
		}
		// Its admin subscribes.
		res = h.call(f.admin, http.MethodPost, "/api/v1/orgs/"+f.slug+"/subscriptions", subscriptionOn(f))
		wantStatus(t, res, http.StatusCreated)
		f.subscriptionID = decode[api.Subscription](t, res).Id
		// Its admin prepares a bulk action of every app registration.
		res = h.call(f.admin, http.MethodPost, "/api/v1/orgs/"+f.slug+"/bulk-actions", api.PrepareBulkActionRequest{
			Action: "app_registrations.clean_up_expired", Selection: api.BulkSelection{Query: &api.AppRegistrationListQuery{}},
		})
		wantStatus(t, res, http.StatusCreated)
		f.bulkActionID = decode[api.BulkAction](t, res).Id
		// And a bulk Claim of every app registration.
		res = h.call(f.admin, http.MethodPost, "/api/v1/orgs/"+f.slug+"/bulk-actions", api.PrepareBulkActionRequest{
			Action: "app_registrations.claim", Selection: api.BulkSelection{Query: &api.AppRegistrationListQuery{}},
		})
		wantStatus(t, res, http.StatusCreated)
		f.claimBulkActionID = decode[api.BulkAction](t, res).Id
	}
	// Each binding's first rotation, which emails its Team.
	for id, err := range h.rotateAll() {
		if err != nil {
			t.Fatalf("rotate binding %s: %v", id, err)
		}
	}
	h.deliverAll()
	// Every binding differs from the current defaults, so the list of those
	// has something to give away.
	h.exec(`UPDATE rotation_bindings SET lifetime_days = lifetime_days + 7`)

	// Morgan is in both: an Organization admin of bravo, and a plain member
	// of alpha who is a Team owner of its Team. She signs in as any
	// Account does; her session reads both roles afresh for each request.
	morganID := h.seedMember(t, "alpha", "Morgan Both")
	h.exec(`INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, bravo.id, morganID)
	wantStatus(t, h.addTeamMember(avery, "alpha", alpha.teamID, morganID, api.TeamRoleOwner), http.StatusCreated)
	morgan := h.sessionFor(morganID)

	for _, tc := range []struct {
		name     string
		attacker *browser
		from, to *orgFixture
		// inBoth says the attacker is a member of to too, so only the
		// attacks through from's slug apply: through to's own, the
		// attacker acts as the member they are.
		inBoth bool
	}{
		{"Organization admin and Platform operator", avery, alpha, bravo, false},
		{"member", blake, alpha, bravo, false},
		{"Organization admin the other way", dana, bravo, alpha, false},
		// Slug confusion: authorization follows the slug, and every object
		// a request names must belong to the slug's Organization, whatever
		// the Account may do in the object's own.
		{"admin of one and member of the other, through the admin's slug", morgan, bravo, alpha, true},
		{"Team owner in both, through the member's slug", morgan, alpha, bravo, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := h.orgState(t, tc.to.id)
			for _, ep := range isolationEndpoints {
				for _, a := range ep.attacks(tc.from, tc.to) {
					if tc.inBoth && !throughSlug(a.path, tc.from.slug) {
						continue
					}
					res := h.call(tc.attacker, ep.method, a.path, a.body)
					if res.StatusCode == http.StatusBadRequest {
						t.Errorf("%s %s: 400, so the handler never ran: give the attack a valid request\n%s", ep.method, a.path, res.Body)
					}
					if len(a.want) > 0 && !slices.Contains(a.want, res.StatusCode) {
						t.Errorf("%s %s: status %d, want one of %v\n%s", ep.method, a.path, res.StatusCode, a.want, res.Body)
					}
					for _, s := range tc.to.secrets() {
						if strings.Contains(string(res.Body), s) {
							t.Errorf("%s %s leaks %q of the other Organization:\n%s", ep.method, a.path, s, res.Body)
						}
					}
				}
			}
			if after := h.orgState(t, tc.to.id); after != before {
				t.Errorf("the other Organization changed:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

// TestIsolationCoversEveryEndpoint fails when an operation in openapi.yaml
// is in neither isolationEndpoints nor notOrgScoped, or in both.
func TestIsolationCoversEveryEndpoint(t *testing.T) {
	t.Parallel()
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	for _, ep := range isolationEndpoints {
		covered[ep.method+" "+ep.path] = true
	}
	inSpec := map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			op := method + " " + path
			inSpec[op] = true
			_, exempt := notOrgScoped[op]
			switch {
			case covered[op] && exempt:
				t.Errorf("%s is in both isolationEndpoints and notOrgScoped: pick one", op)
			case !covered[op] && !exempt:
				t.Errorf("%s is in neither isolationEndpoints nor notOrgScoped: add it to isolationEndpoints, or to notOrgScoped with the reason the isolation test needn't cover it", op)
			}
			if strings.HasPrefix(path, httpapi.OrgPrefix) && exempt {
				t.Errorf("%s is under %s, so it can't be in notOrgScoped", op, httpapi.OrgPrefix)
			}
		}
	}
	for op := range covered {
		if !inSpec[op] {
			t.Errorf("isolationEndpoints lists %s, which isn't in openapi.yaml", op)
		}
	}
	for op := range notOrgScoped {
		if !inSpec[op] {
			t.Errorf("notOrgScoped lists %s, which isn't in openapi.yaml", op)
		}
	}
	// And every route open to plain members is a real route.
	for name, routes := range httpapi.MemberRouteLists {
		for pattern := range routes {
			method, path, _ := strings.Cut(pattern, " ")
			if spec.Paths.Find(path) == nil || spec.Paths.Find(path).GetOperation(method) == nil {
				t.Errorf("%s lists %q, which isn't in openapi.yaml", name, pattern)
			}
		}
	}
}

// TestNoPathParameterCapturesAnotherPath fails when one path in openapi.yaml
// has a literal segment where another, otherwise the same, has a parameter,
// such as /members/search beside /members/{accountId}. ServeMux would route
// the literal one's other methods to the parameter's operations, so it
// would answer them with the wrong Allow header, or worse.
func TestNoPathParameterCapturesAnotherPath(t *testing.T) {
	t.Parallel()
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	param := func(s string) bool { return strings.HasPrefix(s, "{") }
	paths := spec.Paths.InMatchingOrder()
	for _, a := range paths {
		for _, b := range paths {
			as, bs := strings.Split(a, "/"), strings.Split(b, "/")
			if a == b || len(as) != len(bs) {
				continue
			}
			captured, same := false, true
			for i := range as {
				switch {
				case as[i] == bs[i] || (param(as[i]) && param(bs[i])):
				case param(bs[i]):
					captured = true
				default:
					same = false
				}
			}
			if same && captured {
				t.Errorf("%s captures %s: give the literal segment a path no parameter can match, such as /orgs/{orgSlug}/member-search", b, a)
			}
		}
	}
}

// seedMember adds an Account that has never signed in to an Organization as
// a plain member, and returns its ID.
func (h *harness) seedMember(t *testing.T, slug, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := h.pool.QueryRow(t.Context(), `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES ($1, $2, $3) RETURNING id`, uuid.New(), uuid.New(), name).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`INSERT INTO organization_members (organization_id, account_id, role)
		SELECT id, $2, 'member' FROM organizations WHERE slug = $1`, slug, id)
	return id
}

// orgState is everything about an Organization, as one string to compare.
func (h *harness) orgState(t *testing.T, orgID uuid.UUID) string {
	t.Helper()
	var s string
	err := h.pool.QueryRow(t.Context(), `SELECT jsonb_build_object(
		'organization', (SELECT to_jsonb(o) FROM organizations o WHERE o.id = $1),
		'members', (SELECT jsonb_agg(m ORDER BY m.account_id) FROM organization_members m WHERE m.organization_id = $1),
		'invitations', (SELECT jsonb_agg(i ORDER BY i.id) FROM invitations i WHERE i.organization_id = $1),
		'teams', (SELECT jsonb_agg(t ORDER BY t.id) FROM teams t WHERE t.organization_id = $1),
		'teamMembers', (SELECT jsonb_agg(tm ORDER BY tm.team_id, tm.account_id) FROM team_members tm WHERE tm.organization_id = $1),
		'audit', (SELECT count(*) FROM audit_entries a WHERE a.organization_id = $1),
		'rotationDefaults', (SELECT to_jsonb(d) FROM organization_defaults d WHERE d.organization_id = $1),
		'teamRotationDefaults', (SELECT jsonb_agg(d ORDER BY d.team_id) FROM team_rotation_defaults d WHERE d.organization_id = $1),
		'defaults', (SELECT jsonb_agg(a.id ORDER BY a.id) FROM accounts a WHERE a.default_organization_id = $1),
		'entraTenants', (SELECT jsonb_agg(e ORDER BY e.tenant_id) FROM entra_tenants e WHERE e.organization_id = $1),
		'appRegistrations', (SELECT jsonb_agg(r ORDER BY r.id) FROM app_registrations r WHERE r.organization_id = $1),
		'clientSecrets', (SELECT count(*) FROM client_secrets s
			JOIN app_registrations r ON r.id = s.app_registration_id WHERE r.organization_id = $1),
		'notes', (SELECT jsonb_agg(n ORDER BY n.id) FROM notes n WHERE n.organization_id = $1),
		'claims', (SELECT jsonb_agg(c ORDER BY c.app_registration_id) FROM claims c WHERE c.organization_id = $1),
		'claimRequests', (SELECT jsonb_agg(r ORDER BY r.id) FROM claim_requests r WHERE r.organization_id = $1),
		'membershipRequests', (SELECT jsonb_agg(r ORDER BY r.id) FROM membership_requests r WHERE r.organization_id = $1),
		'rotationBindings', (SELECT jsonb_agg(b ORDER BY b.id) FROM rotation_bindings b WHERE b.organization_id = $1),
		'bindingClientSecrets', (SELECT jsonb_agg(c ORDER BY c.binding_id, c.key_id) FROM binding_client_secrets c
			JOIN rotation_bindings b ON b.id = c.binding_id WHERE b.organization_id = $1),
		'mailConnection', (SELECT to_jsonb(c) FROM mail_connections c WHERE c.organization_id = $1),
		'notificationEvents', (SELECT jsonb_agg(e ORDER BY e.id) FROM notification_events e WHERE e.organization_id = $1),
		'notificationDeliveries', (SELECT jsonb_agg(d ORDER BY d.id) FROM notification_deliveries d WHERE d.organization_id = $1),
		'teamDigests', (SELECT jsonb_agg(d ORDER BY d.team_id) FROM team_digest_settings d WHERE d.organization_id = $1),
		'organizationDigests', (SELECT jsonb_agg(d ORDER BY d.account_id) FROM organization_digest_settings d WHERE d.organization_id = $1),
		'digestRuns', (SELECT jsonb_agg(r ORDER BY r.id) FROM digest_runs r WHERE r.organization_id = $1),
		'teamExtraAddresses', (SELECT jsonb_agg(x ORDER BY x.id) FROM team_extra_addresses x WHERE x.organization_id = $1),
		'organizationDigestExtraAddresses', (SELECT jsonb_agg(x ORDER BY x.id) FROM organization_digest_extra_addresses x
			WHERE x.organization_id = $1),
		'organizationDigestExtraSchedule', (SELECT to_jsonb(s) FROM organization_digest_extra_schedule s WHERE s.organization_id = $1),
		'teamEmailOptOuts', (SELECT jsonb_agg(o ORDER BY o.team_id, o.account_id, o.email_group) FROM team_email_opt_outs o
			WHERE o.organization_id = $1),
		'organizationAdminEmailOptOuts', (SELECT jsonb_agg(o ORDER BY o.account_id, o.email_group) FROM organization_admin_email_opt_outs o
			WHERE o.organization_id = $1),
		'registeredVaults', (SELECT jsonb_agg(v ORDER BY v.id) FROM registered_vaults v WHERE v.organization_id = $1),
		'keyVaultConnections', (SELECT jsonb_agg(k ORDER BY k.id) FROM key_vault_connections k WHERE k.organization_id = $1),
		'registeredVaultTeams', (SELECT jsonb_agg(v ORDER BY v.registered_vault_id, v.team_id) FROM registered_vault_teams v
			WHERE v.organization_id = $1),
		'subscriptions', (SELECT jsonb_agg(s ORDER BY s.id) FROM subscriptions s WHERE s.organization_id = $1),
		'connectionSelfRotations', (SELECT jsonb_agg(c ORDER BY c.id) FROM connection_self_rotations c WHERE c.organization_id = $1),
		'rotationPendingClientSecrets', (SELECT jsonb_agg(p ORDER BY p.binding_id, p.key_id) FROM rotation_pending_client_secrets p
			JOIN rotation_bindings b ON b.id = p.binding_id WHERE b.organization_id = $1),
		-- The refresh budgets of its Entra tenants.
		'refreshBudgets', (SELECT jsonb_agg(r ORDER BY r.subject_id) FROM refresh_budgets r
			WHERE r.scope = 'entra_tenant' AND r.subject_id IN (SELECT tenant_id FROM entra_tenants WHERE organization_id = $1))
	)::text`, orgID).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
