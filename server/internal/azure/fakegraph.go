package azure

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// FakeTenantSeed is one of the fake Entra tenants that FakeGraph starts
// with, and its Entra connection. Register it in Lookout, in fake mode,
// with these values.
type FakeTenantSeed struct {
	TenantID    uuid.UUID
	DisplayName string
	ClientID    uuid.UUID
	// ClientSecret is the fake connection's client secret. It's public,
	// and works only against FakeGraph.
	ClientSecret string
	WriteMode    WriteMode
	// NoDelta makes it refuse delta queries, as Graph refuses an Azure AD
	// B2C tenant's, so Lookout gives it list syncs (SetDeltaUnsupported).
	NoDelta bool
}

// The fake Entra tenants. Contoso, Fabrikam and Tailspin are the home
// tenants of the fake sign-in page's identities (package auth), so
// registering one with "users may sign in" lets its people sign in. Contoso
// Customers has no delta queries, so it has list syncs, and nobody signs in
// from it.
var FakeTenants = []FakeTenantSeed{
	{
		TenantID:     uuid.MustParse(config.FakeOperatorTenantID),
		DisplayName:  "Contoso",
		ClientID:     uuid.MustParse("5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2"),
		ClientSecret: fakeClientSecret("contoso"),
		WriteMode:    WriteModeTenantWide,
	},
	{
		TenantID:     uuid.MustParse("2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f"),
		DisplayName:  "Fabrikam",
		ClientID:     uuid.MustParse("6c1d2e3f-4051-4b62-9c73-d8e9f0a1b2c3"),
		ClientSecret: fakeClientSecret("fabrikam"),
		WriteMode:    WriteModeOwnedOnly,
	},
	{
		TenantID:     uuid.MustParse("7c3e5a9d-2b4f-4d6e-a1c8-3f5b7d9e1a2c"),
		DisplayName:  "Tailspin Toys",
		ClientID:     uuid.MustParse("7d2e3f40-5162-4c73-8d84-e9f0a1b2c3d4"),
		ClientSecret: fakeClientSecret("tailspin"),
		WriteMode:    WriteModeReadOnly,
	},
	{
		TenantID:     uuid.MustParse("4e8b2d6f-9a1c-4f3e-b7d5-0c2a6e8f1b3d"),
		DisplayName:  "Contoso Customers",
		ClientID:     uuid.MustParse("8e3f4051-6273-4d84-9e95-f0a1b2c3d4e5"),
		ClientSecret: fakeClientSecret("contoso-customers"),
		WriteMode:    WriteModeTenantWide,
		NoDelta:      true,
	},
}

// fakeClientSecret is the client secret of a fake tenant's connection:
// fake-<tenant>-connection-secret. It's public, and only FakeGraph accepts
// it.
func fakeClientSecret(tenant string) string {
	return "fake-" + tenant + "-connection-secret"
}

// FakeConnectionAppName is the display name of each fake tenant's
// connection app registration.
const FakeConnectionAppName = "Lookout Entra connection"

// fakeNamespace makes the fake's object IDs the same in every process, so
// the API and the worker, each with its own FakeGraph, agree.
var fakeNamespace = uuid.MustParse("3d6f0a51-8a43-4d1e-9a7c-0b5e2f1c4d88")

// FakeObjectID is the deterministic object ID the fake gives name in
// tenantID.
func FakeObjectID(tenantID uuid.UUID, name string) uuid.UUID {
	return uuid.NewSHA1(fakeNamespace, []byte(tenantID.String()+"/"+name))
}

// FakeGraph is an in-memory Graph for development and tests, seeded with
// FakeTenants. Its exported methods are the test controls: add and remove
// app registrations and client secrets, change Entra owners, and change a
// tenant's write mode.
type FakeGraph struct {
	// Metrics, if set, counts the throttling that ThrottleNext simulates, and
	// calls made with a connection's previous client secret, which Log, if
	// set, records too.
	Metrics *Metrics
	Log     *slog.Logger

	mu      sync.Mutex
	tenants map[uuid.UUID]*fakeTenant
	now     func() time.Time
	// values makes the client secret values AddPassword creates, if set
	// (SetNewClientSecretValues), and made counts those it has made.
	values func(n int) string
	made   int
}

var _ Graph = (*FakeGraph)(nil)

type fakeTenant struct {
	seed     FakeTenantSeed
	spID     uuid.UUID
	apps     map[uuid.UUID]*fakeApp
	seq      int64
	minDelta int64
	policy   PasswordLifetime
	throttle int
	// added and removed count the addPassword and removePassword calls it
	// answered; failAdd and failRemove are how many more of them fail.
	added, removed, failAdd, failRemove int
	// ownerReads counts the reads of one app registration's Entra owners
	// (Owners) it answered, as a single claim's live check makes.
	ownerReads int
	// addErr and removeErr are what those failures are, or nil for Graph
	// being unavailable.
	addErr, removeErr error
	// lostRemove is how many more removePassword calls delete the client
	// secret but answer with an error, as if the answer were lost.
	lostRemove int
	// throttledRemoves is how many more removePassword calls Graph
	// throttles once, asking to wait throttleWait, before the Graph client's
	// retry goes through (ThrottleRemoves).
	throttledRemoves int
	throttleWait     time.Duration
	// lostAdd is how many more addPassword calls create the client secret
	// but lose the answer.
	lostAdd int
	// home is the tenant that owns the connection's app registration.
	home uuid.UUID
	// values are the client secrets AddPassword created, by value, so that
	// Entra accepts them, as it would, for a token for their app
	// registration. Only the fake keeps values, in memory.
	values map[string]fakeValue
	// rejectNew makes Entra refuse tokens for the client secrets
	// AddPassword creates, as if they never finished propagating.
	rejectNew bool
	// refused are the client secrets Entra refuses, as if they hadn't
	// propagated.
	refused map[string]bool
	// servicePrincipals are the client IDs of the apps from elsewhere,
	// such as the sign-in app registration, that have a service principal
	// in the tenant. denySPReads makes reading them fail with a 403.
	servicePrincipals map[uuid.UUID]bool
	denySPReads       bool
	// noDelta makes delta queries fail as Graph answers a tenant that has
	// none, such as an Azure AD B2C tenant; deltaQueries counts the delta
	// queries it was sent. unlisted are the app registrations Applications
	// leaves out, though they exist, as a list read across a change can.
	noDelta      bool
	deltaQueries int
	unlisted     map[uuid.UUID]bool
}

