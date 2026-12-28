package emit

import (
	"fmt"
	"strings"

	"github.com/gfx-labs/go-acp/internal/acpgen/ir"
	"github.com/gfx-labs/go-acp/internal/acpgen/load"
	"github.com/gfx-labs/go-acp/internal/acpgen/util"
)

// The union codec is written for encoding/json/v2. Upstream wrote it for v1:
// it decoded every union into a map of raw members to find the variant, and
// encoded a variant by marshalling it, unmarshalling the bytes into a
// map[string]any, setting the discriminator and marshalling the map.
// internal/acpgen/README.md says what that changed on the wire.

const (
	jsonPkg     = "encoding/json/v2"
	jsontextPkg = "encoding/json/jsontext"
)

// useJSONv2 names the v2 package json in f. Jennifer would otherwise alias it
// from the last element of its path.
func useJSONv2(f *File) {
	f.ImportName(jsonPkg, "json")
	f.ImportName(jsontextPkg, "jsontext")
}

// variantInfo is one variant of a union as emitUnion sees it.
type variantInfo struct {
	fieldName         string
	typeName          string
	required          []string
	isObject          bool
	isArray           bool
	arrayItemRequired []string
	discValue         string
	constPairs        [][2]string
	isNull            bool
	description       string
	// anyDisc is set when the variant has the discriminator and takes any
	// value of it.
	anyDisc bool
	// raw is set when the variant holds any JSON.
	raw bool
}

// emitUnionUnmarshal emits UnmarshalJSONFrom. A variant that fits the value
// is tried, and the next one when the value does not decode into it. In order,
// the variants tried are: a null variant for null, the one the discriminator
// names, those whose required members are all present, and the array variants
// whose items all have their required members. Only when there was none of
// these is the value given to each variant in turn.
//
// A value with a discriminator is never read as a variant that has another
// one. A variant that takes any discriminator, such as the "other" variants of
// v2, is for values that no other variant names.
func emitUnionUnmarshal(f *File, name, discKey string, variants []variantInfo) {
	hasDisc := false
	if discKey != "" {
		for _, vi := range variants {
			hasDisc = hasDisc || vi.discValue != ""
		}
	}
	// cond adds to a condition what the discriminator has to be.
	cond := func(vi variantInfo, c *Statement) *Statement {
		var extra Code
		switch {
		case !hasDisc:
		case vi.discValue != "":
			extra = ID("disc").Dot("Value").Op("==").Lit("")
		case vi.anyDisc:
			extra = Op("!").Id("named")
		}
		switch {
		case extra == nil:
			return c
		case c == nil:
			return Add(extra)
		}
		return c.Op("&&").Add(extra)
	}
	try := func(vi variantInfo) *Statement {
		return ID("t").Dot("fits").Call(Lit(vi.fieldName), ID("decodeVariant").Call(ID("b"), Op("&").Id("u").Dot(vi.fieldName), ID("opts")))
	}
	tryIf := func(vi variantInfo, c *Statement) Code {
		if c = cond(vi, c); c == nil {
			return If(try(vi)).Block(Return(Nil()))
		}
		return If(c.Op("&&").Add(try(vi))).Block(Return(Nil()))
	}

	f.Func().Params(ID("u").Op("*").Id(name)).Id("UnmarshalJSONFrom").Params(ID("dec").Op("*").Qual(jsontextPkg, "Decoder")).Error().BlockFunc(func(g *Group) {
		g.List(ID("b"), ID("err")).Op(":=").Id("dec").Dot("ReadValue").Call()
		g.If(ID("err").Op("!=").Nil()).Block(Return(ID("err")))
		// The caller's options, such as RejectUnknownMembers, apply to the variant.
		g.Id("opts").Op(":=").Id("dec").Dot("Options").Call()

		// Every Go type takes a null, as its zero value.
		takesNull := false
		for _, vi := range variants {
			takesNull = takesNull || vi.isNull || vi.raw
		}
		if !takesNull {
			g.If(ID("b").Dot("Kind").Call().Op("==").LitRune('n')).Block(
				Return(Qual("errors", "New").Call(Lit(name + ": null is no variant"))),
			)
		}
		for _, vi := range variants {
			if vi.isNull {
				g.If(ID("b").Dot("Kind").Call().Op("==").LitRune('n')).Block(
					ID("u").Dot(vi.fieldName).Op("=").New(ID(vi.typeName)),
					Return(Nil()),
				)
				break
			}
		}
		g.Id("t").Op(":=").Id("variants").Values(ID("union").Op(":").Lit(name))

		if hasDisc {
			// A discriminator that is absent or not a string names no
			// variant.
			g.Var().Id("disc").Struct(ID("Value").String().Tag(map[string]string{"json": discKey}))
			g.Id("_").Op("=").Qual(jsonPkg, "Unmarshal").Call(ID("b"), Op("&").Id("disc"))
			anyDisc := false
			for _, vi := range variants {
				anyDisc = anyDisc || vi.anyDisc
			}
			if anyDisc {
				g.Id("named").Op(":=").True()
			}
			g.Switch(ID("disc").Dot("Value")).BlockFunc(func(sw *Group) {
				for _, vi := range variants {
					if vi.discValue != "" {
						sw.Case(Lit(vi.discValue)).Block(If(try(vi)).Block(Return(Nil())))
					}
				}
				if anyDisc {
					sw.Default().Block(ID("named").Op("=").False())
				}
			})
		}

		needNames := false
		for _, vi := range variants {
			needNames = needNames || (vi.isObject && len(vi.required) > 0)
		}
		if needNames {
			g.If(List(ID("names"), ID("ok")).Op(":=").Id("objectMembers").Call(ID("b")), ID("ok")).BlockFunc(func(obj *Group) {
				for _, vi := range variants {
					if !vi.isObject || len(vi.required) == 0 {
						continue
					}
					c := ID("names").Dot("has").Call(Lit(vi.required[0]))
					for _, rk := range vi.required[1:] {
						c = c.Op("&&").Id("names").Dot("has").Call(Lit(rk))
					}
					obj.Add(tryIf(vi, c))
				}
			})
		}

		needItems := false
		for _, vi := range variants {
			needItems = needItems || (vi.isArray && len(vi.arrayItemRequired) > 0)
		}
		if needItems {
			g.If(List(ID("items"), ID("ok")).Op(":=").Id("arrayItemMembers").Call(ID("b")), ID("ok")).BlockFunc(func(arr *Group) {
				for _, vi := range variants {
					if !vi.isArray || len(vi.arrayItemRequired) == 0 {
						continue
					}
					args := []Code{}
					for _, rk := range vi.arrayItemRequired {
						args = append(args, Lit(rk))
					}
					arr.Add(tryIf(vi, ID("items").Dot("allHave").Call(args...)))
				}
			})
		}

		g.If(ID("t").Dot("err").Op("!=").Nil()).Block(Return(ID("t").Dot("err")))
		for _, vi := range variants {
			g.Add(tryIf(vi, nil))
		}
		g.Return(ID("t").Dot("failed").Call())
	})
	f.Line()
}

