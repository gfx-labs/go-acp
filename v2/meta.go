package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
)

// ErrMetaKeyNotFound is the error that Meta.Get wraps when there is no value
// under the key.
var ErrMetaKeyNotFound = errors.New("acp: no such _meta key")

// Meta is the _meta member of a type: data that a client or an agent attaches
// for its own use. Each value holds the JSON as it was read, so a number
// keeps every digit. Read one with Get and write one with Set.
type Meta map[string]jsontext.Value

// NewMeta returns a Meta with each value encoded as JSON.
func NewMeta(values map[string]any) (Meta, error) {
	m := make(Meta, len(values))
	for key, value := range values {
		if err := m.Set(key, value); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// Get decodes the value of key into v. Without one it returns an error that
// wraps ErrMetaKeyNotFound.
func (m Meta) Get(key string, v any) error {
	raw, ok := m[key]
	if !ok {
		return fmt.Errorf("%w: %q", ErrMetaKeyNotFound, key)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("acp: _meta key %q: %w", key, err)
	}
	return nil
}

// Set encodes v and stores it under key. It makes the map when m is nil.
func (m *Meta) Set(key string, v any) error {
	raw, err := json.Marshal(v, wireOptions)
	if err != nil {
		return fmt.Errorf("acp: _meta key %q: %w", key, err)
	}
	if *m == nil {
		*m = Meta{}
	}
	(*m)[key] = raw
	return nil
}

// UnmarshalJSONFrom reads anything but an object as no metadata, which is how
// the schema has a reader treat it.
func (m *Meta) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '{' {
		*m = nil
		return dec.SkipValue()
	}
	return json.UnmarshalDecode(dec, (*map[string]jsontext.Value)(m))
}