// fakeValue is a client secret AddPassword created. rejected is whether
// Entra refuses tokens for it.
type fakeValue struct {
	appID, objectID, keyID uuid.UUID
	rejected               bool
}

type fakeApp struct {
	app     Application
	owners  []uuid.UUID
	deleted bool
	// changed is the sequence number of its last change.
	changed int64
	// failReads makes reading it alone fail, as if Graph were unavailable;
	// readErr, with the error Graph refused it with.
	failReads bool
	readErr   error
	// stale, if set, is what the next staleReads reads of it answer: the
	// app registration as it was, as a Graph replica that hasn't caught up
	// does.
	stale      *Application
	staleReads int
}

// FakeApp describes an app registration to add to FakeGraph.
type FakeApp struct {
	DisplayName string
	Owners      []uuid.UUID
	// ClientSecrets are the client secrets' display names and lifetimes.
	ClientSecrets []FakeCredential
	Certificates  []FakeCredential
}

// FakeCredential is a client secret or certificate to add.
type FakeCredential struct {
	DisplayName string
	Lifetime    time.Duration
}

// NewFakeGraph returns a FakeGraph seeded with FakeTenants.
func NewFakeGraph() *FakeGraph {
	g := &FakeGraph{tenants: map[uuid.UUID]*fakeTenant{}, now: time.Now}
	for _, seed := range FakeTenants {
		g.seed(seed)
	}
	return g
}

// The fake people who own the seeded app registrations: the fake sign-in
// page's Avery (Platform operator) and Blake (member), both of Contoso, and
// Dana (invitee), of Fabrikam.
var (
	fakeAvery = uuid.MustParse(config.FakeOperatorObjectID)
	fakeBlake = uuid.MustParse("33d3e7a2-3aad-40d7-9375-f3ef56845c59")
	fakeDana  = uuid.MustParse("6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40")
)

const day = 24 * time.Hour

func (g *FakeGraph) seed(s FakeTenantSeed) {
	t := &fakeTenant{
		seed:   s,
		spID:   FakeObjectID(s.TenantID, "service principal/"+s.ClientID.String()),
		apps:   map[uuid.UUID]*fakeApp{},
		policy: PasswordLifetime{Status: PasswordLifetimeNotSet},
		home:   s.TenantID,
		values: map[string]fakeValue{},

		servicePrincipals: map[uuid.UUID]bool{},
		unlisted:          map[uuid.UUID]bool{},
		noDelta:           s.NoDelta,
	}
	g.tenants[s.TenantID] = t
	// The seeded app registrations' dates are whole days, so every process
	// seeds the same ones on the same day.
	now := g.now().UTC().Truncate(day)
	add := func(name string, owners []uuid.UUID, secrets, certs []FakeCredential) {
		g.addLocked(t, FakeApp{DisplayName: name, Owners: owners, ClientSecrets: secrets, Certificates: certs}, now, s.ClientID)
	}
	// The connection's own app registration, which it owns, so it can
	// rotate its own client secret in Owned-only mode.
	add(FakeConnectionAppName, []uuid.UUID{t.spID}, []FakeCredential{{"Lookout connection", 180 * day}}, nil)
	// Its client secret is the connection's, so its hint is the first three
	// characters of the connection's value, as Entra's would be.
	conn := t.apps[FakeObjectID(s.TenantID, "app/"+FakeConnectionAppName)]
	hint := s.ClientSecret[:min(3, len(s.ClientSecret))]
	conn.app.ClientSecrets[0].Hint = &hint
	name := s.DisplayName
	// Contoso and Fabrikam have approved the fake sign-in app registration;
	// Tailspin and Contoso Customers haven't. Every connection has
	// Application.Read.All, so it can tell.
	if !s.NoDelta && (s.WriteMode == WriteModeTenantWide || s.WriteMode == WriteModeOwnedOnly) {
		t.servicePrincipals[uuid.MustParse(config.FakeSignInClientID)] = true
	}
	switch {
	case s.NoDelta:
		// A customer-facing tenant's apps. It offers no app management
		// policy, as an Azure AD B2C tenant may not.
		add(name+" Storefront", []uuid.UUID{fakeAvery}, []FakeCredential{{"storefront", 75 * day}}, nil)
		add(name+" Mobile App", nil, []FakeCredential{{"mobile-app", 150 * day}}, nil)
		t.policy = PasswordLifetime{Status: PasswordLifetimeUnsupported}
	case s.WriteMode == WriteModeTenantWide:
		add(name+" Payroll API", []uuid.UUID{fakeAvery}, []FakeCredential{{"payroll-prod", 20 * day}, {"payroll-old", -3 * day}}, nil)
		add(name+" HR Portal", []uuid.UUID{fakeBlake}, []FakeCredential{{"hr-portal", 200 * day}}, []FakeCredential{{"CN=hr-portal", 365 * day}})
		add(name+" Build Pipeline", []uuid.UUID{fakeAvery, fakeBlake}, []FakeCredential{{"ci", 6 * day}, {"ci-next", 90 * day}}, nil)
		add(name+" Data Export", nil, []FakeCredential{{"export", 45 * day}}, nil)
		add(name+" Legacy CRM", []uuid.UUID{fakeBlake}, nil, []FakeCredential{{"CN=legacy-crm", 30 * day}})
		t.policy = PasswordLifetime{Status: PasswordLifetimeSet, MaxLifetime: "P365D", Days: 365}
	case s.WriteMode == WriteModeOwnedOnly:
		add(name+" Orders", []uuid.UUID{t.spID}, []FakeCredential{{"orders", 25 * day}}, nil)
		add(name+" Website", []uuid.UUID{fakeDana}, []FakeCredential{{"website", 120 * day}}, nil)
		t.policy = PasswordLifetime{Status: PasswordLifetimeUnreadable}
	default:
		add(name+" Mobile Backend", nil, []FakeCredential{{"mobile", 60 * day}}, nil)
	}
}

