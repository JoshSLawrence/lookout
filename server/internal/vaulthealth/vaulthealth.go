// Package vaulthealth is how Lookout tells whether a Registered vault or a Key
// Vault connection works (GLOSSARY.md, Health check): the rules that tests by
// Organization admins and the worker's scheduled checks share, and the jobs
// that ask for a check.
//
// Packages keyvaults and kvconn make the checks, of vaults and of connections,
// and record them by these rules. Nothing here calls Azure or the database.
//
// A problem that a person has to fix makes what was checked failing at once. One
// that may pass, such as a lost answer, makes it failing only when the check
// before it failed too. A pass clears everything.
package vaulthealth

import (
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// How often Lookout checks.
const (
	// CheckEvery is how long after a check that passed the next one is due.
	CheckEvery = 6 * time.Hour
	// RetryAfterFailure is how long after a first failure that may pass.
	RetryAfterFailure = 10 * time.Minute
	// RecheckFailingEvery is how long while failing, so that recovery shows
	// within the hour.
	RecheckFailingEvery = time.Hour
	// StaleAfter is how long a check that passed says anything: the worker
	// has missed one by then.
	StaleAfter = 2 * CheckEvery
	// ScheduleInterval is how often the worker looks for what's due a check,
	// so how late one can be.
	ScheduleInterval = time.Minute
	// MaxPerRun bounds how many vaults, and how many connections, one such
	// look queues a check of, so that many due at once, as they all are at
	// first, are checked over minutes. The rest are still due at the next.
	MaxPerRun = 200
)

// ProblemNotAllowed is the problem of a vault whose URI is under a DNS suffix
// the deployment no longer allows, so Lookout doesn't call it.
const ProblemNotAllowed = azure.KeyVaultProblem("not_allowed")

// ProblemClientSecretUnreadable is the problem of a vault whose connection's
// client secret Lookout can't decrypt, so it never reached the vault.
const ProblemClientSecretUnreadable = azure.KeyVaultProblem(azure.ProblemClientSecretUnreadable)

// Health is how a Registered vault or a Key Vault connection is doing.
type Health string

// The states of health.
const (
	// Healthy means the last check passed, less than StaleAfter ago.
	Healthy Health = "healthy"
	// Failing means a check found a problem a person has to fix, or two in a
	// row one that may pass.
	Failing Health = "failing"
	// Retrying means the last check found, for the first time, a problem that
	// may pass.
	Retrying Health = "retrying"
	// NotTested means it was never checked as the connection is now.
	NotTested Health = "not_tested"
	// Unknown means the last check passed, but too long ago.
	Unknown Health = "unknown"
)

// State is what the last check of something found. Its zero value is that of
// something never checked.
type State struct {
	TestedAt *time.Time
	// Problem is nil if it passed.
	Problem *string
	// Since is since when it's failing. It means nothing without Problem.
	Since *time.Time
}

// OfRow is what a Registered vault's row says of its last check, of its
// connection with the client ID tested, now that it has clientID: nothing, if
// they differ.
func OfRow(testedAt *time.Time, tested *uuid.UUID, clientID uuid.UUID, problem *string, since *time.Time) State {
	if testedAt == nil || tested == nil || *tested != clientID {
		return State{}
	}
	return State{TestedAt: testedAt, Problem: problem, Since: since}
}

// FailingSince is since when it's failing, or nil if it isn't.
func (s State) FailingSince() *time.Time {
	if s.TestedAt == nil || s.Problem == nil {
		return nil
	}
	return s.Since
}

// Health is how it's doing at now.
func (s State) Health(now time.Time) Health {
	switch {
	case s.TestedAt == nil:
		return NotTested
	case s.FailingSince() != nil:
		return Failing
	case s.Problem != nil:
		return Retrying
	case now.Sub(*s.TestedAt) > StaleAfter:
		return Unknown
	}
	return Healthy
}

// Outcome is what one check found.
type Outcome struct {
	// Problem is "" if it passed.
	Problem string
	// MayPass means the problem may pass on its own.
	MayPass bool
}

// Passed is the outcome of a check that found nothing wrong.
var Passed = Outcome{}

// Stored is the problem as it's stored: nil if there's none.
func (o Outcome) Stored() *string {
	if o.Problem == "" {
		return nil
	}
	return &o.Problem
}

// Next is whether what prev says is failing once o is recorded, and since when,
// or nil for since now. overlapped means that another check was recorded while
// this one was made: both may have met the same blip, so they don't count as two
// failures in a row.
func Next(prev State, o Outcome, overlapped bool) (failing bool, since *time.Time) {
	if o.Problem == "" {
		return false, nil
	}
	if since := prev.FailingSince(); since != nil {
		return true, since
	}
	return !o.MayPass || (prev.Problem != nil && !overlapped), nil
}

// class is whether a problem may pass on its own.
type class bool

const (
	definite class = false
	mayPass  class = true
)

// vaultProblems is every problem a check of a vault can find but
// azure.KeyVaultConnection, which is as its connection's.
var vaultProblems = map[azure.KeyVaultProblem]class{
	azure.KeyVaultForbidden:       definite,
	azure.KeyVaultFirewall:        definite,
	azure.KeyVaultWrongTenant:     definite,
	ProblemNotAllowed:             definite,
	ProblemClientSecretUnreadable: definite,
	// A deleted vault, whose name no longer resolves, is unreachable too.
	azure.KeyVaultUnreachable:     mayPass,
	azure.KeyVaultDeletedSecret:   mayPass,
	azure.KeyVaultTooManyVersions: mayPass,
	azure.KeyVaultFailed:          mayPass,
}

// connectionProblems is every problem a connection can have.
var connectionProblems = map[azure.ConnectionProblem]class{
	azure.ProblemInvalidSecret:          definite,
	azure.ProblemSecretExpired:          definite,
	azure.ProblemTenantNotFound:         definite,
	azure.ProblemAppNotFound:            definite,
	azure.ProblemConsentMissing:         definite,
	azure.ProblemClientSecretUnreadable: definite,
	// Once it's an hour since the self-rotation, it's ProblemInvalidSecret.
	azure.ProblemSecretPropagating: mayPass,
	azure.ProblemUnreachable:       mayPass,
	azure.ProblemFailed:            mayPass,
}

// OfVault is the outcome of a check of a vault that found p, with, for
// azure.KeyVaultConnection, what's wrong with its connection, or "" if it got a
// token that the vault didn't accept.
func OfVault(p azure.KeyVaultProblem, connection azure.ConnectionProblem) Outcome {
	o := Outcome{Problem: string(p), MayPass: true}
	if p == azure.KeyVaultConnection {
		o.MayPass = OfConnection(connection).MayPass
	} else if c, ok := vaultProblems[p]; ok {
		o.MayPass = bool(c)
	}
	return o
}

// OfConnection is the outcome of a check of a Key Vault connection that found p.
func OfConnection(p azure.ConnectionProblem) Outcome {
	o := Outcome{Problem: string(p), MayPass: true}
	if c, ok := connectionProblems[p]; ok {
		o.MayPass = bool(c)
	}
	return o
}

// NoToken reports whether a vault's problem is that its connection got no token
// that the vault accepts, rather than the vault's own.
func NoToken(p string) bool {
	return p == string(azure.KeyVaultConnection) || p == string(ProblemClientSecretUnreadable)
}

// FromRotation is what a rotation's call to a vault says of the vault's health:
// that it works, with err nil, or that it doesn't. ok is false if it says
// nothing of the vault, only of the Rotation binding's own Key Vault secret or
// app registration, or nothing at all.
func FromRotation(err error) (works, ok bool) {
	if err == nil {
		return true, true
	}
	switch azure.KeyVaultProblemOf(err) {
	case azure.KeyVaultUnreachable, azure.KeyVaultFirewall, azure.KeyVaultForbidden, azure.KeyVaultConnection, azure.KeyVaultWrongTenant:
		return false, true
	}
	return false, false
}

// Disagrees reports whether a rotation that found that a vault works, or that
// it doesn't, says something its recorded health doesn't.
func (h Health) Disagrees(works bool) bool {
	if works {
		return h != Healthy
	}
	return h == Healthy || h == Unknown
}
