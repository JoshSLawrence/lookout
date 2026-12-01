package keyvaults

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The lists of the Key Vaults pages, a page at a time by keyset cursor
// (lists-at-scale.md §9, slice 9): a Registered vault's Rotation bindings,
// and the unregistered vaults in use.

// Bounds on a page, as every paged list has them (lists-at-scale.md §4.2).
const (
	// DefaultLimit is how many rows a list returns when the request doesn't
	// say.
	DefaultLimit = 25
	// MaxLimit is the most rows a list returns at once.
	MaxLimit = 100
)

var (
	// ErrInvalidLimit means a Page's Limit is out of bounds.
	ErrInvalidLimit = fmt.Errorf("limit must be between 1 and %d", MaxLimit)
	// ErrInvalidCursor means a Page's After isn't a cursor the list gave
	// out.
	ErrInvalidCursor = errors.New("invalid cursor")
)

// maxCursorText is the most bytes a cursor's text may hold: well over a
// vault URI, a Key Vault secret's name (127 characters) or an app
// registration's name, lower-cased.
const maxCursorText = 4096

// Page is which page of a list to return.
type Page struct {
	// Limit is the most rows to return, from 1 to MaxLimit.
	Limit int
	// After is the Next of the page before, or "" for the first page.
	After string
}

// size is how many rows to read for the page: its limit, and one more,
// which says whether there's a next page. It returns ErrInvalidLimit for a
// limit out of bounds.
func (p Page) size() (int32, error) {
	if p.Limit < 1 || p.Limit > MaxLimit {
		return 0, ErrInvalidLimit
	}
	return int32(p.Limit) + 1, nil
}

// cursor is where a page of a list ends, and which list it's of, so a
// cursor from another list, or another vault's, is refused rather than
// read as a place in this one.
type cursor interface {
	list() uint64
}

func encodeCursor(c cursor) string {
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeCursor reads s, a cursor encodeCursor gave out for list. It reports
// false for anything else, and for text that isn't UTF-8, has a NUL, which
// PostgreSQL's text can't hold, or is longer than maxCursorText.
func decodeCursor[C cursor](s string, list uint64) (C, bool) {
	var c C
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return c, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil || c.list() != list {
		var zero C
		return zero, false
	}
	return c, true
}

func cursorText(s string) bool {
	return len(s) <= maxCursorText && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func listKey(kind string, id uuid.UUID) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(kind + "\x00" + id.String()))
	return h.Sum64()
}

// unregisteredCursor is where a page of the unregistered vaults in use
// ends: the last one's bindings and vault URI.
type unregisteredCursor struct {
	List     uint64 `json:"l"`
	Bindings int64  `json:"b"`
	URI      string `json:"u"`
}

func (c unregisteredCursor) list() uint64 {
	if c.Bindings < 1 || !cursorText(c.URI) {
		return 0
	}
	return c.List
}

func unregisteredListKey(org uuid.UUID) uint64 { return listKey("unregistered-vaults", org) }

// bindingCursor is where a page of a Registered vault's Rotation bindings
// ends: the last one's place in their order.
type bindingCursor struct {
	List       uint64    `json:"l"`
	Registered bool      `json:"r,omitempty"`
	Healthy    bool      `json:"h,omitempty"`
	Name       string    `json:"n"`
	Secret     string    `json:"s"`
	ID         uuid.UUID `json:"i"`
}

func (c bindingCursor) list() uint64 {
	if c.ID == uuid.Nil || !cursorText(c.Name) || !cursorText(c.Secret) {
		return 0
	}
	return c.List
}

func bindingListKey(vault uuid.UUID) uint64 { return listKey("registered-vault-bindings", vault) }

// Binding is a Rotation binding that writes to a vault's URI.
type Binding = dbq.ListBindingsAtVaultURIRow

// VaultBindings is a page of the Rotation bindings that write to a
// Registered vault's URI.
type VaultBindings struct {
	// Bindings are a page of them: those not on it first, then failing and
	// broken ones, then by app registration and Key Vault secret name.
	Bindings []Binding
	// Total counts them all, on every page.
	Total int64
	// Next is the cursor for the next page, or "" on the last one.
	Next string
}

// Bindings returns a page of the Rotation bindings that write to one of the
// Organization's Registered vaults' URI: those on it, and those that reach
// it as an unregistered vault. Only Organization admins may list them:
// anyone else gets tenancy.ErrForbidden, before p is looked at. A vault
// that isn't the Organization's is tenancy.ErrNotFound. It returns
// ErrInvalidLimit for a limit out of bounds, and ErrInvalidCursor for an
// After it didn't give out for this vault.
func (s *Service) Bindings(ctx context.Context, m tenancy.Membership, id uuid.UUID, p Page) (VaultBindings, error) {
	if !m.IsAdmin() {
		return VaultBindings{}, tenancy.ErrForbidden
	}
	size, err := p.size()
	if err != nil {
		return VaultBindings{}, err
	}
	var after *bindingCursor
	if p.After != "" {
		c, ok := decodeCursor[bindingCursor](p.After, bindingListKey(id))
		if !ok {
			return VaultBindings{}, ErrInvalidCursor
		}
		after = &c
	}
	var out VaultBindings
	err = s.inSnapshot(ctx, func(q *dbq.Queries) error {
		v, err := vault(ctx, q, m, id)
		if err != nil {
			return err
		}
		if out.Total, err = q.CountBindingsAtVaultURI(ctx, dbq.CountBindingsAtVaultURIParams{OrganizationID: m.OrgID, VaultUri: v.VaultUri}); err != nil {
			return fmt.Errorf("count the Rotation bindings at the vault URI: %w", err)
		}
		params := dbq.ListBindingsAtVaultURIParams{OrganizationID: m.OrgID, VaultUri: v.VaultUri, PageSize: size}
		if after != nil {
			params.AfterID, params.AfterRegistered, params.AfterHealthy = &after.ID, &after.Registered, &after.Healthy
			params.AfterName, params.AfterSecret = &after.Name, &after.Secret
		}
		out.Bindings, err = q.ListBindingsAtVaultURI(ctx, params)
		if err != nil {
			return fmt.Errorf("list the Rotation bindings at the vault URI: %w", err)
		}
		if len(out.Bindings) > p.Limit {
			out.Bindings = out.Bindings[:p.Limit]
			last := out.Bindings[len(out.Bindings)-1]
			out.Next = encodeCursor(bindingCursor{
				List: bindingListKey(id), Registered: last.Registered, Healthy: last.Healthy,
				Name: last.SortName, Secret: last.KeyVaultSecretName, ID: last.ID,
			})
		}
		return nil
	})
	if err != nil {
		return VaultBindings{}, err
	}
	return out, nil
}
