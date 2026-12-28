// Package fieldspec lists the flags and the arguments read by a configuration
// struct.
package fieldspec

import (
	"reflect"
	"slices"
	"strings"

	"github.com/upfluence/errors"

	"github.com/upfluence/cfg/internal/help"
	"github.com/upfluence/cfg/internal/reflectutil"
	"github.com/upfluence/cfg/internal/setter"
	"github.com/upfluence/cfg/internal/walker"
	"github.com/upfluence/cfg/provider"
	"github.com/upfluence/cfg/provider/flags"
)

var (
	flagProvider = provider.WrapFullyQualifiedProvider(flags.NewProvider(nil))
	argProvider  = provider.WrapFullyQualifiedProvider(
		provider.NewStaticProvider("arg", nil, nil),
	)
)

// Field describes a field populated from the command line.
type Field struct {
	// Flags are the lowercase names of the flag, without the leading dashes.
	Flags []string

	// Args are the names of the argument.
	Args []string

	// Type is the name of the type of the field, as displayed by the help.
	Type string

	Help string

	// Complete is the value of the complete tag of the field.
	Complete string

	// Values are the only values accepted by the field, if they are known.
	Values []string

	// IsList is true when the field accepts many Values, separated by commas.
	IsList bool

	// Owners are the structs holding the field, the outermost comes first.
	Owners []Owner
}

// Owner is a struct holding a field, either directly or in a nested struct.
type Owner struct {
	// Struct is a pointer to the struct.
	Struct any

	// Flags and Args are the names of the field, relative to the struct.
	Flags []string
	Args  []string
}

// Has returns true if name is one of the names of the field.
func (o Owner) Has(name string) bool {
	return slices.Contains(o.Flags, strings.ToLower(name)) ||
		slices.Contains(o.Args, name)
}

// Config describes a configuration struct.
type Config struct {
	// Structs are the pointers to the configuration and to its nested structs,
	// the outermost comes first.
	Structs []any

	Fields []Field
}

// FlagNames returns the names of the flag, as typed on the command line.
func (f Field) FlagNames() []string {
	var (
		p   flags.Provider
		res = make([]string, len(f.Flags))
	)

	for i, k := range f.Flags {
		res[i] = p.FormatKey(k)
	}

	return res
}

func flagKeys(f *walker.Field) []string {
	ks := walker.BuildFieldKeys(flagProvider, f, false)

	// The provider only reads the lowercase flags.
	for i, k := range ks {
		ks[i] = strings.ToLower(k)
	}

	return ks
}

func argKeys(f *walker.Field) []string {
	return walker.BuildFieldKeys(argProvider, f, false)
}

// valuer is implemented by the types accepting a fixed set of values.
type valuer interface {
	CompletionValues() []string
}

// fieldValues returns the values accepted by the field, and if it accepts many
// of them.
func fieldValues(f *walker.Field) ([]string, bool) {
	fv := reflectutil.IndirectedValue(f.Value).FieldByName(f.Field.Name)

	switch {
	case fv.Kind() != reflect.Pointer:
		fv = fv.Addr()
	case fv.IsNil():
		fv = reflect.New(fv.Type().Elem())
	}

	if v, ok := fv.Interface().(valuer); ok {
		return v.CompletionValues(), false
	}

	if t := fv.Type().Elem(); t.Kind() == reflect.Slice {
		elem := reflect.New(reflectutil.IndirectedType(t.Elem()))

		if v, ok := elem.Interface().(valuer); ok {
			return v.CompletionValues(), true
		}
	}

	return nil, false
}

func fieldOwners(f *walker.Field) []Owner {
	var res []Owner

	// The ancestors added by a walker.Prefixed do not have any value.
	for cur := f; cur != nil && cur.Value.IsValid(); cur = cur.Ancestor {
		rel := relativeField(f, cur)

		res = append(
			res,
			Owner{
				// The value can not be used as is when the struct is embedded
				// through an unexported type.
				Struct: reflect.NewAt(
					cur.Value.Type().Elem(),
					cur.Value.UnsafePointer(),
				).Interface(),
				Flags: flagKeys(rel),
				Args:  argKeys(rel),
			},
		)
	}

	slices.Reverse(res)

	return res
}

// relativeField returns f without the ancestors of last.
func relativeField(f, last *walker.Field) *walker.Field {
	dup := *f
	dup.Ancestor = nil

	if f != last {
		dup.Ancestor = relativeField(f.Ancestor, last)
	}

	return &dup
}

func rootStruct(in any) any {
	for {
		p, ok := in.(walker.Prefixed)

		if !ok {
			return in
		}

		in = p.WalkValue()
	}
}

// Read describes in. The fields nested in maps or slices of structs are
// ignored, their keys are not known ahead of time.
func Read(in any) (Config, error) {
	c := Config{Structs: []any{rootStruct(in)}}

	err := walker.Walk(
		in,
		func(f *walker.Field) error {
			s := setter.DefaultFactory.Build(f.Field.Type)

			if s == nil {
				return nil
			}

			owners := fieldOwners(f)
			values, isList := fieldValues(f)

			for _, o := range owners {
				if !slices.Contains(c.Structs, o.Struct) {
					c.Structs = append(c.Structs, o.Struct)
				}
			}

			c.Fields = append(
				c.Fields,
				Field{
					Flags:    flagKeys(f),
					Args:     argKeys(f),
					Type:     s.String(),
					Help:     help.FieldHelp(f),
					Complete: f.Field.Tag.Get("complete"),
					Values:   values,
					IsList:   isList,
					Owners:   owners,
				},
			)

			if setter.IsUnmarshaler(f.Field.Type) {
				return walker.SkipStruct
			}

			return nil
		},
	)

	if err != nil {
		return Config{}, errors.Wrap(err, "walk")
	}

	return c, nil
}

type prefixed struct {
	ancestor *walker.Field
	value    any
}

func (p *prefixed) WalkAncestor() *walker.Field { return p.ancestor }
func (p *prefixed) WalkValue() any              { return p.value }

// Clone returns a shallow copy of in, it can be populated without changing the
// default values held by in, besides the ones of its nested pointers.
//
// The embedded pointers are never nil in the copy, the methods promoted from
// them can always be called.
func Clone(in any) any {
	if p, ok := in.(walker.Prefixed); ok {
		return &prefixed{
			ancestor: p.WalkAncestor(),
			value:    Clone(p.WalkValue()),
		}
	}

	v := reflect.ValueOf(in)

	if v.Kind() != reflect.Pointer || v.IsNil() {
		return in
	}

	dup := reflect.New(v.Type().Elem())
	dup.Elem().Set(v.Elem())
	initEmbedded(dup.Elem())

	return dup.Interface()
}

func initEmbedded(v reflect.Value) {
	if v.Kind() != reflect.Struct {
		return
	}

	for i := range v.NumField() {
		fv := v.Field(i)

		if !v.Type().Field(i).Anonymous {
			continue
		}

		if fv.Kind() == reflect.Pointer {
			if !fv.IsNil() || !fv.CanSet() {
				continue
			}

			fv.Set(reflect.New(fv.Type().Elem()))
			fv = fv.Elem()
		}

		initEmbedded(fv)
	}
}
