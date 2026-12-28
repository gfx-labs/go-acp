package emit

import (
	"fmt"
	"math"
	"strings"

	"github.com/gfx-labs/go-acp/internal/acpgen/ir"
	"github.com/gfx-labs/go-acp/internal/acpgen/load"
)

// validation emits the Validate methods. Every generated struct with
// properties and every union gets one, so a field of such a type can always
// be checked in turn.
type validation struct {
	schema *load.Schema
	// types holds the Go types that have a Validate method.
	types map[string]bool
	// strings holds the named string types, such as SessionId and enums.
	strings map[string]bool
}

func newValidation(schema *load.Schema) *validation {
	v := &validation{schema: schema, types: map[string]bool{}, strings: map[string]bool{}}
	// The cases follow the switch of buildTypesJen.
	for name, def := range schema.Defs {
		switch {
		case def == nil:
		case len(def.Enum) > 0, isStringConstUnion(def):
			v.strings[name] = true
		case len(def.AnyOf) > 0 && isOpenStringEnum(def):
			v.strings[name] = true
		case len(def.AnyOf) > 0, len(def.OneOf) > 0:
			v.types[name] = true
		case ir.PrimaryType(def) == "object":
			v.types[name] = true
		case ir.PrimaryType(def) == "string":
			v.strings[name] = true
		}
	}
	return v
}

// validateField is one field of a struct, as Validate checks it.
type validateField struct {
	name     string // the JSON name, used in errors
	goName   string
	prop     *load.Definition
	goType   Code
	required bool
}

// emitStruct emits Validate for the struct typeName. It checks, for each
// field: that a required named string type, such as SessionId, is not empty;
// that a required array is present; and, through their own Validate, the
// structs and unions the field holds. A plain string may be empty unless the
// schema gives it a minLength: "required" means present, and an empty file
// or terminal output is valid. Nothing inside a lenient member is checked.
func (v *validation) emitStruct(f *File, typeName string, fields []validateField) {
	v.types[typeName] = true
	f.Func().Params(ID("v").Op("*").Id(typeName)).Id("Validate").Params().Error().BlockFunc(func(g *Group) {
		for _, fl := range fields {
			v.emitField(g, fl)
		}
		g.Return(Nil())
	})
	f.Line()
}

func (v *validation) emitField(g *Group, fl validateField) {
	src := fmt.Sprintf("%#v", fl.goType)
	lenient := fl.prop != nil && (fl.prop.DefaultOnError || fl.prop.SkipInvalidItems)
	field := func() *Statement { return ID("v").Dot(fl.goName) }
	required := func() Code {
		return Return(Qual("errors", "New").Call(Lit(fl.name + " is required")))
	}
	check := func(x Code) Code {
		return If(ID("err").Op(":=").Add(x).Dot("Validate").Call(), ID("err").Op("!=").Nil()).
			Block(Return(Qual("fmt", "Errorf").Call(Lit(fl.name+": %w"), ID("err"))))
	}
	if b := boundsOf(v.schema, fl.prop); b != nil && !lenient {
		n := field()
		switch {
		case strings.HasPrefix(src, "*"):
			g.If(field().Op("!=").Nil()).Block(outOfRange(fl.name, Op("*").Add(n), b))
		case strings.HasPrefix(src, "Patch["):
			g.If(List(ID("x"), ID("ok")).Op(":=").Add(n).Dot("Value").Call(), ID("ok")).Block(outOfRange(fl.name, ID("x"), b))
		default:
			g.Add(outOfRange(fl.name, n, b))
		}
		return
	}
	switch {
	case strings.HasPrefix(src, "Patch["):
		elem := strings.TrimSuffix(strings.TrimPrefix(src, "Patch["), "]")
		if !lenient && v.types[elem] {
			g.If(List(ID("x"), ID("ok")).Op(":=").Add(field()).Dot("Value").Call(), ID("ok")).Block(check(ID("x")))
		}
	case strings.HasPrefix(src, "*"):
		if !lenient && v.types[src[1:]] {
			g.If(field().Op("!=").Nil()).Block(check(field()))
		}
	case strings.HasPrefix(src, "[]"):
		if fl.required {
			g.If(field().Op("==").Nil()).Block(required())
		}
		if !lenient && v.types[src[2:]] {
			g.For(ID("i").Op(":=").Range().Add(field())).Block(
				If(ID("err").Op(":=").Add(field()).Index(ID("i")).Dot("Validate").Call(), ID("err").Op("!=").Nil()).
					Block(Return(Qual("fmt", "Errorf").Call(Lit(fl.name+"[%d]: %w"), ID("i"), ID("err")))),
			)
		}
	case strings.HasPrefix(src, "map[string]"):
		if fl.required {
			g.If(field().Op("==").Nil()).Block(required())
		}
		if !lenient && v.types[strings.TrimPrefix(src, "map[string]")] {
			g.For(List(ID("name"), ID("x")).Op(":=").Range().Add(field())).Block(
				If(ID("err").Op(":=").Id("x").Dot("Validate").Call(), ID("err").Op("!=").Nil()).
					Block(Return(Qual("fmt", "Errorf").Call(Lit(fl.name+".%s: %w"), ID("name"), ID("err")))),
			)
		}
	case !fl.required:
	case v.strings[src]:
		g.If(field().Op("==").Lit("")).Block(required())
	case src == "string":
		if fl.prop != nil && fl.prop.MinLength != nil && *fl.prop.MinLength > 0 {
			g.If(field().Op("==").Lit("")).Block(required())
		}
	case !lenient && v.types[src]:
		g.Add(check(field()))
	}
}

// outOfRange emits the check of an integer against its range.
func outOfRange(name string, n Code, b *bounds) Code {
	text := fmt.Sprintf("%s must be from %d to %d", name, b.min, b.max)
	under, over := Add(n).Op("<").Add(b.minimum()), Add(n).Op(">").Add(b.maximum())
	cond := under.Clone().Op("||").Add(over)
	switch {
	case b.max == math.MaxInt64:
		text, cond = fmt.Sprintf("%s must be at least %d", name, b.min), under
	case b.min == math.MinInt64:
		text, cond = fmt.Sprintf("%s must be at most %d", name, b.max), over
	}
	return If(cond).Block(Return(Qual("errors", "New").Call(Lit(text))))
}

// emitUnion emits Validate for the union name: a oneOf union needs exactly
// one variant set and an anyOf union at least one, and a set variant is
// checked through its own Validate.
func (v *validation) emitUnion(f *File, name string, variants []variantInfo, exactlyOne bool) {
	v.types[name] = true
	f.Func().Params(ID("u").Op("*").Id(name)).Id("Validate").Params().Error().BlockFunc(func(g *Group) {
		g.Var().Id("count").Int()
		for _, vi := range variants {
			g.If(ID("u").Dot(vi.fieldName).Op("!=").Nil()).Block(ID("count").Op("++"))
		}
		if exactlyOne {
			g.If(ID("count").Op("!=").Lit(1)).Block(Return(Qual("errors", "New").Call(Lit(name + " must have exactly one variant set"))))
		} else {
			g.If(ID("count").Op("==").Lit(0)).Block(Return(Qual("errors", "New").Call(Lit(name + " has no variant set"))))
		}
		for _, vi := range variants {
			if v.types[vi.typeName] {
				g.If(ID("u").Dot(vi.fieldName).Op("!=").Nil()).Block(
					If(ID("err").Op(":=").Id("u").Dot(vi.fieldName).Dot("Validate").Call(), ID("err").Op("!=").Nil()).Block(Return(ID("err"))),
				)
			}
		}
		g.Return(Nil())
	})
	f.Line()
}
