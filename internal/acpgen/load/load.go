// This file is modified from cmd/generate in github.com/coder/acp-go-sdk
// (commit 492745b, Apache-2.0). internal/acpgen/README.md lists the changes.

// Package load provides utilities to read the ACP JSON schema and
// accompanying metadata into minimal structures used by the generator.
package load

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
)

// Meta mirrors schema/meta.json for method maps and version.
type Meta struct {
	Version int `json:"version"`

	AgentMethods    map[string]string `json:"agentMethods"`
	ClientMethods   map[string]string `json:"clientMethods"`
	ProtocolMethods map[string]string `json:"protocolMethods,omitempty"`
}

// Schema is a minimal view over schema/schema.json definitions used by the generator.
type Schema struct {
	Defs map[string]*Definition `json:"$defs"`
}

// Discriminator specifies which property distinguishes union variants.
// Part of JSON Schema discriminator object support.
type Discriminator struct {
	PropertyName string `json:"propertyName"`
}

// Definition is a partial JSON Schema node the generator cares about.
type Definition struct {
	Description string                 `json:"description"`
	Type        any                    `json:"type"`
	Properties  map[string]*Definition `json:"properties"`
	Required    []string               `json:"required"`
	Enum        []any                  `json:"enum"`
	Items       *Definition            `json:"items"`
	// AdditionalProperties is the schema of the members that Properties does
	// not name.
	AdditionalProperties *Definition   `json:"additionalProperties"`
	Ref                  string        `json:"$ref"`
	AnyOf                []*Definition `json:"anyOf"`
	OneOf                []*Definition `json:"oneOf"`
	AllOf                []*Definition `json:"allOf"`
	DocsIgnore           bool          `json:"x-docs-ignore"`
	Title                string        `json:"title"`
	Const                any           `json:"const"`
	XSide                string        `json:"x-side"`
	XMethod              string        `json:"x-method"`
	// Default holds the JSON Schema default value, when present.
	// Used by generators to synthesize defaulting behavior.
	Default any `json:"default"`
	// Format, Minimum and Maximum give the range of an integer.
	Format  string `json:"format"`
	Minimum *int64 `json:"-"`
	Maximum *int64 `json:"-"`
	// IsMeta marks a _meta property.
	IsMeta bool `json:"-"`
	// MinLength is the JSON Schema minimum string length, when present.
	MinLength *int `json:"minLength"`
	// Discriminator specifies which property name distinguishes union variants.
	// Part of JSON Schema's discriminator object support.
	Discriminator *Discriminator `json:"discriminator,omitempty"`
	// DefaultOnError and SkipInvalidItems mark a lenient member: a reader
	// takes a bad value as the default, or drops a bad item.
	DefaultOnError   bool `json:"x-deserialize-default-on-error"`
	SkipInvalidItems bool `json:"x-deserialize-skip-invalid-items"`
	// DefaultOnNull marks a member whose null a reader takes as the default.
	DefaultOnNull bool `json:"x-deserialize-default-on-null"`

	// boolSchema records whether this definition was a boolean schema (true/false).
	// JSON Schema allows boolean schemas, where true matches anything and false matches nothing.
	// We ignore the semantic difference in codegen and treat both as permissive/unknown shapes.
	boolSchema *bool `json:"-"`
}

// UnmarshalJSON allows Definition to decode both object and boolean JSON Schema forms.
func (d *Definition) UnmarshalJSON(b []byte) error {
	// Trim whitespace for simple equality checks
	tb := bytes.TrimSpace(b)
	if bytes.Equal(tb, []byte("true")) || bytes.Equal(tb, []byte("false")) {
		v := bytes.Equal(tb, []byte("true"))
		// Reset to zero-value and record that this was a boolean schema.
		*d = Definition{}
		d.boolSchema = &v
		return nil
	}
	// Fallback to normal object decoding
	type alias Definition
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*d = Definition(a)
	if meta := d.Properties["_meta"]; meta != nil {
		meta.IsMeta = true
	}
	if t, ok := d.Type.(string); d.Type != nil && (!ok || t == "integer") {
		// A number that is not a whole one, as a bound of a "number" is,
		// stays out of these.
		var bounds struct {
			Minimum *int64 `json:"minimum"`
			Maximum *int64 `json:"maximum"`
		}
		if json.Unmarshal(b, &bounds) == nil {
			d.Minimum, d.Maximum = bounds.Minimum, bounds.Maximum
		}
	}
	return nil
}

// ReadMeta loads schema/meta.json.
func ReadMeta(schemaDir string) (*Meta, error) {
	metaBytes, err := os.ReadFile(filepath.Join(schemaDir, "meta.json"))
	if err != nil {
		return nil, fmt.Errorf("read meta.json: %w", err)
	}
	var meta Meta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return nil, fmt.Errorf("parse meta.json: %w", err)
	}
	return &meta, nil
}

// ReadSchema loads schema/schema.json.
func ReadSchema(schemaDir string) (*Schema, error) {
	schemaBytes, err := os.ReadFile(filepath.Join(schemaDir, "schema.json"))
	if err != nil {
		return nil, fmt.Errorf("read schema.json: %w", err)
	}
	var schema Schema
	if err := json.Unmarshal(schemaBytes, &schema); err != nil {
		return nil, fmt.Errorf("parse schema.json: %w", err)
	}
	return &schema, nil
}

// ReadMetaUnstable loads schema/meta.unstable.json when present.
// The returned boolean indicates whether the file was found.
func ReadMetaUnstable(schemaDir string) (*Meta, bool, error) {
	metaBytes, err := os.ReadFile(filepath.Join(schemaDir, "meta.unstable.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read meta.unstable.json: %w", err)
	}
	var meta Meta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return nil, true, fmt.Errorf("parse meta.unstable.json: %w", err)
	}
	return &meta, true, nil
}

// ReadSchemaUnstable loads schema/schema.unstable.json when present.
// The returned boolean indicates whether the file was found.
func ReadSchemaUnstable(schemaDir string) (*Schema, bool, error) {
	schemaBytes, err := os.ReadFile(filepath.Join(schemaDir, "schema.unstable.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read schema.unstable.json: %w", err)
	}
	var schema Schema
	if err := json.Unmarshal(schemaBytes, &schema); err != nil {
		return nil, true, fmt.Errorf("parse schema.unstable.json: %w", err)
	}
	return &schema, true, nil
}
