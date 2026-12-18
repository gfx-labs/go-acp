package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// Patch is an optional field of an update that changes a value the receiver
// keeps, where the schema gives null a meaning of its own. It has one state
// for each form of the member on the wire:
//
//   - unset, the zero Patch: the member is absent and the value stays as it is;
//   - null: the member is null, which clears the value;
//   - set: the member holds a value, which replaces it.
//
// Make one with PatchSet, PatchNull or PatchFromPtr, and read it with Value,
// Ptr, IsNull and IsUnset. A field that holds a Patch is tagged omitzero, so
// an unset Patch is left out.
type Patch[T any] struct {
	value T
	state patchState
}

type patchState uint8

const (
	patchUnset patchState = iota
	patchNull
	patchSet
)

// PatchSet returns the Patch that replaces the value with v. A nil slice or
// map is written as an empty one, not as null.
func PatchSet[T any](v T) Patch[T] { return Patch[T]{value: v, state: patchSet} }

// PatchNull returns the Patch that clears the value.
func PatchNull[T any]() Patch[T] { return Patch[T]{state: patchNull} }

// PatchFromPtr returns PatchSet(*p), or an unset Patch when p is nil.
func PatchFromPtr[T any](p *T) Patch[T] {
	if p == nil {
		return Patch[T]{}
	}
	return PatchSet(*p)
}

// Value returns the value of a set Patch and true, or the zero T and false.
func (p Patch[T]) Value() (T, bool) { return p.value, p.state == patchSet }

// Ptr returns a pointer to a copy of the value of a set Patch, or nil.
func (p Patch[T]) Ptr() *T {
	if p.state != patchSet {
		return nil
	}
	return &p.value
}

// IsNull reports whether p clears the value.
func (p Patch[T]) IsNull() bool { return p.state == patchNull }

// IsUnset reports whether p leaves the value as it is.
func (p Patch[T]) IsUnset() bool { return p.state == patchUnset }

// IsZero reports whether p is unset, which omitzero leaves out.
func (p Patch[T]) IsZero() bool { return p.state == patchUnset }

// MarshalJSONTo writes the value of a set Patch, and null otherwise.
func (p Patch[T]) MarshalJSONTo(enc *jsontext.Encoder) error {
	if p.state != patchSet {
		return enc.WriteToken(jsontext.Null)
	}
	// The connection writes a nil slice or map as null, which here would
	// read as a clear.
	return json.MarshalEncode(enc, p.value, json.FormatNilSliceAsNull(false), json.FormatNilMapAsNull(false))
}

// UnmarshalJSONFrom reads null as a clear and anything else as a value of T.
// It is called only for a member that is present, so an absent member leaves
// the Patch unset.
func (p *Patch[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == 'n' {
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		*p = PatchNull[T]()
		return nil
	}
	var v T
	if err := json.UnmarshalDecode(dec, &v); err != nil {
		return err
	}
	*p = PatchSet(v)
	return nil
}
