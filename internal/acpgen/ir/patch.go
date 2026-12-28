// Adapted from cmd/generate/internal/ir/patch.go in
// github.com/coder/acp-go-sdk (Apache-2.0).

package ir

import (
	"regexp"
	"slices"

	"github.com/gfx-labs/go-acp/internal/acpgen/load"
)

// A patch field is an optional property of an update for which absent, null
// and a value mean three things: leave the stored value, clear it, replace
// it. The schema says so only in its descriptions, which these patterns read.
var (
	// patchedObject matches an object whose optional properties are all
	// patch fields, as SubagentUpdate says: "Omitted patch fields keep their
	// previous values", or as v2's ToolCallUpdate does: "Other fields have
	// patch semantics".
	patchedObject = regexp.MustCompile(`(?i)omitted patch fields|other fields have\s+patch semantics`)
	// patchSemantics matches the sentence of an object description that
	// names its patch fields: "`summary`, `error`, and `_meta` have patch
	// semantics".
	patchSemantics = regexp.MustCompile(`(?i)[^.]*\bhave\s+patch\s+semantics`)
	backticked     = regexp.MustCompile("`([^`]+)`")
	// patchProperty matches a property that says it is a patch field:
	// "Omitted leaves the last reported value unchanged. `null` clears it.",
	// "Set to null to clear."
	patchProperty = regexp.MustCompile("(?i)omi(?:tted|tting|ssion)[^.]*\\bunchanged\\b|\\bnull`? (?:clears|removes|resets)\\b|set to `?null`? to clear")
	// nullUnchanged matches a property for which null means what absent
	// means: "Omitted and `null` are equivalent and leave the stored anchor
	// unchanged.", "Omitting it or sending `null` both mean that the
	// existing name is left unchanged." A pointer represents it.
	nullUnchanged = regexp.MustCompile("(?i)omitted and `?null`? are\\s+equivalent|omitting it or sending `?null`? both")
)

// PatchFields returns the patch fields of schema, keyed by the property's
// definition, so that a union variant built from the same definition shares
// them. A property for which null means absent is not one: ACP's
// ToolCallUpdate, for one, says only that it carries the changed fields.
func PatchFields(schema *load.Schema) map[*load.Definition]bool {
	patch := map[*load.Definition]bool{}
	seen := map[*load.Definition]bool{}
	var walk func(def *load.Definition)
	walk = func(def *load.Definition) {
		if def == nil || seen[def] {
			return
		}
		seen[def] = true
		markPatchFields(def, patch)
		for _, p := range def.Properties {
			walk(p)
		}
		walk(def.Items)
		walk(def.AdditionalProperties)
		for _, list := range [][]*load.Definition{def.AnyOf, def.OneOf, def.AllOf} {
			for _, d := range list {
				walk(d)
			}
		}
	}
	for _, def := range schema.Defs {
		walk(def)
	}
	return patch
}

func markPatchFields(def *load.Definition, patch map[*load.Definition]bool) {
	if len(def.Properties) == 0 {
		return
	}
	named := map[string]bool{}
	for _, sentence := range patchSemantics.FindAllString(def.Description, -1) {
		for _, m := range backticked.FindAllStringSubmatch(sentence, -1) {
			named[m[1]] = true
		}
	}
	all := patchedObject.MatchString(def.Description)
	for name, prop := range def.Properties {
		if prop == nil || slices.Contains(def.Required, name) || nullUnchanged.MatchString(prop.Description) {
			continue
		}
		if all || named[name] || patchProperty.MatchString(prop.Description) {
			patch[prop] = true
		}
	}
}