// addLocked adds an app registration, with a sequence number for delta
// queries. appID is its client ID, or uuid.Nil for a new one.
func (g *FakeGraph) addLocked(t *fakeTenant, a FakeApp, now time.Time, connectionClientID uuid.UUID) Application {
	id := FakeObjectID(t.seed.TenantID, "app/"+a.DisplayName)
	if existing, ok := t.apps[id]; ok && !existing.deleted {
		id = uuid.New()
	}
	appID := FakeObjectID(t.seed.TenantID, "appId/"+a.DisplayName)
	if a.DisplayName == FakeConnectionAppName {
		appID = connectionClientID
	}
	created := now
	app := Application{ObjectID: id, AppID: appID, DisplayName: a.DisplayName, CreatedAt: &created}
	for i, c := range a.ClientSecrets {
		app.ClientSecrets = append(app.ClientSecrets, fakeSecret(t, a.DisplayName, i, c, now))
	}
	for i, c := range a.Certificates {
		name, end := c.DisplayName, now.Add(c.Lifetime)
		app.Certificates = append(app.Certificates, Certificate{
			KeyID: FakeObjectID(t.seed.TenantID, "cert/"+a.DisplayName+"/"+strconv.Itoa(i)), DisplayName: &name, End: &end,
		})
	}
	t.seq++
	t.apps[id] = &fakeApp{app: app, owners: slices.Clone(a.Owners), changed: t.seq}
	return cloneApp(app)
}

func fakeSecret(t *fakeTenant, appName string, i int, c FakeCredential, now time.Time) ClientSecret {
	keyID := FakeObjectID(t.seed.TenantID, "secret/"+appName+"/"+c.DisplayName+"/"+strconv.Itoa(i))
	name, hint := c.DisplayName, strings.ToUpper(keyID.String()[:3])
	start, end := now.Add(min(c.Lifetime, 0)-day), now.Add(c.Lifetime)
	return ClientSecret{KeyID: keyID, DisplayName: &name, Hint: &hint, Start: &start, End: &end}
}

func cloneApp(a Application) Application {
	a.ClientSecrets = slices.Clone(a.ClientSecrets)
	a.Certificates = slices.Clone(a.Certificates)
	return a
}

// Tenant implements Graph.
func (g *FakeGraph) Tenant(c Credentials) TenantGraph {
	return &fakeTenantGraph{g: g, creds: c}
}

type fakeTenantGraph struct {
	g     *FakeGraph
	creds Credentials
}

// token asks for a token as the real clients do, falling back to the
// connection's previous client secret. The fake doesn't cache tokens, so each
// call asks.
func (f *fakeTenantGraph) token() TokenRequest {
	r := f.creds.tokenRequest()
	r.Now, r.Metrics, r.Log = f.g.now, f.g.Metrics, f.g.Log
	r.fake = func(secret logging.Secret) (*oauth2.Token, error) {
		f.g.mu.Lock()
		defer f.g.mu.Unlock()
		c := f.creds
		c.ClientSecret = secret
		t, ok := f.g.tenants[c.TenantID]
		if !ok {
			t, ok = f.g.copyTenant(c)
		}
		if !ok {
			return nil, &ConnectionError{Problem: ProblemTenantNotFound, Err: errors.New("fake: no such tenant"), TokenRequest: true}
		}
		if err := t.accepts(c); err != nil {
			return nil, err
		}
		if t.throttle > 0 {
			t.throttle--
			f.g.Metrics.throttled(t.seed.TenantID, 0)
		}
		return &oauth2.Token{}, nil
	}
	return r
}

// tenant checks the credentials as Entra would, and returns the tenant
// locked. Unlock g.mu when done.
func (f *fakeTenantGraph) tenant(ctx context.Context, needRead bool) (*fakeTenant, error) {
	if _, err := f.token().Token(ctx); err != nil {
		return nil, err
	}
	f.g.mu.Lock()
	t := f.g.tenants[f.creds.TenantID]
	switch {
	case needRead && f.creds.ClientID != t.seed.ClientID:
		// Only the connection is granted Microsoft Graph permissions.
		f.g.mu.Unlock()
		return nil, &ConnectionError{Problem: ProblemConsentMissing, Err: errors.New("fake: only the connection may read app registrations")}
	}
	return t, nil
}

// permissions is tenant, for a read of service principals and the
// connection's permissions, which Graph refuses to a connection with neither
// Application.Read.All nor Application.ReadWrite.All, though it lists app
// registrations to one with Application.ReadWrite.OwnedBy alone.
func (f *fakeTenantGraph) permissions(ctx context.Context) (*fakeTenant, error) {
	t, err := f.tenant(ctx, true)
	if err != nil {
		return nil, err
	}
	if t.seed.WriteMode == WriteModeInsufficient {
		f.g.mu.Unlock()
		return nil, &ConnectionError{Problem: ProblemConsentMissing, Err: errors.New("fake: no Application.Read.All")}
	}
	return t, nil
}

// accepts checks credentials as Entra's token endpoint would: the
// connection's seeded client secret, or a client secret AddPassword created
// on the app registration with that client ID, while it exists. The
// FakeGraph's mutex must be held.
func (t *fakeTenant) accepts(c Credentials) error {
	v := c.ClientSecret.Reveal()
	if t.refused[v] {
		return &ConnectionError{Problem: ProblemInvalidSecret, Err: errors.New("fake: the client secret hasn't propagated"), TokenRequest: true}
	}
	if c.ClientID == t.seed.ClientID && v == t.seed.ClientSecret {
		return nil
	}
	if created, ok := t.values[v]; ok && created.appID == c.ClientID {
		if a, ok := t.apps[created.objectID]; ok && !a.deleted && slices.ContainsFunc(a.app.ClientSecrets, func(s ClientSecret) bool {
			return s.KeyID == created.keyID
		}) {
			if created.rejected {
				return &ConnectionError{Problem: ProblemInvalidSecret, Err: errors.New("fake: the new client secret hasn't propagated"), TokenRequest: true}
			}
			return nil
		}
	}
	if c.ClientID != t.seed.ClientID && !slices.ContainsFunc(sortedIDs(t.apps), func(id uuid.UUID) bool {
		return !t.apps[id].deleted && t.apps[id].app.AppID == c.ClientID
	}) {
		return &ConnectionError{Problem: ProblemAppNotFound, Err: errors.New("fake: no such client ID in this tenant"), TokenRequest: true}
	}
	return &ConnectionError{Problem: ProblemInvalidSecret, Err: errors.New("fake: wrong client secret"), TokenRequest: true}
}

