package cfg

import (
	"context"
	"os"
	"reflect"
	"sort"
	"strconv"

	"github.com/upfluence/errors"

	"github.com/upfluence/cfg/internal/help"
	"github.com/upfluence/cfg/internal/reflectutil"
	"github.com/upfluence/cfg/internal/setter"
	"github.com/upfluence/cfg/internal/walker"
	"github.com/upfluence/cfg/provider"
	dflt "github.com/upfluence/cfg/provider/default"
	"github.com/upfluence/cfg/provider/env"
	"github.com/upfluence/cfg/provider/flags"
)

type Configurator interface {
	Populate(context.Context, interface{}) error

	WithOptions(...Option) Configurator

	Prefixed(string, map[string]string) Configurator
}

type Option func(*configurator)

func IgnoreMissingTag(c *configurator) { c.ignoreMissingTag = true }

func HonorRequired(c *configurator) { c.honorRequired = true }

// IgnoreRequired reverts HonorRequired.
func IgnoreRequired(c *configurator) { c.honorRequired = false }

func WithProviders(ps ...provider.Provider) Option {
	return func(c *configurator) { c.providers = append(c.providers, ps...) }
}

var AppendProviders = WithProviders

func OverrideProviders(ps ...provider.Provider) Option {
	return func(c *configurator) { c.providers = ps }
}

type configurator struct {
	providers        []provider.Provider
	factory          setter.Factory
	ignoreMissingTag bool
	honorRequired    bool
}

func NewDefaultConfigurator(providers ...provider.Provider) Configurator {
	cfg := newConfigurator(
		[]Option{
			HonorRequired,
			WithProviders(
				append(
					append([]provider.Provider{dflt.Provider{}}, providers...),
					env.NewDefaultProvider(),
					flags.NewDefaultProvider(),
				)...,
			),
		},
	)

	return &helpConfigurator{
		configurator: cfg,
		hw:           &help.Writer{Providers: cfg.providers, Factory: cfg.factory},
		stderr:       os.Stderr,
	}
}

func NewConfigurator(providers ...provider.Provider) Configurator {
	return NewConfiguratorWithOptions(WithProviders(providers...))
}

func NewConfiguratorWithOptions(opts ...Option) Configurator {
	return newConfigurator(opts)
}

func newConfigurator(opts []Option) *configurator {
	var c = configurator{factory: setter.DefaultFactory}

	for _, opt := range opts {
		opt(&c)
	}

	return &c
}

func (c *configurator) withOptions(opts []Option) *configurator {
	dup := *c

	dup.providers = append([]provider.Provider(nil), c.providers...)

	for _, opt := range opts {
		opt(&dup)
	}

	return &dup
}

func (c *configurator) WithOptions(opts ...Option) Configurator {
	return c.withOptions(opts)
}

func (c *configurator) Prefixed(prefix string, overrides map[string]string) Configurator {
	return &prefixedConfigurator{
		inner:    c,
		ancestor: buildPrefixField(prefix, overrides, nil),
	}
}

func (c *configurator) Populate(ctx context.Context, in interface{}) error {
	return walker.Walk(
		in,
		func(f *walker.Field) error { return c.walkFunc(ctx, f) },
	)
}

func (c *configurator) walkFunc(ctx context.Context, f *walker.Field) error {
	s := c.factory.Build(f.Field.Type)

	if s == nil {
		if reflectutil.SubKeyMapElem(f.Field.Type) != nil {
			return c.populateMapField(ctx, f)
		}

		if reflectutil.SubKeySliceElem(f.Field.Type) != nil {
			return c.populateSliceField(ctx, f)
		}

		return nil
	}

	var set bool

	for _, p := range c.providers {
		var (
			v   string
			ok  bool
			k   string
			err error

			fqp           = provider.WrapFullyQualifiedProvider(p)
			ignoreMissing = c.ignoreMissingTag
		)

		for _, k = range walker.BuildFieldKeys(fqp, f, ignoreMissing) {
			v, ok, err = p.Provide(ctx, k)

			if err != nil {
				return errors.WithStack(
					&ProvidingError{
						Err:      err,
						Key:      k,
						Field:    f.Field,
						Provider: p,
					},
				)
			}

			if ok {
				break
			}
		}

		if !ok {
			continue
		}

		set = true

		if err := s.Set(
			v,
			reflectutil.IndirectedValue(f.Value).FieldByName(f.Field.Name),
		); err != nil {
			return errors.WithStack(
				&SettingError{
					Err:      err,
					Key:      k,
					Value:    v,
					Field:    f.Field,
					Provider: p,
				},
			)
		}
	}

	if !set && c.honorRequired && isRequired(f.Field) {
		return &RequiredError{Field: f.Field}
	}

	if setter.IsUnmarshaler(f.Field.Type) {
		return walker.SkipStruct
	}

	return nil
}

