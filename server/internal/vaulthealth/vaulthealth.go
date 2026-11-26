// Package vaulthealth is how Lookout tells whether a Registered vault or a Key
// Vault connection works (GLOSSARY.md, Health check): the rules that tests by
// Organization admins and the worker's scheduled checks share, the jobs that
// ask for a check, and when Organization admins are emailed about one, and in
// what words (email.go).
//
// Packages keyvaults and kvconn make the checks, of vaults and of connections,
// and record them, and the emails, by these rules. Nothing here calls Azure or
// the database.
//
// A problem that a person has to fix makes what was checked failing at once. One
// that may pass, such as a lost answer, makes it failing only once it's found
// again RetryAfterFailure after the first failure, however many checks met it
// meanwhile. A pass clears everything. Entra refusing a client secret that was
// just saved decides nothing, for JustSavedFor.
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
	// RetryAfterFailure is how long after a first failure that may pass, and so
	// how long after it another makes what was checked failing.
	RetryAfterFailure = 10 * time.Minute
	// RecheckFailingEvery is how long while failing, so that recovery shows
	// within the hour.
	RecheckFailingEvery = time.Hour
	// JustSavedFor is how long after an Organization admin saves a connection's
	// client secret Entra's refusing it may pass: it refuses one that was just
	// created, at random, for up to about 9 minutes. What got no token with it
	// by then is checked again at the end of that, so one that's wrong is
	// failing minutes after it was saved.
	JustSavedFor = 12 * time.Minute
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
	// Failing means a check found a problem a person has to fix, or one that
	// may pass that hasn't.
	Failing Health = "failing"
	// Retrying means the last check found a problem that may pass, and it's too
	// soon to say that it hasn't.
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
	// FirstFailure is when the first of the checks that have failed in a row
	// did, but for those that found a problem that Passes, or a client secret
	// Refused that was just saved, and Since since when that has counted as
	// failing. They mean nothing without Problem.
	FirstFailure, Since *time.Time
}