// copyTenant makes any other tenant ID work with a seeded tenant's
// connection, as a copy of that tenant, so that several Organizations in
// one fake deployment can each register an Entra tenant. Every process
// makes the same copy. It reports false if c isn't a seeded connection.
// g.mu must be held.
func (g *FakeGraph) copyTenant(c Credentials) (*fakeTenant, bool) {
	for _, s := range FakeTenants {
		if s.ClientID == c.ClientID && s.ClientSecret == c.ClientSecret.Reveal() {
			s.TenantID = c.TenantID
			g.seed(s)
			return g.tenants[c.TenantID], true
		}
	}
	return nil, false
}

// CheckToken implements TenantGraph.
func (f *fakeTenantGraph) CheckToken(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := f.token().Check(ctx)
	return err
}

// Permissions implements TenantGraph.
func (f *fakeTenantGraph) Permissions(ctx context.Context) (Permissions, error) {
	t, err := f.permissions(ctx)
	if err != nil {
		return Permissions{}, err
	}
	defer f.g.mu.Unlock()
	var granted []string
	switch t.seed.WriteMode {
	case WriteModeTenantWide:
		granted = []string{PermissionApplicationReadWriteAll}
	case WriteModeOwnedOnly:
		granted = []string{PermissionApplicationReadAll, PermissionApplicationReadWriteOwnedBy}
	case WriteModeReadOnly:
		granted = []string{PermissionApplicationReadAll}
	}
	return Permissions{ServicePrincipalID: t.spID, AppOwnerTenantID: t.home, Granted: granted, WriteMode: DetectWriteMode(granted)}, nil
}

const fakeDeltaPrefix = "https://graph.fake.invalid/v1.0/applications/delta?$deltatoken="

// ProbeDelta implements TenantGraph. It counts as a delta query.
func (f *fakeTenantGraph) ProbeDelta(ctx context.Context) error {
	t, err := f.tenant(ctx, true)
	if err != nil {
		return err
	}
	defer f.g.mu.Unlock()
	t.deltaQueries++
	if t.noDelta {
		refusal := &GraphError{Status: 400, Code: "Request_UnsupportedQuery", Message: "Change enumeration is not supported for requested tenant."}
		return fmt.Errorf("%w: %w", ErrDeltaUnsupported, refusal)
	}
	return nil
}

// ApplicationsDelta implements TenantGraph.
func (f *fakeTenantGraph) ApplicationsDelta(ctx context.Context, deltaLink string) (Delta, error) {
	t, err := f.tenant(ctx, true)
	if err != nil {
		return Delta{}, err
	}
	defer f.g.mu.Unlock()
	t.deltaQueries++
	from := int64(-1)
	if deltaLink != "" {
		token, ok := strings.CutPrefix(deltaLink, fakeDeltaPrefix)
		tenant, seq, ok2 := strings.Cut(token, ".")
		n, err := strconv.ParseInt(seq, 10, 64)
		if !ok || !ok2 || err != nil || tenant != t.seed.TenantID.String() {
			return Delta{}, fmt.Errorf("fake: %q isn't a delta link for this tenant", deltaLink)
		}
		// An expired link is refused as such first, so a sync goes on to a
		// delta query from the start, which noDelta refuses.
		if n < t.minDelta {
			return Delta{}, fmt.Errorf("%w: fake: delta links before %d have expired", ErrDeltaExpired, t.minDelta)
		}
		from = n
	}
	if t.noDelta {
		refusal := &GraphError{Status: 400, Code: "Request_UnsupportedQuery", Message: "Change enumeration is not supported for requested tenant."}
		if deltaLink != "" {
			// As GraphClient has it: only a delta query from the start says
			// the tenant has none.
			return Delta{}, refusal
		}
		return Delta{}, fmt.Errorf("%w: %w", ErrDeltaUnsupported, refusal)
	}
	d := Delta{DeltaLink: fakeDeltaPrefix + t.seed.TenantID.String() + "." + strconv.FormatInt(t.seq, 10)}
	for _, id := range sortedIDs(t.apps) {
		a := t.apps[id]
		switch {
		case from >= 0 && a.changed <= from:
		case a.deleted && from >= 0:
			d.Removed = append(d.Removed, id)
		case !a.deleted:
			d.Changed = append(d.Changed, cloneApp(a.app))
		}
	}
	return d, nil
}

// Applications implements TenantGraph. It leaves out the app registrations
// HideFromList hides.
func (f *fakeTenantGraph) Applications(ctx context.Context) ([]Application, error) {
	t, err := f.tenant(ctx, true)
	if err != nil {
		return nil, err
	}
	defer f.g.mu.Unlock()
	var out []Application
	for _, id := range sortedIDs(t.apps) {
		if a := t.apps[id]; !a.deleted && !t.unlisted[id] {
			out = append(out, cloneApp(a.app))
		}
	}
	return out, nil
}

func sortedIDs(apps map[uuid.UUID]*fakeApp) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(apps))
	for id := range apps {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return ids
}

// Application implements TenantGraph.
func (f *fakeTenantGraph) Application(ctx context.Context, objectID uuid.UUID) (Application, error) {
	t, err := f.tenant(ctx, true)
	if err != nil {
		return Application{}, err
	}
	defer f.g.mu.Unlock()
	a, ok := t.apps[objectID]
	if !ok || a.deleted {
		return Application{}, ErrNotFound
	}
	if a.readErr != nil {
		return Application{}, a.readErr
	}
	if a.failReads {
		return Application{}, &ConnectionError{Problem: ProblemUnreachable, Err: &GraphError{Status: 503, Code: "serviceUnavailable", Message: "fake: reading the app registration failed"}}
	}
	if a.stale != nil && a.staleReads > 0 {
		a.staleReads--
		return cloneApp(*a.stale), nil
	}
	return cloneApp(a.app), nil
}

