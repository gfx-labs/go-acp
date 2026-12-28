package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
)

// Generated unions inspect the shape before decoding a variant. ReadValue
// validates syntax first. Values returned here are only used during that decode.
type objectValue map[string]jsontext.Value

type arrayValue []objectValue

func objectMembers(b jsontext.Value) (objectValue, bool) {
	if b.Kind() != '{' {
		return nil, false
	}
	var members objectValue
	err := json.Unmarshal(b, &members)
	return members, err == nil
}

func arrayItemMembers(b jsontext.Value) (arrayValue, bool) {
	if b.Kind() != '[' {
		return nil, false
	}
	var items arrayValue
	err := json.Unmarshal(b, &items)
	if err != nil {
		return nil, false
	}
	for _, item := range items {
		if item == nil {
			return nil, false
		}
	}
	return items, true
}

func (o objectValue) has(name string) bool {
	_, ok := o[name]
	return ok
}

func (a arrayValue) allHave(names ...string) bool {
	for _, item := range a {
		for _, name := range names {
			if !item.has(name) {
				return false
			}
		}
	}
	return true
}

// variants tries the variants of a union on one value and keeps the error of
// the first that did not fit.
type variants struct {
	union string
	err   error
}

// fits reports whether the variant was decoded.
func (t *variants) fits(variant string, err error) bool {
	if err != nil && t.err == nil {
		t.err = fmt.Errorf("%s: variant %s: %w", t.union, variant, err)
	}
	return err == nil
}

// failed is the error of a value that no variant fits.
func (t *variants) failed() error {
	if t.err != nil {
		return t.err
	}
	return errors.New(t.union + ": no matching variant")
}

func decodeVariant[T any](b jsontext.Value, to **T, opts json.Options) error {
	v := new(T)
	if err := json.Unmarshal(b, v, opts); err != nil {
		return err
	}
	*to = v
	return nil
}