func (c *configurator) collectSubKeys(ctx context.Context, f *walker.Field) ([]string, error) {
	seen := make(map[string]struct{})

	var keys []string

	for _, p := range c.providers {
		fqp := provider.WrapFullyQualifiedProvider(p)

		for _, prefix := range walker.BuildFieldKeys(fqp, f, c.ignoreMissingTag) {
			sks, err := fqp.SubKeys(ctx, prefix)

			if err != nil {
				return nil, errors.WithStack(
					&ProvidingError{
						Err:      err,
						Key:      prefix,
						Field:    f.Field,
						Provider: p,
					},
				)
			}

			for _, k := range sks {
				if _, dup := seen[k]; dup {
					continue
				}

				seen[k] = struct{}{}
				keys = append(keys, k)
			}
		}
	}

	return keys, nil
}

func (c *configurator) populateMapField(ctx context.Context, f *walker.Field) error {
	ft := reflectutil.IndirectedType(f.Field.Type)
	elemIsPtr := ft.Elem().Kind() == reflect.Ptr
	structType := reflectutil.SubKeyMapElem(f.Field.Type)

	keys, err := c.collectSubKeys(ctx, f)

	if err != nil {
		return err
	}

	if len(keys) == 0 {
		return walker.SkipStruct
	}

	fv := reflectutil.IndirectedValue(f.Value).FieldByName(f.Field.Name)
	mapVal := reflect.MakeMap(ft)

	for _, subKey := range keys {
		elem := reflect.New(structType)

		prefixed := &walker.SubKeyPrefixed{
			Ancestor: f,
			SubKey:   subKey,
			Value:    elem.Interface(),
		}

		if err := c.Populate(ctx, prefixed); err != nil {
			return err
		}

		if reflectutil.IsZero(elem.Elem()) {
			continue
		}

		if elemIsPtr {
			mapVal.SetMapIndex(reflect.ValueOf(subKey), elem)
		} else {
			mapVal.SetMapIndex(reflect.ValueOf(subKey), elem.Elem())
		}
	}

	if mapVal.Len() > 0 {
		fv.Set(mapVal)
	}

	return walker.SkipStruct
}

func (c *configurator) populateSliceField(ctx context.Context, f *walker.Field) error {
	ft := reflectutil.IndirectedType(f.Field.Type)
	elemIsPtr := ft.Elem().Kind() == reflect.Ptr
	structType := reflectutil.SubKeySliceElem(f.Field.Type)

	keys, err := c.collectSubKeys(ctx, f)

	if err != nil {
		return err
	}

	type indexedKey struct {
		index int
		key   string
	}

	var indices []indexedKey

	for _, k := range keys {
		idx, err := strconv.Atoi(k)

		if err != nil {
			continue
		}

		indices = append(indices, indexedKey{index: idx, key: k})
	}

	if len(indices) == 0 {
		return walker.SkipStruct
	}

	sort.Slice(indices, func(i, j int) bool {
		return indices[i].index < indices[j].index
	})

	fv := reflectutil.IndirectedValue(f.Value).FieldByName(f.Field.Name)
	sliceVal := reflect.MakeSlice(ft, len(indices), len(indices))

	for i, ik := range indices {
		elem := reflect.New(structType)

		prefixed := &walker.SubKeyPrefixed{
			Ancestor: f,
			SubKey:   ik.key,
			Value:    elem.Interface(),
		}

		if err := c.Populate(ctx, prefixed); err != nil {
			return err
		}

		if elemIsPtr {
			sliceVal.Index(i).Set(elem)
		} else {
			sliceVal.Index(i).Set(elem.Elem())
		}
	}

	fv.Set(sliceVal)

	return walker.SkipStruct
}

func isRequired(f reflect.StructField) bool {
	v, ok := f.Tag.Lookup("required")

	if !ok {
		return false
	}

	b, err := setter.ParseBool(v)

	return err == nil && b
}