// ApplicationByAppID implements TenantGraph.
func (f *fakeTenantGraph) ApplicationByAppID(ctx context.Context, appID uuid.UUID) (Application, error) {
	t, err := f.tenant(ctx, true)
	if err != nil {
		return Application{}, err
	}
	defer f.g.mu.Unlock()
	for _, id := range sortedIDs(t.apps) {
		if a := t.apps[id]; !a.deleted && a.app.AppID == appID {
			return cloneApp(a.app), nil
		}
	}
	return Application{}, ErrNotFound
}

// Owners implements TenantGraph.
func (f *fakeTenantGraph) Owners(ctx context.Context, objectID uuid.UUID) ([]uuid.UUID, error) {
	t, err := f.tenant(ctx, true)
	if err != nil {
		return nil, err
	}
	defer f.g.mu.Unlock()
	t.ownerReads++
	a, ok := t.apps[objectID]
	if !ok || a.deleted {
		return nil, ErrNotFound
	}
	return slices.Clone(a.owners), nil
}

// AllOwners implements TenantGraph.
func (f *fakeTenantGraph) AllOwners(ctx context.Context) (map[uuid.UUID][]uuid.UUID, error) {
	t, err := f.tenant(ctx, true)
	if err != nil {
		return nil, err
	}
	defer f.g.mu.Unlock()
	out := map[uuid.UUID][]uuid.UUID{}
	for id, a := range t.apps {
		if !a.deleted {
			out[id] = slices.Clone(a.owners)
		}
	}
	return out, nil
}

// PasswordLifetime implements TenantGraph.
func (f *fakeTenantGraph) PasswordLifetime(ctx context.Context) (PasswordLifetime, error) {
	t, err := f.tenant(ctx, true)
	if err != nil {
		return PasswordLifetime{}, err
	}
	defer f.g.mu.Unlock()
	return t.policy, nil
}

// HasServicePrincipal implements TenantGraph. The connection's own app
// registration always has one. Like Graph, it needs Application.Read.All,
// which every write mode but Insufficient has; DenyServicePrincipalReads
// makes it answer 403 anyway.
func (f *fakeTenantGraph) HasServicePrincipal(ctx context.Context, appID uuid.UUID) (bool, error) {
	t, err := f.permissions(ctx)
	if err != nil {
		return false, err
	}
	defer f.g.mu.Unlock()
	if t.denySPReads {
		return false, &ConnectionError{Problem: ProblemConsentMissing, Err: &GraphError{
			Status: 403, Code: "Authorization_RequestDenied", Message: "fake: Insufficient privileges to complete the operation.",
		}}
	}
	return appID == t.seed.ClientID || t.servicePrincipals[appID], nil
}

// --- Test controls -----------------------------------------------------------

func (g *FakeGraph) mustTenant(tenantID uuid.UUID) *fakeTenant {
	t, ok := g.tenants[tenantID]
	if !ok {
		panic(fmt.Sprintf("FakeGraph has no tenant %s", tenantID))
	}
	return t
}

func (g *FakeGraph) mustApp(t *fakeTenant, objectID uuid.UUID) *fakeApp {
	a, ok := t.apps[objectID]
	if !ok {
		panic(fmt.Sprintf("FakeGraph tenant %s has no app registration %s", t.seed.TenantID, objectID))
	}
	return a
}

// changed records a change to a, for delta queries.
func (t *fakeTenant) changed(a *fakeApp) {
	t.seq++
	a.changed = t.seq
}

// FakeConnection returns the Entra connection of a seeded tenant.
func FakeConnection(tenantID uuid.UUID) Credentials {
	for _, s := range FakeTenants {
		if s.TenantID == tenantID {
			return Credentials{TenantID: s.TenantID, ClientID: s.ClientID, ClientSecret: logging.Secret(s.ClientSecret)}
		}
	}
	panic(fmt.Sprintf("no fake tenant %s", tenantID))
}

// AddTenant adds a fake Entra tenant, seeded like FakeTenants are.
func (g *FakeGraph) AddTenant(s FakeTenantSeed) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seed(s)
}

// AddApplication adds an app registration to a tenant and returns it.
func (g *FakeGraph) AddApplication(tenantID uuid.UUID, a FakeApp) Application {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	return g.addLocked(t, a, g.now().UTC(), t.seed.ClientID)
}

// RemoveApplication deletes an app registration, as deleting it in Entra
// does: it can be restored.
func (g *FakeGraph) RemoveApplication(tenantID, objectID uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	a := g.mustApp(t, objectID)
	a.deleted = true
	t.changed(a)
}

// RestoreApplication restores a deleted app registration.
func (g *FakeGraph) RestoreApplication(tenantID, objectID uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	a := g.mustApp(t, objectID)
	a.deleted = false
	t.changed(a)
}

// RenameApplication changes an app registration's display name.
func (g *FakeGraph) RenameApplication(tenantID, objectID uuid.UUID, name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	a := g.mustApp(t, objectID)
	a.app.DisplayName = name
	t.changed(a)
}

// AddClientSecret adds a client secret to an app registration and returns
// it. A negative lifetime adds one that has already expired.
func (g *FakeGraph) AddClientSecret(tenantID, objectID uuid.UUID, c FakeCredential) ClientSecret {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	a := g.mustApp(t, objectID)
	s := fakeSecret(t, a.app.DisplayName, len(a.app.ClientSecrets), c, g.now().UTC())
	s.KeyID = uuid.New()
	a.app.ClientSecrets = append(a.app.ClientSecrets, s)
	t.changed(a)
	return s
}

// SetClientSecretHint changes the hint Entra shows for a client secret, so
// tests can give two client secrets the same one.
func (g *FakeGraph) SetClientSecretHint(tenantID, objectID, keyID uuid.UUID, hint string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	a := g.mustApp(t, objectID)
	for i := range a.app.ClientSecrets {
		if a.app.ClientSecrets[i].KeyID == keyID {
			a.app.ClientSecrets[i].Hint = &hint
		}
	}
	t.changed(a)
}

