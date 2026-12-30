package cli

import (
	"maps"
	"slices"

	"github.com/upfluence/errors"

	"github.com/upfluence/cfg/internal/fieldspec"
)

// PassthroughArgs is the name given by a Completer to the function completing
// the words following a double dash. The Args of its CommandContext are the
// words already typed after the double dash.
const PassthroughArgs = "--"

// Completer is implemented by the configurations suggesting the values of their
// own fields in the shell completion.
//
// Completions is called once the configuration is populated with the default
// values of the command, the flags and the arguments already typed. The
// functions are indexed by any of the names of the flag, without its leading
// dashes, or by the name of the argument.
//
// The functions of the nested structs are used as well, unless the outer struct
// already completes the same field. Their names are relative to the struct
// defining them.
//
// The flags of the command are not completed if a name does not match any
// field.
type Completer interface {
	Completions() map[string]CompleteFunc
}

// configCompletions holds the functions defined by a configuration and by its
// nested structs.
type configCompletions struct {
	structs []any
	fields  []fieldspec.Field

	// fns is indexed by the pointers of structs.
	fns map[any]map[string]CompleteFunc
}

func newConfigCompletions(in any) (*configCompletions, error) {
	c, err := fieldspec.Read(in)

	if err != nil {
		return nil, errors.WithStack(err)
	}

	cc := configCompletions{
		structs: c.Structs,
		fields:  c.Fields,
		fns:     make(map[any]map[string]CompleteFunc),
	}

	for _, s := range cc.structs {
		// The embedded pointers are left nil by Read when they are empty.
		if cp, ok := fieldspec.Clone(s).(Completer); ok {
			cc.fns[s] = cp.Completions()
		}
	}

	for _, s := range cc.structs {
		for _, name := range slices.Sorted(maps.Keys(cc.fns[s])) {
			if name != PassthroughArgs && !cc.isKnown(s, name) {
				return nil, errors.Newf("completion of an unknown field %q", name)
			}
		}
	}

	return &cc, nil
}

// isKnown returns true if name is a field of s. The method of s may be the one
// of an embedded struct, in this case name is relative to the latter.
func (cc *configCompletions) isKnown(s any, name string) bool {
	for _, f := range cc.fields {
		idx := slices.IndexFunc(
			f.Owners,
			func(o fieldspec.Owner) bool { return o.Struct == s },
		)

		if idx == -1 {
			continue
		}

		for _, o := range f.Owners[idx:] {
			if _, ok := cc.fns[o.Struct][name]; ok && o.Has(name) {
				return true
			}
		}
	}

	return false
}

// field returns the function completing the field accepted by match.
func (cc *configCompletions) field(match func(fieldspec.Field) bool) CompleteFunc {
	for _, f := range cc.fields {
		if !match(f) {
			continue
		}

		for _, o := range f.Owners {
			fns := cc.fns[o.Struct]

			for _, name := range slices.Sorted(maps.Keys(fns)) {
				if o.Has(name) && fns[name] != nil {
					return fns[name]
				}
			}
		}
	}

	return nil
}

func (cc *configCompletions) passthrough() CompleteFunc {
	for _, s := range cc.structs {
		if fn := cc.fns[s][PassthroughArgs]; fn != nil {
			return fn
		}
	}

	return nil
}
