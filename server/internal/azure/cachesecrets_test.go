package azure

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// holds reports whether v, or anything it reaches, holds secret. A function
// other than a clock may, as it may capture anything.
func holds(v reflect.Value, name, secret string, seen map[uintptr]bool) bool {
	switch v.Kind() {
	case reflect.String:
		return strings.Contains(v.String(), secret)
	case reflect.Func:
		return !v.IsNil() && name != "now"
	case reflect.Pointer:
		if v.IsNil() || seen[v.Pointer()] {
			return false
		}
		seen[v.Pointer()] = true
		return holds(v.Elem(), name, secret, seen)
	case reflect.Interface:
		return !v.IsNil() && holds(v.Elem(), name, secret, seen)
	case reflect.Struct:
		for i := range v.NumField() {
			if holds(v.Field(i), v.Type().Field(i).Name, secret, seen) {
				return true
			}
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			if holds(it.Key(), name, secret, seen) || holds(it.Value(), name, secret, seen) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			return strings.Contains(string(v.Bytes()), secret)
		}
		for i := range v.Len() {
			if holds(v.Index(i), name, secret, seen) {
				return true
			}
		}
	}
	return false
}

// The caches outlive the calls, and keep what's in them for connections long
// replaced, and for credentials Entra refused. They hold hashes and tokens,
// never a client secret.
func TestTokenCachesHoldNoClientSecret(t *testing.T) {
	creds := Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: logging.Secret(leakCanary)}
	if !holds(reflect.ValueOf(&graphTenant{creds: creds}), "", leakCanary, map[uintptr]bool{}) ||
		!holds(reflect.ValueOf(func() { _ = creds }), "fetch", leakCanary, map[uintptr]bool{}) {
		t.Fatal("holds finds nothing")
	}
	for name, refuse := range map[string]bool{"used": false, "refused by Entra": true} {
		t.Run(name, func(t *testing.T) {
			s := graphtest.New(t, graphtest.ReadAll)
			if refuse {
				s.OnToken(refuseToken)
			}
			v := newGroupVault(t)
			v.assigned = true
			if refuse {
				v.onToken = refuseToken
			}
			g := NewGraphClient(GraphOptions{AuthorityURL: s.URL, GraphURL: s.URL + "/v1.0"})
			k := NewKeyVaultClient(KeyVaultOptions{AuthorityURL: v.srv.URL, rewrite: v.srv.URL})
			calls := func(ctx context.Context) []error {
				tg, kv := g.Tenant(creds), k.Tenant(creds)
				_, graphErr := tg.Permissions(ctx)
				_, vaultErr := kv.Check(ctx, testVaultURI, "x")
				return []error{tg.CheckToken(ctx), graphErr, kv.CheckToken(ctx), vaultErr,
					kv.SetSecret(ctx, testVaultURI, "x", "v", time.Now(), nil)}
			}
			for i, err := range calls(t.Context()) {
				if (err != nil) != refuse {
					t.Errorf("call %d: %v", i, err)
				}
			}
			if len(g.tenants) != 1 || len(k.tokens) != 1 {
				t.Fatalf("%d Graph and %d Key Vault entries, want 1 each", len(g.tenants), len(k.tokens))
			}
			if holds(reflect.ValueOf(g.tenants), "", leakCanary, map[uintptr]bool{}) {
				t.Error("the Graph client's cache holds the client secret")
			}
			if holds(reflect.ValueOf(k.tokens), "", leakCanary, map[uintptr]bool{}) {
				t.Error("the Key Vault client's cache holds the client secret")
			}
		})
	}
}