// SetClientSecretStart changes when Entra says a client secret started,
// so tests can make one older or younger than it is.
func (g *FakeGraph) SetClientSecretStart(tenantID, objectID, keyID uuid.UUID, start time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	a := g.mustApp(t, objectID)
	for i := range a.app.ClientSecrets {
		if a.app.ClientSecrets[i].KeyID == keyID {
			s := start.UTC()
			a.app.ClientSecrets[i].Start = &s
		}
	}
	t.changed(a)
}

// SetClientSecretEnd changes when Entra says a client secret expires, or
// with nil gives it no expiry, so tests can make one expire, or Entra
// disagree with the mirror.
func (g *FakeGraph) SetClientSecretEnd(tenantID, objectID, keyID uuid.UUID, end *time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	a := g.mustApp(t, objectID)
	for i := range a.app.ClientSecrets {
		if a.app.ClientSecrets[i].KeyID == keyID {
			a.app.ClientSecrets[i].End = nil
			if end != nil {
				e := end.UTC()
				a.app.ClientSecrets[i].End = &e
			}
		}
	}
	t.changed(a)
}

// RemoveClientSecret deletes a client secret from an app registration.
func (g *FakeGraph) RemoveClientSecret(tenantID, objectID, keyID uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	a := g.mustApp(t, objectID)
	a.app.ClientSecrets = slices.DeleteFunc(a.app.ClientSecrets, func(s ClientSecret) bool { return s.KeyID == keyID })
	t.changed(a)
}

// RemoveClientSecretUnreported deletes a client secret from an app
// registration without delta queries reporting the change, as Graph's
// delta query has been seen to miss one. Only reading the app registration
// sees it.
func (g *FakeGraph) RemoveClientSecretUnreported(tenantID, objectID, keyID uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	a := g.mustApp(g.mustTenant(tenantID), objectID)
	a.app.ClientSecrets = slices.DeleteFunc(a.app.ClientSecrets, func(s ClientSecret) bool { return s.KeyID == keyID })
}

// FailApplicationReads makes reading one app registration fail, as if Graph
// were unavailable for it, or with false stops doing so. Delta queries
// still report it.
func (g *FakeGraph) FailApplicationReads(tenantID, objectID uuid.UUID, fail bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustApp(g.mustTenant(tenantID), objectID).failReads = fail
}

// RefuseApplicationReads makes reading one app registration fail with err, as
// Graph refusing it would, or with nil stops doing so. Delta queries still
// report it.
func (g *FakeGraph) RefuseApplicationReads(tenantID, objectID uuid.UUID, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustApp(g.mustTenant(tenantID), objectID).readErr = err
}

// SetOwners replaces an app registration's Entra owners. Like real Graph,
// delta queries don't report it: only AllOwners and Owners see it.
func (g *FakeGraph) SetOwners(tenantID, objectID uuid.UUID, owners []uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	a := g.mustApp(g.mustTenant(tenantID), objectID)
	a.owners = slices.Clone(owners)
}

// SetWriteMode changes the permissions granted to a tenant's connection.
// WriteModeInsufficient leaves Application.ReadWrite.OwnedBy alone, as real
// Graph has it: app registrations are still listed, but the connection's
// permissions can't be read, so Lookout finds it Insufficient.
func (g *FakeGraph) SetWriteMode(tenantID uuid.UUID, m WriteMode) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).seed.WriteMode = m
}

// SetServicePrincipal gives a tenant a service principal for the app with
// client ID appID, as approving it there would, or with false removes it.
func (g *FakeGraph) SetServicePrincipal(tenantID, appID uuid.UUID, exists bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	if exists {
		t.servicePrincipals[appID] = true
	} else {
		delete(t.servicePrincipals, appID)
	}
}

// DenyServicePrincipalReads makes reading a tenant's service principals
// fail with a 403, as if the connection lacked Application.Read.All, or
// with false lets it read them.
func (g *FakeGraph) DenyServicePrincipalReads(tenantID uuid.UUID, deny bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).denySPReads = deny
}

// SetPasswordLifetime changes a tenant's app management policy.
func (g *FakeGraph) SetPasswordLifetime(tenantID uuid.UUID, p PasswordLifetime) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).policy = p
}

// SetAppOwnerTenant makes a tenant's connection a multi-tenant app
// registration owned by home, as an app from another tenant that a user
// consented to would be.
func (g *FakeGraph) SetAppOwnerTenant(tenantID, home uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).home = home
}

// SetClientSecret changes the client secret a tenant's connection accepts,
// as rotating it would.
func (g *FakeGraph) SetClientSecret(tenantID uuid.UUID, secret string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).seed.ClientSecret = secret
}

// ExpireDeltaLinks makes Graph refuse every delta link handed out so far.
func (g *FakeGraph) ExpireDeltaLinks(tenantID uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	t.seq++
	t.minDelta = t.seq
}

// SetDeltaUnsupported makes a tenant refuse delta queries, as Graph refuses
// an Azure AD B2C tenant's, with a 400 Request_UnsupportedQuery, or with false
// answers them again. Only a delta query from the start fails with
// ErrDeltaUnsupported; one from a delta link fails with the 400 alone.
func (g *FakeGraph) SetDeltaUnsupported(tenantID uuid.UUID, unsupported bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).noDelta = unsupported
}

// DeltaQueries returns how many delta queries a tenant has been sent.
func (g *FakeGraph) DeltaQueries(tenantID uuid.UUID) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mustTenant(tenantID).deltaQueries
}

// HideFromList makes listing a tenant's app registrations (Applications)
// leave one out, though reading it alone still finds it, or with false lists
// it again.
func (g *FakeGraph) HideFromList(tenantID, objectID uuid.UUID, hide bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	g.mustApp(t, objectID)
	if hide {
		t.unlisted[objectID] = true
	} else {
		delete(t.unlisted, objectID)
	}
}

// ThrottleRemoves makes Graph throttle each of the next n removePassword
// calls in a tenant once, with Retry-After wait, before the Graph client's
// retry of it goes through, as OnThrottled observers hear.
func (g *FakeGraph) ThrottleRemoves(tenantID uuid.UUID, n int, wait time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	t.throttledRemoves, t.throttleWait = n, wait
}

