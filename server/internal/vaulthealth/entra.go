package vaulthealth

import (
	"fmt"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// An Entra connection's health has three parts. Its syncs and, while vaults are
// reached with it, its Key Vault token, which a check of its own gets, as a Key
// Vault connection's does, are each kept as Next keeps a Key Vault connection's.
// A sync reaches Microsoft Graph alone, and needs a token for it: Entra can give
// one and refuse the other, as when Azure Key Vault's own enterprise application
// isn't enabled in the tenant. And its permissions: some syncs check them, and
// stop if its Write mode is Insufficient, which it is from the first such check
// that finds it until one doesn't, whatever the syncs between find.
// Organization admins are emailed about the connection as a whole, once,
// whichever part it is that fails.

// The problems of an Entra connection's syncs that aren't a
// azure.ConnectionProblem.
const (
	// ProblemSyncStopped is a sync that ran out of time before it finished. One
	// that the worker stopped decides nothing, and isn't stored.
	ProblemSyncStopped = "stopped"
	// ProblemWriteInsufficient is an Entra connection whose Write mode is
	// Insufficient: it has neither Application.Read.All nor
	// Application.ReadWrite.All.
	ProblemWriteInsufficient = "write_insufficient"
	// problemUnchecked is a part of an Entra connection's health that wasn't
	// checked since its client secret was saved, or its Key Vault token that never
	// was, though vaults are reached with it: it isn't failing, nor does it work.
	// It's never stored.
	problemUnchecked = "unchecked"
)

// OfSync is the outcome of a sync of an Entra connection that found p, a
// azure.ConnectionProblem or ProblemSyncStopped. As a check of a Key Vault
// connection's, one that may pass makes the connection failing only once syncs
// have failed for RetryAfterFailure: one that fails, as when it's throttled,
// or runs out of time, decides nothing. One that the worker stops is no
// outcome at all, and isn't recorded.
func OfSync(p string) Outcome {
	if p == ProblemSyncStopped {
		return Outcome{Problem: p, Class: MayPass}
	}
	return OfConnection(azure.ConnectionProblem(p))
}

// MinFailedSyncs is how many syncs of an Entra connection in a row must have
// failed, for what may pass, for it to be failing, besides RetryAfterFailure from
// the first to the latest: one that ran late, or two either side of a deploy, are
// no outage, and syncs that keep failing are one, however far apart they run.
const MinFailedSyncs int32 = 3

// NextOfSync is Next, for an Entra connection's syncs, after failures had
// failed in a row: what may pass makes it failing once MinFailedSyncs have
// failed in a row, with none passing between, and RetryAfterFailure has passed
// from the first to the latest, whatever the gaps between them. It returns how
// many have failed in a row now.
func NextOfSync(prev State, failures int32, o Outcome, saved, at time.Time) (State, int32) {
	next := Next(prev, o, saved, at)
	n := int32(0)
	if next.FirstFailure != nil {
		n = 1
		if prev.Problem != nil && prev.FirstFailure != nil && next.FirstFailure.Equal(*prev.FirstFailure) {
			n = failures + 1
		}
	}
	if o.Class == MayPass && prev.FailingSince() == nil && next.Since != nil && n < MinFailedSyncs {
		next.Since = nil
	}
	return next, n
}

// EntraPart is which part of an Entra connection's health something is about.
type EntraPart int

// The parts.
const (
	// PartNone is none: it works.
	PartNone EntraPart = iota
	// PartSync is its syncs.
	PartSync
	// PartKeyVault is its Key Vault token.
	PartKeyVault
	// PartPermissions is its permissions, as the checks that some syncs make find
	// them.
	PartPermissions
)

// Entra is what's known of an Entra connection's health.
type Entra struct {
	// Sync is what its syncs found: its TestedAt is that of the last, if any.
	// KeyVault is what its Key Vault token's checks found, and Permissions what
	// the checks of its permissions did: failing since the first that found its
	// Write mode Insufficient, while the last did.
	Sync, KeyVault, Permissions State
	// Unchecked means that vaults are reached with it, and its Key Vault token
	// wasn't checked with its client secret: it was never checked, or before
	// that was saved. SyncPending and PermissionsPending mean no sync has
	// finished, or checked its permissions, since its client secret was saved,
	// which clears what was known of them.
	Unchecked, SyncPending, PermissionsPending bool
}

// At is the connection as a whole, as Decide takes it, at at, and which part
// that's about. Of the parts that are failing, it's the one failing since the
// earliest, its syncs, then its permissions, if they're since the same time;
// failing since then, with what that part found. Otherwise, one that has a
// problem: its syncs', or its Key Vault token's, which isn't failing. Otherwise
// a part that wasn't checked since its client secret was saved, or its Key Vault
// token that never was: neither failing nor working. Otherwise it works.
func (e Entra) At(at time.Time) (State, EntraPart) {
	part, s := PartNone, State{}
	var since *time.Time
	for _, p := range []struct {
		part EntraPart
		s    State
	}{{PartSync, e.Sync}, {PartPermissions, e.Permissions}, {PartKeyVault, e.KeyVault}} {
		if f := p.s.FailingSince(); f != nil && (since == nil || f.Before(*since)) {
			part, s, since = p.part, p.s, f
		}
	}
	switch {
	case since != nil:
	case e.Sync.Problem != nil:
		part, s = PartSync, e.Sync
	case e.KeyVault.Problem != nil:
		part, s = PartKeyVault, e.KeyVault
	case e.Unchecked || e.SyncPending || e.PermissionsPending:
		p := problemUnchecked
		return State{TestedAt: &at, Problem: &p}, PartKeyVault
	}
	s.TestedAt = &at
	return s, part
}

// syncCauses are why an Entra connection's syncs fail, for an email about it.
// Stops means that it gets no token at all, so neither syncs nor rotations nor
// vaults work; the others stop syncs, and may stop rotations.
var syncCauses = map[string]Cause{
	string(azure.ProblemInvalidSecret): {
		"Entra refuses the connection’s client secret.", "Entra was refusing the connection’s client secret.", true,
		"Check that what was saved is the client secret’s value, not its ID, that it belongs to the connection’s client ID, and that it wasn’t removed in Entra. " +
			"If it isn’t right, edit the Entra tenant on the Entra tenants page in Lookout, and enter a new one.",
	},
	string(azure.ProblemSecretExpired): {
		"The connection’s client secret has expired.", "The connection’s client secret had expired.", true,
		"Create a new client secret on the connection’s app registration in Entra. Then edit the Entra tenant on the Entra tenants page in Lookout, and enter it.",
	},
	string(azure.ProblemClientSecretUnreadable): {
		"Lookout can’t decrypt the connection’s client secret.", "Lookout couldn’t decrypt the connection’s client secret.", true,
		"Edit the Entra tenant on the Entra tenants page in Lookout, and enter its client secret again, or ask whoever runs Lookout to check its master keys.",
	},
	string(azure.ProblemTenantNotFound): {
		"Entra doesn’t know the Entra tenant’s ID.", "Entra didn’t know the Entra tenant’s ID.", true,
		"Check in the Entra admin center that the tenant still exists.",
	},
	string(azure.ProblemAppNotFound): {
		"Entra has no app registration with the connection’s client ID in the tenant.", "Entra had no app registration with the connection’s client ID in the tenant.", true,
		"Check in Entra that the connection’s app registration still exists in the tenant. Restore it if it was deleted, " +
			"or edit the Entra tenant on the Entra tenants page in Lookout, and enter another one’s client ID and client secret.",
	},
	string(azure.ProblemConsentMissing): {
		"The connection hasn’t been granted the Microsoft Graph permissions Lookout needs to read the tenant’s app registrations.",
		"The connection hadn’t been granted the Microsoft Graph permissions Lookout needs.", false,
		"Grant the connection’s app registration Application.ReadWrite.All (Tenant-wide), or Application.Read.All and Application.ReadWrite.OwnedBy (Owned-only), " +
			"as application permissions with admin consent.",
	},
	// Never failing, but what the last sync found before one that passes.
	string(azure.ProblemSecretPropagating): {
		"Entra doesn’t accept the connection’s new client secret everywhere yet.", "Entra didn’t accept the connection’s new client secret everywhere yet.", false,
		"Lookout keeps trying, with the previous client secret as well.",
	},
	string(azure.ProblemUnreachable): {
		"Lookout can’t reach Entra or Microsoft Graph.", "Lookout couldn’t reach Entra or Microsoft Graph.", false,
		"Check the network path and DNS from Lookout to login.microsoftonline.com and graph.microsoft.com.",
	},
	// Only a sync that runs out of time: one that the worker stops decides
	// nothing.
	ProblemSyncStopped: {
		"Lookout’s syncs of the tenant keep running out of time.", "Lookout’s syncs of the tenant kept running out of time.", false,
		"Lookout keeps trying. A sync runs out of time when Microsoft Graph answers slowly or throttles Lookout, which a tenant with many app registrations makes likelier. " +
			"If this goes on, ask whoever runs Lookout to check its logs, and its metrics of Graph throttling and of how long syncs take.",
	},
}

// insufficient is why an Entra connection's Write mode is Insufficient.
var insufficient = Cause{
	"The connection hasn’t been granted Application.Read.All or Application.ReadWrite.All, which Lookout needs to sync the tenant.",
	"The connection hadn’t been granted Application.Read.All or Application.ReadWrite.All.", false,
	syncCauses[string(azure.ProblemConsentMissing)].do,
}

// keyVaultCauses are why an Entra connection gets no Key Vault token, for an
// email about it, where they differ from a Key Vault connection's.
var keyVaultCauses = map[string]Cause{
	string(azure.ProblemInvalidSecret):          {do: syncCauses[string(azure.ProblemInvalidSecret)].do},
	string(azure.ProblemSecretExpired):          {do: syncCauses[string(azure.ProblemSecretExpired)].do},
	string(azure.ProblemClientSecretUnreadable): {do: syncCauses[string(azure.ProblemClientSecretUnreadable)].do},
	string(azure.ProblemTenantNotFound):         {do: syncCauses[string(azure.ProblemTenantNotFound)].do},
	string(azure.ProblemAppNotFound):            {do: syncCauses[string(azure.ProblemAppNotFound)].do},
	string(azure.ProblemConsentMissing): {
		do: "Check that Azure Key Vault’s own enterprise application is enabled in the Entra tenant, and that the connection’s app registration may use it.",
	},
}

// CauseOfEntra is why one part of an Entra connection is failing, or was.
func CauseOfEntra(part EntraPart, problem string) Cause {
	if part == PartPermissions {
		return insufficient
	}
	if part == PartKeyVault {
		if problem == problemUnchecked {
			return Cause{}
		}
		c := CauseOfConnection(problem)
		if k, ok := keyVaultCauses[problem]; ok {
			c.do = k.do
		}
		return c
	}
	if c, ok := syncCauses[problem]; ok {
		return c
	}
	return Cause{"Lookout’s syncs of the tenant keep failing.", "Lookout’s syncs of the tenant kept failing.", false,
		"Lookout keeps trying. If this goes on, check Microsoft’s service health for Entra and Microsoft Graph, and ask whoever runs Lookout to check its logs."}
}

// EntraAdvice is what to do about c, a cause of one part of an Entra connection
// that's failing, which reaches so many Registered vaults: a check of its Key
// Vault token can be seen on a vault's page, if it has one.
func EntraAdvice(part EntraPart, c Cause, vaults int) string {
	a := c.Advice("")
	if part == PartKeyVault && vaults > 0 && a != checkLogs {
		a += " Then press Test vault on the page of one of its Registered vaults in Lookout, which says whether Entra gives one."
	} else if part == PartKeyVault {
		a += " Lookout checks it again on its own, and emails you once it gets one."
	}
	return a
}

// EntraUse is what uses an Entra connection: the Registered vaults reached with
// it, and the Rotation bindings of its Entra tenant's app registrations, or on
// vaults reached with it, of which VaultBindings are on vaults, and Unregistered
// on unregistered ones.
type EntraUse struct {
	Vaults, Bindings, VaultBindings, Unregistered int
}

// EffectOnEntra is the effect of a cause of one part of an Entra connection
// that's failing for problem, with that use. syncing means that its syncs work.
func EffectOnEntra(part EntraPart, c Cause, problem string, use EntraUse, syncing bool) Effect {
	if part == PartKeyVault {
		e := EffectOnConnection(use.Vaults, use.VaultBindings, use.Unregistered)
		if syncing {
			e.Stops += " Lookout still syncs the tenant."
		}
		return e
	}
	e := Effect{Verdict: "Fix it: Lookout can’t sync the tenant", Recovered: "Syncs resume"}
	if part == PartPermissions {
		e.Verdict = "Fix it: Lookout can’t sync the tenant"
		// The syncs that check its permissions stop, and every sync does once a
		// full sync is due, which it then always is. The cause says that Lookout
		// needs the permissions to sync, so this says only what that does.
		e.Stops = "What Lookout shows of the tenant gets out of date, and rotations in it may fail, until this is fixed."
		if use.Bindings > 0 {
			e.Writes = writes(use.Bindings, "use", "the connection")
			e.Resume = "If rotations that use the connection failed meanwhile, Lookout retries them on its own. " +
				"Each writes a new value, so anything that reads a Key Vault secret only when it starts may need a restart."
		}
		return e
	}
	vaults := ""
	switch use.Vaults {
	case 0:
	case 1:
		vaults = "the connection’s Registered vault"
	default:
		vaults = fmt.Sprintf("the connection’s %d Registered vaults", use.Vaults)
	}
	switch {
	case c.Stops:
		// It gets no token at all.
		if use.Bindings > 0 {
			e.Verdict = "Fix it: sync and rotations in the tenant stop"
		}
		e.Stops = "Lookout can’t sync the Entra tenant or rotate client secrets in it"
		if vaults != "" {
			e.Stops += ", and " + vaults
			if use.Vaults == 1 {
				e.Stops += " is out of reach"
			} else {
				e.Stops += " are out of reach"
			}
		}
		e.Stops += ", until this is fixed."
	case problem == string(azure.ProblemConsentMissing):
		// Microsoft Graph alone refuses it.
		e.Stops = "Lookout can’t sync the Entra tenant until this is fixed, so what it shows of the tenant gets out of date, and rotations of client secrets in it may fail."
	case problem == string(azure.ProblemUnreachable):
		e.Stops = "Lookout can’t sync the Entra tenant until this is fixed, and rotations of client secrets in it"
		if vaults != "" {
			e.Stops += ", and into " + vaults + ","
		}
		e.Stops += " may fail too."
	default:
		e.Stops = "What Lookout shows of the Entra tenant gets out of date until this is fixed, and rotations of client secrets in it may fail too."
	}
	if use.Bindings > 0 {
		e.Writes = writes(use.Bindings, "use", "the connection")
		e.Resume = "If rotations that use the connection failed meanwhile, Lookout retries them on its own. " +
			"Each writes a new value, so anything that reads a Key Vault secret only when it starts may need a restart."
	}
	return e
}