// OfRow is what a Registered vault's row says of its last check, of its
// connection with the client ID tested, now that it has clientID: nothing, if
// they differ.
func OfRow(testedAt *time.Time, tested *uuid.UUID, clientID uuid.UUID, problem *string, firstFailure, since *time.Time) State {
	if testedAt == nil || tested == nil || *tested != clientID {
		return State{}
	}
	return State{TestedAt: testedAt, Problem: problem, FirstFailure: firstFailure, Since: since}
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

// Class is what becomes of a problem by itself.
type Class int

// The classes of problem.
const (
	// Definite problems stay until a person fixes them.
	Definite Class = iota
	// MayPass problems may pass on their own.
	MayPass
	// Passes problems do, or become Definite ones, and stop nothing meanwhile,
	// so they never make anything failing.
	Passes
	// Refused is Entra refusing the client secret as invalid, which is Definite,
	// unless it was just saved (JustSavedFor).
	Refused
)

// Outcome is what one check found.
type Outcome struct {
	// Problem is "" if it passed.
	Problem string
	Class   Class
	// NoToken means, of a vault, that Entra gave its connection no token, so it
	// says nothing of the vault, rather than that the vault refused one.
	NoToken bool
}

// Passed is the outcome of a check that found nothing wrong.
var Passed = Outcome{}

// Next is what's known once o is recorded at at, after prev, with a connection
// whose client secret an Organization admin saved at saved.
func Next(prev State, o Outcome, saved, at time.Time) State {
	next := State{TestedAt: &at}
	if o.Problem == "" {
		return next
	}
	next.Problem = &o.Problem
	if o.Class == Passes {
		// Not the first of two, either.
		return next
	}
	if o.Class == Refused && at.Before(saved.Add(JustSavedFor)) {
		// Nor does this decide anything: what was failing still is. But what got
		// no token with the client secret before this one isn't failing for that
		// any more, and it's this one that's refused. A vault that was failing as
		// it refuses the connection's tokens is stored alike, so that's hidden,
		// for up to about 22 minutes after the save: until JustSavedFor is over,
		// and RetryAfterFailure from then, as that may pass.
		if prev.Problem != nil && (!NoToken(*prev.Problem) || !prev.TestedAt.Before(saved)) {
			next.FirstFailure, next.Since = prev.FirstFailure, prev.FailingSince()
		}
		return next
	}
	next.FirstFailure, next.Since = &at, prev.FailingSince()
	if prev.Problem != nil && prev.FirstFailure != nil {
		next.FirstFailure = prev.FirstFailure
	}
	if next.Since == nil && (o.Class != MayPass || !at.Before(next.FirstFailure.Add(RetryAfterFailure))) {
		next.Since = &at
	}
	return next
}

// Vault is what the last check of a Registered vault found.
type Vault struct {
	State
	// NoToken is that check's Outcome.NoToken.
	NoToken bool
	// Own means that since when it's failing, or its first failure if it isn't, is
	// the vault's own, though its last check may have got no token to look with.
	Own bool
}

// NextOfVault is Next, for a Registered vault.
//
// That Entra gave the vault's connection no token says nothing of the vault, so a
// check that gets one finds all that's known: a problem that may pass is a first
// failure, and one that a person has to fix is failing since now, unless the vault
// was failing, or had first failed, on its own before it got none: that goes on,
// as #252 has it. Getting none again changes nothing: the vault is failing since
// it was, as it hasn't been reached since.
func NextOfVault(prev Vault, o Outcome, saved, at time.Time) Vault {
	was := prev.State
	gotNone := was.Problem != nil && NoToken(*was.Problem) && prev.NoToken
	if gotNone && o.Problem != "" && !o.NoToken && !prev.Own {
		was.FirstFailure, was.Since = nil, nil
	}
	next := Vault{State: Next(was, o, saved, at), NoToken: o.NoToken}
	began, begins := was.Since, next.Since
	if next.Since == nil {
		began, begins = was.FirstFailure, next.FirstFailure
	}
	next.Own = begins != nil && !o.NoToken
	if was.Problem != nil && begins != nil && began != nil && begins.Equal(*began) {
		next.Own = prev.Own
	}
	// A check that got no token, which may pass, goes on from the vault's own first
	// failure, so what's failing since then is the vault's, as Next counts two
	// failures 10 minutes apart that may pass: failing since that first failure,
	// the earliest that Lookout knows it didn't work, as the check that made it so
	// says nothing of the vault. One that a person has to fix, such as an expired
	// client secret, is the connection's.
	if o.NoToken && o.Class == MayPass && was.Problem != nil && was.FirstFailure != nil {
		next.Own = prev.Own
		if prev.Own && was.Since == nil && next.Since != nil {
			next.Since = was.FirstFailure
		}
	}
	return next
}

// Emails reports whether a vault's state can send the email that it's failing:
// not while Entra gives its connection no token, which is the connection's
// problem, and its email's.
func (v Vault) Emails() bool {
	return v.Problem == nil || !NoToken(*v.Problem) || !v.NoToken
}

// vaultProblems is every problem a check of a vault can find but
// azure.KeyVaultConnection, which is as its connection's.
var vaultProblems = map[azure.KeyVaultProblem]Class{
	azure.KeyVaultForbidden:       Definite,
	azure.KeyVaultFirewall:        Definite,
	azure.KeyVaultWrongTenant:     Definite,
	ProblemNotAllowed:             Definite,
	ProblemClientSecretUnreadable: Definite,
	// A deleted vault, whose name no longer resolves, is unreachable too.
	azure.KeyVaultUnreachable:     MayPass,
	azure.KeyVaultDeletedSecret:   MayPass,
	azure.KeyVaultTooManyVersions: MayPass,
	azure.KeyVaultFailed:          MayPass,
}

// connectionProblems is every problem a connection can have.
var connectionProblems = map[azure.ConnectionProblem]Class{
	azure.ProblemInvalidSecret:          Refused,
	azure.ProblemSecretExpired:          Definite,
	azure.ProblemTenantNotFound:         Definite,
	azure.ProblemAppNotFound:            Definite,
	azure.ProblemConsentMissing:         Definite,
	azure.ProblemClientSecretUnreadable: Definite,
	// A check of a connection asks with its current client secret alone, so this
	// says nothing of its vaults, which Lookout reaches with the previous one
	// meanwhile. An hour after the self-rotation, it's ProblemInvalidSecret.
	azure.ProblemSecretPropagating: Passes,
	azure.ProblemUnreachable:       MayPass,
	azure.ProblemFailed:            MayPass,
}

// OfVault is the outcome of a check of a vault that found p, with, for
// azure.KeyVaultConnection, what's wrong with its connection, or "" if it got a
// token that the vault didn't accept.
func OfVault(p azure.KeyVaultProblem, connection azure.ConnectionProblem) Outcome {
	o := Outcome{Problem: string(p), Class: MayPass}
	o.NoToken = p == ProblemClientSecretUnreadable || (p == azure.KeyVaultConnection && connection != "")
	if c, ok := vaultProblems[p]; ok {
		o.Class = c
	} else if p == azure.KeyVaultConnection {
		// Propagating, it got no token with the previous client secret
		// either, which may pass.
		if c := OfConnection(connection).Class; c != Passes {
			o.Class = c
		}
	}
	return o
}

// OfConnection is the outcome of a check of a Key Vault connection that found p.
func OfConnection(p azure.ConnectionProblem) Outcome {
	o := Outcome{Problem: string(p), Class: MayPass}
	if c, ok := connectionProblems[p]; ok {
		o.Class = c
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