// ThrottleNext makes the next n requests to a tenant count as throttled
// and retried.
func (g *FakeGraph) ThrottleNext(tenantID uuid.UUID, n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).throttle = n
}

// Applications returns a tenant's app registrations that aren't deleted.
func (g *FakeGraph) Applications(tenantID uuid.UUID) []Application {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	var out []Application
	for _, id := range sortedIDs(t.apps) {
		if a := t.apps[id]; !a.deleted {
			out = append(out, cloneApp(a.app))
		}
	}
	return out
}

// ServicePrincipalID returns the object ID of a tenant connection's
// service principal.
func (g *FakeGraph) ServicePrincipalID(tenantID uuid.UUID) uuid.UUID {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mustTenant(tenantID).spID
}

// AddPassword implements TenantGraph. Like Graph, it needs a write mode
// that covers the app registration: Tenant-wide, or Owned-only with the
// connection one of its Entra owners. The value is random, shaped like
// Entra's (newValueLocked), unless the test chose them
// (SetNewClientSecretValues). The fake keeps each value it makes, in memory
// (fakeTenant.values), so that Entra accepts it for a token, as it would.
func (f *fakeTenantGraph) AddPassword(ctx context.Context, objectID uuid.UUID, displayName string, end time.Time) (NewClientSecret, error) {
	if err := ctx.Err(); err != nil {
		return NewClientSecret{}, err
	}
	t, err := f.tenant(ctx, true)
	if err != nil {
		return NewClientSecret{}, err
	}
	defer f.g.mu.Unlock()
	a, ok := t.apps[objectID]
	if !ok || a.deleted {
		return NewClientSecret{}, ErrNotFound
	}
	if err := t.mayWrite(a); err != nil {
		return NewClientSecret{}, err
	}
	if strings.Contains(displayName, FakeGraphRefusingName) {
		return NewClientSecret{}, FakeAddPasswordRefusal()
	}
	if t.failAdd > 0 {
		t.failAdd--
		if t.addErr != nil {
			return NewClientSecret{}, t.addErr
		}
		return NewClientSecret{}, &ConnectionError{Problem: ProblemUnreachable, Err: &GraphError{Status: 503, Code: "serviceUnavailable", Message: "fake: addPassword failed"}}
	}
	value, err := f.g.newValueLocked()
	if err != nil {
		return NewClientSecret{}, err
	}
	now := f.g.now().UTC().Truncate(time.Second)
	name, hint, ends := displayName, value[:3], end.UTC().Truncate(time.Second)
	s := ClientSecret{KeyID: uuid.New(), DisplayName: &name, Hint: &hint, Start: &now, End: &ends}
	a.app.ClientSecrets = append(a.app.ClientSecrets, s)
	t.values[value] = fakeValue{appID: a.app.AppID, objectID: objectID, keyID: s.KeyID, rejected: t.rejectNew}
	t.changed(a)
	t.added++
	if t.lostAdd > 0 {
		t.lostAdd--
		return NewClientSecret{}, &ConnectionError{Problem: ProblemUnreachable, Err: &GraphError{Status: 504, Code: "gatewayTimeout", Message: "fake: addPassword acted, but its answer was lost"}}
	}
	return NewClientSecret{ClientSecret: s, Value: logging.Secret(value)}, nil
}

// newValueLocked is a new client secret value: the next of those the test
// chose, or a random one shaped like Entra's, 40 characters: three, which
// are its hint, then 8Q~, then 34 more. Being Entra's shape, it never looks
// like an error code (tokenerr.SafeCode), so no test passes or fails by the
// chance that it does.
func (g *FakeGraph) newValueLocked() (string, error) {
	g.made++
	if g.values != nil {
		// The panics don't quote the value: a test's leak sweep would report
		// it, in place of why.
		v := g.values(g.made)
		if len(v) < 3 {
			panic(fmt.Sprintf("fake Graph: chosen client secret value %d is %d characters, shorter than its hint, which is 3", g.made, len(v)))
		}
		for _, t := range g.tenants {
			if _, ok := t.values[v]; ok {
				panic(fmt.Sprintf("fake Graph: chosen client secret value %d was made before: choose a new one each time", g.made))
			}
		}
		return v, nil
	}
	raw := make([]byte, 30)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	random := strings.NewReplacer("+", "~", "/", "_", "=", "").Replace(base64.StdEncoding.EncodeToString(raw))
	return random[:3] + "8Q~" + random[6:], nil
}

// SetNewClientSecretValues makes the values of the client secrets that
// AddPassword creates from now on, in any tenant, values(n) for the nth, from
// 1, or with nil random ones again. AddPassword panics if a value is shorter
// than 3 characters, its hint, or is one the fake made before, in any tenant.
func (g *FakeGraph) SetNewClientSecretValues(values func(n int) string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.values, g.made = values, 0
}

// RemovePassword implements TenantGraph.
func (f *fakeTenantGraph) RemovePassword(ctx context.Context, objectID, keyID uuid.UUID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t, err := f.tenant(ctx, true)
	if err != nil {
		return err
	}
	defer f.g.mu.Unlock()
	a, ok := t.apps[objectID]
	if !ok || a.deleted {
		// As the Graph client answers: the app registration being gone is
		// fine.
		return nil
	}
	if err := t.mayWrite(a); err != nil {
		return err
	}
	if t.throttledRemoves > 0 {
		// As the Graph client does with a 429: count it, say so, and retry,
		// which goes through. The fake doesn't wait.
		t.throttledRemoves--
		f.g.Metrics.throttled(t.seed.TenantID, t.throttleWait)
		throttledIn(ctx, t.throttleWait)
	}
	if t.lostRemove > 0 && slices.ContainsFunc(a.app.ClientSecrets, func(s ClientSecret) bool { return s.KeyID == keyID }) {
		t.lostRemove--
		a.app.ClientSecrets = slices.DeleteFunc(a.app.ClientSecrets, func(s ClientSecret) bool { return s.KeyID == keyID })
		t.changed(a)
		t.removed++
		return &ConnectionError{Problem: ProblemUnreachable, Err: &GraphError{Status: 504, Code: "gatewayTimeout", Message: "fake: removePassword acted, but its answer was lost"}}
	}
	if t.failRemove > 0 {
		t.failRemove--
		if t.removeErr != nil {
			return t.removeErr
		}
		return &ConnectionError{Problem: ProblemUnreachable, Err: &GraphError{Status: 503, Code: "serviceUnavailable", Message: "fake: removePassword failed"}}
	}
	if !slices.ContainsFunc(a.app.ClientSecrets, func(s ClientSecret) bool { return s.KeyID == keyID }) {
		// As Graph answers for a key ID it doesn't know.
		return &GraphError{Status: 400, Code: "Request_BadRequest", Message: "fake: No password credential found with keyId."}
	}
	a.app.ClientSecrets = slices.DeleteFunc(a.app.ClientSecrets, func(s ClientSecret) bool { return s.KeyID == keyID })
	t.changed(a)
	t.removed++
	return nil
}

