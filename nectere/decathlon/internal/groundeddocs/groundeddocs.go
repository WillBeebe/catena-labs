// Package groundeddocs embeds neutral, general-purpose Fari 2, Fari 4, and
// Fari 5 language reference guides for grounded evaluation conditions.
//
// Guides contain only general syntax and semantics documentation (no case IDs,
// answers, oracle tokens, or private repository details). This package imports
// only the Go standard library and internal/wire, defines zero init()
// functions, and returns fresh defensive copies from every slice/map accessor.
package groundeddocs

import (
	"cmp"
	_ "embed"
	"fmt"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// Canonical asset identifiers and media type for the embedded reference guides.
const (
	DocFari2ID        = "doc_fari2_ref"
	DocFari4ID        = "doc_fari4_ref"
	DocFari5ID        = "doc_fari5_ref"
	MediaTypeMarkdown = "text/markdown; charset=utf-8"
)

// Embedded as immutable Go strings so callers can never alias or mutate backing data.
var (
	//go:embed fari2_ref.md
	rawDocFari2 string
	//go:embed fari4_ref.md
	rawDocFari4 string
	//go:embed fari5_ref.md
	rawDocFari5 string
)

func rawByID(id string) (string, bool) {
	switch id {
	case DocFari2ID:
		return rawDocFari2, true
	case DocFari4ID:
		return rawDocFari4, true
	case DocFari5ID:
		return rawDocFari5, true
	default:
		return "", false
	}
}

func orderedIDs() []string {
	return []string{DocFari2ID, DocFari4ID, DocFari5ID}
}

// AssetRef returns the canonical wire.AssetRef for id and true, or the zero
// value and false if id is not a known embedded reference guide.
func AssetRef(id string) (wire.AssetRef, bool) {
	raw, ok := rawByID(id)
	if !ok {
		return wire.AssetRef{}, false
	}
	return wire.AssetRef{
		ID:        id,
		ByteLen:   int64(len(raw)),
		SHA256:    wire.DigestBytes([]byte(raw)),
		MediaType: MediaTypeMarkdown,
	}, true
}

// MustAssetRef returns the canonical wire.AssetRef for id or panics if id is unknown.
func MustAssetRef(id string) wire.AssetRef {
	ref, ok := AssetRef(id)
	if !ok {
		panic(fmt.Sprintf("groundeddocs: unknown document id %q", id))
	}
	return ref
}

// RefsForIDs returns a fresh, non-nil slice of wire.AssetRef entries for ids,
// sorted deterministically by ID. Unknown or duplicate IDs return an error.
func RefsForIDs(ids ...string) ([]wire.AssetRef, error) {
	out := make([]wire.AssetRef, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			return nil, fmt.Errorf("groundeddocs: duplicate document id %q", id)
		}
		ref, ok := AssetRef(id)
		if !ok {
			return nil, fmt.Errorf("groundeddocs: unknown document id %q", id)
		}
		seen[id] = struct{}{}
		out = append(out, ref)
	}
	slices.SortFunc(out, func(a, b wire.AssetRef) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

// AllRefs returns a fresh slice containing all embedded reference guide
// wire.AssetRef entries in ascending ID order.
func AllRefs() []wire.AssetRef {
	ids := orderedIDs()
	out := make([]wire.AssetRef, 0, len(ids))
	for _, id := range ids {
		out = append(out, MustAssetRef(id))
	}
	return out
}

// Bytes returns a fresh copy of the raw UTF-8 markdown bytes for id and true,
// or nil and false if id is unknown.
func Bytes(id string) ([]byte, bool) {
	raw, ok := rawByID(id)
	if !ok {
		return nil, false
	}
	return []byte(raw), true
}

// Assets returns a fresh map from document ID to a fresh copy of its markdown
// bytes, suitable for passing directly to fixture.ValidateOptions.Assets.
func Assets() map[string][]byte {
	ids := orderedIDs()
	out := make(map[string][]byte, len(ids))
	for _, id := range ids {
		b, _ := Bytes(id)
		out[id] = b
	}
	return out
}
