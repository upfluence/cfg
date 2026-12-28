// Package fieldspec lists the flags and the arguments read by a configuration
// struct.
package fieldspec

import (
	"strings"

	"github.com/upfluence/errors"

	"github.com/upfluence/cfg/internal/help"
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

// List returns the fields of in. The ones nested in maps or slices of structs
// are ignored, their keys are not known ahead of time.
func List(in any) ([]Field, error) {
	var res []Field

	err := walker.Walk(
		in,
		func(f *walker.Field) error {
			s := setter.DefaultFactory.Build(f.Field.Type)

			if s == nil {
				return nil
			}

			res = append(
				res,
				Field{
					Flags:    flagKeys(f),
					Args:     argKeys(f),
					Type:     s.String(),
					Help:     help.FieldHelp(f),
					Complete: f.Field.Tag.Get("complete"),
				},
			)

			if setter.IsUnmarshaler(f.Field.Type) {
				return walker.SkipStruct
			}

			return nil
		},
	)

	return res, errors.Wrap(err, "walk")
}