// mayWrite fails as Graph does when the connection's write mode doesn't
// cover a. g.mu must be held.
func (t *fakeTenant) mayWrite(a *fakeApp) error {
	switch {
	case t.seed.WriteMode == WriteModeTenantWide:
		return nil
	case t.seed.WriteMode == WriteModeOwnedOnly && slices.Contains(a.owners, t.spID):
		return nil
	}
	return &ConnectionError{Problem: ProblemConsentMissing, Err: &GraphError{
		Status: 403, Code: "Authorization_RequestDenied", Message: "fake: Insufficient privileges to complete the operation.",
	}}

}

// RejectNewClientSecrets makes Entra refuse tokens for the client secrets
// AddPassword creates in a tenant from now on, as if they never finished
// propagating, or with false stops doing so for those it creates next.
func (g *FakeGraph) RejectNewClientSecrets(tenantID uuid.UUID, reject bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).rejectNew = reject
}

// RefuseSecret makes Entra refuse a client secret, as it does, at random, one
// it hasn't finished propagating, or, with refuse false, accept it again.
func (g *FakeGraph) RefuseSecret(tenantID uuid.UUID, secret logging.Secret, refuse bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	if t.refused == nil {
		t.refused = map[string]bool{}
	}
	t.refused[secret.Reveal()] = refuse
}

// FailNextAddPasswords makes the next n addPassword calls to a tenant fail
// as if Graph were unavailable.
func (g *FakeGraph) FailNextAddPasswords(tenantID uuid.UUID, n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	t.failAdd, t.addErr = n, nil
}

// FakeGraphRefusingName is a Key Vault secret name whose rotations Graph
// always refuses in fake mode, as FakeVaultWriteFails is a vault whose writes
// Key Vault does: an addPassword whose display name, which every rotation's
// starts with "Lookout: " and the Key Vault secret name, has it, is refused
// with FakeAddPasswordRefusal. End-to-end tests use it, as they can't reach
// the fake to set RefuseNextAddPasswords.
const FakeGraphRefusingName = "lookout-fake-graph-refuses"

// FakeAddPasswordRefusal is how the fake refuses an addPassword for
// FakeGraphRefusingName: a 400 shaped like Graph's, with markup in its
// message that must be shown as text.
func FakeAddPasswordRefusal() *GraphError {
	return &GraphError{
		Status: 400, Code: "Fake_AddPasswordRefused",
		Message:   "The fake Graph refuses <b>addPassword</b> for " + FakeGraphRefusingName + ".",
		RequestID: "00000000-0000-4000-8000-0000000fa1ed",
	}
}

// RefuseNextAddPasswords makes the next n addPassword calls to a tenant fail
// with err, as Graph refusing them would: a *GraphError for a 4xx, or a
// *ConnectionError around one.
func (g *FakeGraph) RefuseNextAddPasswords(tenantID uuid.UUID, n int, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	t.failAdd, t.addErr = n, err
}

// LoseNextAddPasswordAnswers makes the next n addPassword calls to a tenant
// create the client secret, as Graph would, and then fail as if the answer
// were lost on the way back.
func (g *FakeGraph) LoseNextAddPasswordAnswers(tenantID uuid.UUID, n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).lostAdd = n
}

// FailNextRemovePasswords makes the next n removePassword calls to a
// tenant fail as if Graph were unavailable.
func (g *FakeGraph) FailNextRemovePasswords(tenantID uuid.UUID, n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	t.failRemove, t.removeErr = n, nil
}

// RefuseNextRemovePasswords makes the next n removePassword calls to a
// tenant fail with err, as Graph refusing them would.
func (g *FakeGraph) RefuseNextRemovePasswords(tenantID uuid.UUID, n int, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.mustTenant(tenantID)
	t.failRemove, t.removeErr = n, err
}

// LoseNextRemovePasswordAnswers makes the next n removePassword calls to a
// tenant delete the client secret but answer with an error, as a timeout
// after Graph acted would.
func (g *FakeGraph) LoseNextRemovePasswordAnswers(tenantID uuid.UUID, n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mustTenant(tenantID).lostRemove = n
}

// StaleNextApplicationRead makes the next read of one app registration
// answer with it as it is now, whatever changes meanwhile, as a Graph
// replica that hasn't caught up would.
func (g *FakeGraph) StaleNextApplicationRead(tenantID, objectID uuid.UUID) {
	g.StaleApplicationReads(tenantID, objectID, 1)
}

// StaleApplicationReads makes the next n reads of one app registration
// answer with it as it is now, whatever changes meanwhile.
func (g *FakeGraph) StaleApplicationReads(tenantID, objectID uuid.UUID, n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	a := g.mustApp(g.mustTenant(tenantID), objectID)
	snapshot := cloneApp(a.app)
	a.stale, a.staleReads = &snapshot, n
}

// PasswordsAdded counts the addPassword calls a tenant has answered.
func (g *FakeGraph) PasswordsAdded(tenantID uuid.UUID) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mustTenant(tenantID).added
}

// OwnerReads counts the reads of one app registration's Entra owners a
// tenant has answered, as a single claim's live ownership check makes.
func (g *FakeGraph) OwnerReads(tenantID uuid.UUID) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mustTenant(tenantID).ownerReads
}

// PasswordsRemoved counts the removePassword calls a tenant has answered.
func (g *FakeGraph) PasswordsRemoved(tenantID uuid.UUID) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mustTenant(tenantID).removed
}
