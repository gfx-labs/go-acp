package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
)

// The schema marks some members as lenient: a reader takes a value it cannot
// read as the member's default, and drops an item it cannot read from a list,
// rather than refuse the whole message. The generated types decode such a
// member through one of the types below, which write to the real field.

// lenient decodes a member and leaves the field as it is when the value is
// bad, unless strict is set. With keepNull a null does the same: the field
// starts at a default that is not its zero value.
type lenient[T any] struct {
	to       *T
	keepNull bool
	strict   bool
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *lenient[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	b, err := dec.ReadValue()
	if err != nil {
		return err
	}
	if l.keepNull && b.Kind() == 'n' {
		return nil
	}
	// Decoded apart, so that a bad value leaves nothing behind.
	var v T
	err = json.Unmarshal(b, &v, dec.Options())
	switch {
	case err == nil:
		*l.to = v
	case l.strict:
		return err
	}
	return nil
}

// lenientInt is lenient for an integer with a range: one that is out of it is
// a bad value.
type lenientInt struct {
	to       **int64
	min, max int64
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *lenientInt) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var n *int64
	if err := (&lenient[*int64]{to: &n}).UnmarshalJSONFrom(dec); err != nil {
		return err
	}
	if n != nil && l.min <= *n && *n <= l.max {
		*l.to = n
	}
	return nil
}

// lenientList decodes a list and drops the items that cannot be read. A null
// leaves the field as it is, and so does a value that is no list, unless
// strict is set.
type lenientList[T any] struct {
	to     *[]T
	strict bool
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *lenientList[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	b, err := dec.ReadValue()
	if err != nil {
		return err
	}
	items, err := goodItems[T](b, dec.Options())
	switch {
	case err == nil && items != nil:
		*l.to = items
	case l.strict:
		return err
	}
	return nil
}

// lenientPatchList is lenientList for a patch field.
type lenientPatchList[T any] struct {
	to     *Patch[[]T]
	strict bool
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *lenientPatchList[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	b, err := dec.ReadValue()
	if err != nil {
		return err
	}
	if b.Kind() == 'n' {
		*l.to = PatchNull[[]T]()
		return nil
	}
	items, err := goodItems[T](b, dec.Options())
	switch {
	case err == nil:
		*l.to = PatchSet(items)
	case l.strict:
		return err
	}
	return nil
}

// goodItems returns the items of a list that can be read. An item that lacks
// a member it requires cannot: it would come out blank. A null list has no
// items and is nil.
func goodItems[T any](b jsontext.Value, opts json.Options) ([]T, error) {
	var raw []jsontext.Value
	if err := json.Unmarshal(b, &raw); err != nil || raw == nil {
		return nil, err
	}
	items := make([]T, 0, len(raw))
	for _, item := range raw {
		var v T
		if item.Kind() != 'n' && json.Unmarshal(item, &v, opts, requireMembers) == nil {
			items = append(items, v)
		}
	}
	return items, nil
}

// member is a member of an object that requireMembers looks at.
type member struct {
	name string
	// optional: the member may be missing, and only its items are looked at.
	optional bool
	// null: the member may be null.
	null bool
	// items: the member holds plain values, none of which may be null.
	items bool
}

// object is a generated struct with members that requireMembers looks at.
type object interface {
	members() []member
	// fields returns what the struct's members are decoded into, a value
	// whose type is not an object.
	fields() any
}

// requireMembers is the option to refuse an object that lacks a member its
// schema requires, or has a null where the schema has none. Without it such a
// member reads as the zero value.
var requireMembers = json.WithUnmarshalers(json.UnmarshalFromFunc(func(dec *jsontext.Decoder, v object) error {
	b, err := dec.ReadValue()
	if err != nil {
		return err
	}
	if b.Kind() != '{' {
		return errors.New("not an object")
	}
	have, _ := objectMembers(b)
	for _, m := range v.members() {
		value, ok := have[m.name]
		switch {
		case !ok && !m.optional:
			return fmt.Errorf("%s is required", m.name)
		case !ok:
		case value.Kind() == 'n' && !m.null:
			return fmt.Errorf("%s is null", m.name)
		case m.items && hasNullItem(value):
			return fmt.Errorf("%s has a null item", m.name)
		}
	}
	return json.Unmarshal(b, v.fields(), dec.Options())
}))

// hasNullItem reports whether a list or an object holds a null.
func hasNullItem(b jsontext.Value) bool {
	var values []jsontext.Value
	switch b.Kind() {
	case '[':
		if json.Unmarshal(b, &values) != nil {
			return false
		}
	case '{':
		members, _ := objectMembers(b)
		for _, v := range members {
			values = append(values, v)
		}
	}
	for _, v := range values {
		if v.Kind() == 'n' {
			return true
		}
	}
	return false
}
