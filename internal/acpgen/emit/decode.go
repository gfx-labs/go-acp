package emit

import (
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/gfx-labs/go-acp/internal/acpgen/load"
)

// emitDecode emits what a struct needs to be decoded as its schema says,
// beyond what its fields say on their own:
//
//   - UnmarshalJSONFrom, when a member is lenient or has a default that is
//     not the zero value of its field;
//   - members, the members that have to be there, for requireMembers;
//   - fields, which both decode into.
func emitDecode(f *File, typeName string, fields []validateField) {
	var shadow, values, defaults, members []Code
	for _, fl := range fields {
		if m := memberCheck(fl); m != nil {
			members = append(members, m)
		}
		if d := appliedDefault(typeName, fl); d != "" {
			defaults = append(defaults, setDefault(typeName, fl, d))
		}
		wrapper, value := lenientField(typeName, fl)
		if wrapper == nil {
			continue
		}
		shadow = append(shadow, ID(fl.goName).Add(wrapper).Tag(map[string]string{"json": fl.name}))
		values = append(values, ID(fl.goName).Op(":").Add(value))
	}
	custom := len(shadow) > 0 || len(defaults) > 0
	if !custom && len(members) == 0 {
		return
	}

	receiver := func() *Statement { return Func().Params(ID("v").Op("*").Id(typeName)) }
	f.Add(receiver().Id("fields").Params().Any().BlockFunc(func(g *Group) {
		// Plain has no methods, so decoding into it does not come back here.
		g.Type().Id("Plain").Id(typeName)
		for _, d := range defaults {
			g.Add(d)
		}
		plain := func() *Statement { return Parens(Op("*").Id("Plain")).Call(ID("v")) }
		if len(shadow) == 0 {
			g.Return(plain())
			return
		}
		// A field of the outer struct hides the one of the same name in Plain.
		g.Return(Op("&").Struct(append([]Code{Op("*").Id("Plain")}, shadow...)...).
			Values(append([]Code{ID("Plain").Op(":").Add(plain())}, values...)...))
	}))
	f.Line()
	if custom {
		f.Comment("UnmarshalJSONFrom implements json.UnmarshalerFrom.")
		f.Add(receiver().Id("UnmarshalJSONFrom").Params(ID("dec").Op("*").Qual(jsontextPkg, "Decoder")).Error().Block(
			Return(Qual(jsonPkg, "UnmarshalDecode").Call(ID("dec"), ID("v").Dot("fields").Call())),
		))
		f.Line()
	}
	if len(members) > 0 {
		list := strings.ToLower(typeName[:1]) + typeName[1:] + "Members"
		f.Var().Id(list).Op("=").Index().Id("member").Values(members...)
		f.Line()
		f.Add(receiver().Id("members").Params().Index().Id("member").Block(Return(ID(list))))
		f.Line()
	}
}

// memberCheck returns the member literal of a field, or nil when any value of
// the member will do.
func memberCheck(fl validateField) Code {
	lenient := fl.prop.DefaultOnError || fl.prop.SkipInvalidItems
	items := !lenient && holdsPlainValues(fl)
	if !fl.required && !items {
		return nil
	}
	parts := []Code{ID("name").Op(":").Lit(fl.name)}
	if !fl.required {
		parts = append(parts, ID("optional").Op(":").True())
	}
	// An optional member that is null counts as missing.
	if !fl.required || fl.prop.DefaultOnError || fl.prop.DefaultOnNull || allowsNull(fl.prop) {
		parts = append(parts, ID("null").Op(":").True())
	}
	if items {
		parts = append(parts, ID("items").Op(":").True())
	}
	return Values(parts...)
}

// holdsPlainValues reports whether a field is a list of strings, numbers or
// booleans, where Go reads a null item as the zero value.
func holdsPlainValues(fl validateField) bool {
	switch fmt.Sprintf("%#v", fl.goType) {
	case "[]string", "[]int", "[]float64", "[]bool":
		return true
	}
	return false
}