// emitUnionMarshal emits MarshalJSONTo and sets the variant's const members.
// Variants are encoded with the encoder's own options, so the connection's
// choice not to escape <, > and & holds inside them too.
func emitUnionMarshal(f *File, name string, variants []variantInfo) {
	f.Func().Params(ID("u").Id(name)).Id("MarshalJSONTo").Params(ID("enc").Op("*").Qual(jsontextPkg, "Encoder")).Error().BlockFunc(func(g *Group) {
		for _, vi := range variants {
			g.If(ID("u").Dot(vi.fieldName).Op("!=").Nil()).BlockFunc(func(gg *Group) {
				switch {
				case vi.isNull:
					gg.Return(ID("enc").Dot("WriteToken").Call(Qual(jsontextPkg, "Null")))
				case !vi.isObject:
					gg.Return(Qual(jsonPkg, "MarshalEncode").Call(ID("enc"), ID("u").Dot(vi.fieldName)))
				default:
					gg.Id("v").Op(":=").Op("*").Id("u").Dot(vi.fieldName)
					for _, kv := range vi.constPairs {
						gg.Id("v").Dot(util.ToExportedField(kv[0])).Op("=").Lit(kv[1])
					}
					gg.Return(Qual(jsonPkg, "MarshalEncode").Call(ID("enc"), Op("&").Id("v")))
				}
			})
		}
		g.Return(Qual("errors", "New").Call(Lit(name + ": no variant is set")))
	})
}

// omitOption returns the tag option that leaves an optional field of type t
// out of the output when it is not set: a false, a zero number, an empty
// string, a nil pointer, interface, slice or map. An empty slice or map that
// is not nil is a value of its own and is written: an empty list clears what
// the receiver has. A struct takes no option and is always written.
func omitOption(schema *load.Schema, t Code) string {
	const zero, never = ",omitzero", ""
	src := fmt.Sprintf("%#v", t)
	switch {
	case strings.HasPrefix(src, "*"), strings.HasPrefix(src, "[]"), strings.HasPrefix(src, "map["):
		return zero
	}
	switch src {
	case "string", "int64", "float64", "bool", "jsontext.Value", "Meta":
		return zero
	}
	def := schema.Defs[src]
	switch {
	case def == nil:
		// A struct generated for an inline object.
		return never
	case len(def.Enum) > 0, isStringConstUnion(def), isOpenStringEnum(def):
		return zero
	case len(def.AnyOf) > 0, len(def.OneOf) > 0:
		return never
	}
	switch ir.PrimaryType(def) {
	case "string", "integer", "number", "boolean", "array":
		return zero
	case "object":
		return never
	}
	// Emitted as "type X any".
	return zero
}

// defaultCodec is one property with a schema default.
type defaultCodec struct {
	fieldName   string
	propName    string
	defaultJSON string
	// nilable: the field is a slice or a map and the default is an array or
	// an object.
	nilable bool
}

// emitDefaultsCodec emits MarshalJSONTo for a struct with schema defaults. It
// writes the default for a nil slice or map. emitDecode takes care of reading.
func emitDefaultsCodec(f *File, name string, defaults []defaultCodec) {
	if len(defaults) > 0 {
		f.Func().Params(ID("v").Id(name)).Id("MarshalJSONTo").Params(ID("enc").Op("*").Qual(jsontextPkg, "Encoder")).Error().BlockFunc(func(g *Group) {
			g.Type().Id("Alias").Id(name)
			g.Id("a").Op(":=").Id("Alias").Call(ID("v"))
			for _, d := range defaults {
				if d.nilable {
					g.If(ID("a").Dot(d.fieldName).Op("==").Nil()).Block(
						If(List(ID("err")).Op(":=").Qual(jsonPkg, "Unmarshal").Call(Index().Byte().Parens(Lit(d.defaultJSON)), Op("&").Id("a").Dot(d.fieldName)), ID("err").Op("!=").Nil()).Block(Return(ID("err"))),
					)
				}
			}
			g.Return(Qual(jsonPkg, "MarshalEncode").Call(ID("enc"), Op("&").Id("a")))
		})
		f.Line()
	}
}