// allowsNull reports whether the schema of a property has null as a value,
// which one that takes any value does too.
func allowsNull(d *load.Definition) bool {
	if includesNull(d) || d.Const != nil {
		return d.Const == nil
	}
	alternatives := d.AnyOf
	if len(alternatives) == 0 {
		alternatives = d.OneOf
	}
	for _, alt := range alternatives {
		if alt != nil && (alt.Type == "null" || includesNull(alt)) {
			return true
		}
	}
	return d.Type == nil && d.Ref == "" && len(d.AllOf) == 0 && len(alternatives) == 0 && len(d.Enum) == 0
}

// lenientField returns the type that decodes a lenient member and the value
// it starts with, or nil for a member that is decoded as it is.
func lenientField(typeName string, fl validateField) (wrapper, value Code) {
	src := fmt.Sprintf("%#v", fl.goType)
	p := fl.prop
	keep := appliedDefault(typeName, fl) != "" && !allowsNull(p)
	if !p.DefaultOnError && !p.SkipInvalidItems && !keep {
		return nil, nil
	}
	// Any JSON fits an any. _meta is in nearly every type and is decoded as it
	// is, so one that is not an object still fails the message.
	if src == "any" || src == "interface{}" || fl.name == "_meta" {
		return nil, nil
	}
	name, elem := "lenient", src
	opts := []Code{ID("to").Op(":").Op("&").Id("v").Dot(fl.goName)}
	if p.SkipInvalidItems {
		switch {
		case strings.HasPrefix(src, "[]"):
			name, elem = "lenientList", src[2:]
		case strings.HasPrefix(src, "Patch[[]"):
			name, elem = "lenientPatchList", strings.TrimSuffix(strings.TrimPrefix(src, "Patch[[]"), "]")
		default:
			panic(fmt.Sprintf("%s.%s: items are lenient in a field of type %s", typeName, fl.name, src))
		}
		if !p.DefaultOnError {
			opts = append(opts, ID("strict").Op(":").True())
		}
	} else {
		if keep {
			opts = append(opts, ID("keepNull").Op(":").True())
		}
		if !p.DefaultOnError {
			opts = append(opts, ID("strict").Op(":").True())
		}
	}
	t := ID(name).Types(ID(elem))
	return t, t.Clone().Values(opts...)
}

// appliedDefault returns the JSON of a field's default when decoding has to
// set it, which it does not when it is what the field holds anyway.
func appliedDefault(typeName string, fl validateField) string {
	if fl.prop.Default == nil {
		return ""
	}
	b, err := json.Marshal(fl.prop.Default, json.Deterministic(true))
	if err != nil {
		panic(fmt.Sprintf("%s.%s: default: %v", typeName, fl.name, err))
	}
	if list, ok := fl.prop.Default.([]any); isZeroJSON(fl.prop.Default) && !ok {
		return ""
	} else if len(list) > 0 {
		panic(fmt.Sprintf("%s.%s: default %s is not what a nil list encodes as", typeName, fl.name, b))
	}
	return string(b)
}

// isZeroJSON reports whether a value decodes to what a zero Go value holds.
func isZeroJSON(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case bool:
		return !v
	case float64:
		return v == 0
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		for _, member := range v {
			if !isZeroJSON(member) {
				return false
			}
		}
		return true
	}
	return false
}

func setDefault(typeName string, fl validateField, defaultJSON string) Code {
	field := ID("v").Dot(fl.goName).Op("=")
	switch d := fl.prop.Default.(type) {
	case string:
		return field.Lit(d)
	case []any:
		// Empty and not nil: the member has a value.
		return field.Add(fl.goType).Values()
	}
	panic(fmt.Sprintf("%s.%s: default %s is neither a string nor a list", typeName, fl.name, defaultJSON))
}
