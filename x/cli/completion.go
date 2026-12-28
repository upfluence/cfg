package cli

import (
	"bytes"
	"context"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/upfluence/errors"
	"github.com/upfluence/log/record"

	"github.com/upfluence/cfg"
	"github.com/upfluence/cfg/internal/fieldspec"
)

// completionTimeout is the maximum duration of a CompleteFunc.
const completionTimeout = 3 * time.Second

// Candidate is a value suggested by the completion.
type Candidate struct {
	Value       string
	Description string
}

// Completion is the set of values suggested for a word.
type Completion struct {
	Candidates []Candidate

	// Files suggests the files on top of the candidates.
	Files bool

	// Dirs suggests the directories on top of the candidates.
	Dirs bool

	// NoSpace prevents the shell from adding a space after the value.
	NoSpace bool
}

func (c Completion) filter(prefix string) Completion {
	c.Candidates = slices.DeleteFunc(
		slices.Clone(c.Candidates),
		func(cd Candidate) bool { return !strings.HasPrefix(cd.Value, prefix) },
	)

	return c
}

// CompleteFunc suggests the values of an argument or of a flag.
//
// The configurator of the CommandContext gives access to the arguments and to
// the flags already typed, it ignores the missing required fields. Nothing can
// be read from Stdin, and what is written to Stdout, Stderr or the logger is
// not displayed by the shell.
//
// The candidates which do not start with prefix are ignored, prefix is only
// given to reduce the amount of data to fetch. No value is suggested if an
// error is returned or if the context expires.
type CompleteFunc func(ctx context.Context, cctx CommandContext, prefix string) (Completion, error)

// CompleteValues suggests a fixed set of values.
func CompleteValues(values ...string) CompleteFunc {
	return func(context.Context, CommandContext, string) (Completion, error) {
		return Completion{Candidates: valueCandidates(values)}, nil
	}
}

// CompleteList suggests the values of a comma separated list, the ones already
// in the list are not suggested again.
func CompleteList(values ...string) CompleteFunc {
	return func(_ context.Context, _ CommandContext, prefix string) (Completion, error) {
		return completeList(values, prefix), nil
	}
}

func completeList(values []string, prefix string) Completion {
	var (
		res Completion

		// head includes the last comma.
		head = prefix[:strings.LastIndex(prefix, ",")+1]
		used = strings.Split(head, ",")
	)

	for _, v := range values {
		if !slices.Contains(used, v) {
			res.Candidates = append(res.Candidates, Candidate{Value: head + v})
		}
	}

	// Another value may follow, unless this is the last one.
	res.NoSpace = len(res.Candidates) > 1

	return res
}

func valueCandidates(vs []string) []Candidate {
	res := make([]Candidate, len(vs))

	for i, v := range vs {
		res[i] = Candidate{Value: v}
	}

	return res
}

func (fn CompleteFunc) call(ctx context.Context, cctx CommandContext, prefix string) (Completion, error) {
	type result struct {
		c   Completion
		err error
	}

	ctx, cancel := context.WithTimeout(ctx, completionTimeout)

	defer cancel()

	// The shell is blocked until the completion returns, the timeout has to be
	// enforced even if fn does not honor its context.
	resc := make(chan result, 1)

	go func() {
		c, err := fn(ctx, cctx, prefix)

		resc <- result{c: c, err: err}
	}()

	select {
	case <-ctx.Done():
		return Completion{}, errors.Wrap(ctx.Err(), "completion function")
	case res := <-resc:
		return res.c, errors.Wrap(res.err, "completion function")
	}
}

// wordCompleter completes a word of a command line.
type wordCompleter struct {
	// cmd reads the argument following the ones already typed.
	cmd  Command
	cctx CommandContext
}

// complete suggests the values of word, given the words preceding it. When
// word is of the form --flag=value, the suggestions only cover the value and
// the first returned value is the "--flag=" part.
//
// The commands are never executed, only their introspection methods and their
// CompleteFunc are called.
func (a *App) complete(ctx context.Context, words []string, word string) (string, Completion, error) {
	var (
		pa     = parseArgs(words)
		isFlag = !pa.nested && strings.HasPrefix(word, "-")
		flags  = pa.flags

		pendingFlag string
	)

	if pa.isFlag && !isFlag {
		pendingFlag = flags[len(flags)-1]
		flags = flags[:len(flags)-1]
	}

	c, ok := newWordCompleter(a.cmd, a.completionContext(pa.cmds, flags))

	if !ok {
		return "", Completion{}, nil
	}

	if isFlag {
		if name, value, ok := strings.Cut(word, "="); ok {
			cpl, err := c.completeFlagValue(ctx, name, value)

			return name + "=", cpl.filter(value), err
		}

		cpl, err := c.completeFlagName(strings.HasPrefix(word, "--no"))

		return "", cpl.filter(word), err
	}

	if pendingFlag != "" {
		cpl, err := c.completeFlagValue(ctx, pendingFlag, word)

		return "", cpl.filter(word), err
	}

	cpl, err := c.completeArgument(ctx, word)

	return "", cpl.filter(word), err
}

func (a *App) completionContext(cmds, flags []string) CommandContext {
	cctx := a.buildCommandContext(cmds, flags)

	cctx.Configurator = cctx.Configurator.WithOptions(cfg.IgnoreRequired)
	cctx.Stdin = strings.NewReader("")

	// Stdout is read by the completion script, whereas Stderr is discarded by
	// it. It is only displayed when the request is executed by hand.
	cctx.Stdout = a.stderr
	cctx.Logger = newLogger(a.stderr, a.stderr, record.Notice)

	return cctx
}

// newWordCompleter consumes the arguments of cctx, the same way as the Run methods
// of the commands. It returns false if one of them is not expected.
func newWordCompleter(cmd Command, cctx CommandContext) (*wordCompleter, bool) {
	for {
		switch tcmd := cmd.(type) {
		case *baseCommand:
			// The baseCommand has to be kept when it wraps the command reading
			// the next argument, it holds its own flags.
			if len(cctx.Args) == 0 || isLeaf(tcmd.Command) {
				return &wordCompleter{cmd: cmd, cctx: cctx}, true
			}

			cmd = tcmd.Command
		case SubCommand:
			if len(cctx.Args) == 0 {
				return &wordCompleter{cmd: cmd, cctx: cctx}, true
			}

			next, ok := tcmd.Commands[cctx.Args[0]]

			if !ok {
				return nil, false
			}

			cmd = next
			cctx = cctx.consumeArg(tcmd.Variable, tcmd.definition(cctx.Definitions))
		case ArgumentCommand:
			if len(cctx.Args) == 0 {
				return &wordCompleter{cmd: cmd, cctx: cctx}, true
			}

			cmd = tcmd.Command
			cctx = cctx.consumeArg(tcmd.Variable, tcmd.definition())
		default:
			return &wordCompleter{cmd: cmd, cctx: cctx}, true
		}
	}
}

func isLeaf(cmd Command) bool {
	switch cmd.(type) {
	case SubCommand, ArgumentCommand:
		return false
	}

	return true
}

func (c *wordCompleter) completeArgument(ctx context.Context, prefix string) (Completion, error) {
	cmd := c.cmd

	if bcmd, ok := cmd.(*baseCommand); ok {
		cmd = bcmd.Command
	}

	switch tcmd := cmd.(type) {
	case SubCommand:
		return completeSubCommand(tcmd), nil
	case ArgumentCommand:
		if tcmd.Complete != nil {
			return tcmd.Complete.call(ctx, c.cctx, prefix)
		}

		return c.completeValue(
			ctx,
			prefix,
			func(f fieldspec.Field) bool {
				return slices.Contains(f.Args, tcmd.Variable)
			},
		)
	case *helpCommand, *versionCommand:
		return Completion{}, nil
	}

	return c.completePassthrough(ctx, prefix)
}

// completePassthrough suggests the words following a double dash. They are
// usually given to another command, the files are suggested by default as they
// are not described by the configuration.
func (c *wordCompleter) completePassthrough(ctx context.Context, prefix string) (Completion, error) {
	idx := slices.Index(c.cctx.Args, PassthroughArgs)

	if idx == -1 {
		return Completion{}, nil
	}

	cfgs, err := commandConfigs(c.cmd)

	if err != nil {
		return Completion{}, err
	}

	fn, err := c.findFunc(ctx, cfgs, (*configCompletions).passthrough)

	if err != nil {
		return Completion{}, err
	}

	if fn == nil {
		return Completion{Files: true}, nil
	}

	cctx := c.cctx
	cctx.Args = cctx.Args[idx+1:]

	return fn.call(ctx, cctx, prefix)
}

func completeSubCommand(cmd SubCommand) Completion {
	var c Completion

	for name, sub := range cmd.Commands {
		if name == "" {
			continue
		}

		c.Candidates = append(
			c.Candidates,
			Candidate{Value: name, Description: shortHelp(sub)},
		)
	}

	sort.Slice(
		c.Candidates,
		func(i, j int) bool {
			return c.Candidates[i].Value < c.Candidates[j].Value
		},
	)

	return c
}

// shortHelp returns the description of cmd, or an empty string if there is
// none or if it can not be written: a command with a broken help can still be
// completed.
func shortHelp(cmd Command) string {
	var b bytes.Buffer

	_, err := cmd.WriteHelp(&b, IntrospectionOptions{Short: true})

	// The commands without any short help write their usage instead, which
	// does not describe anything.
	if err != nil || strings.HasPrefix(b.String(), "usage: ") {
		return ""
	}

	return b.String()
}

func (c *wordCompleter) completeFlagName(negated bool) (Completion, error) {
	var (
		res Completion

		seen = make(map[string]struct{})
	)

	cfgs, err := commandConfigs(c.cmd)

	if err != nil {
		return res, err
	}

	fs, err := configFields(cfgs)

	if err != nil {
		return res, err
	}

	for _, f := range fs {
		for _, name := range f.FlagNames() {
			// The same flag may be defined by the synopsis and by the help.
			if _, ok := seen[name]; ok {
				continue
			}

			seen[name] = struct{}{}

			res.Candidates = append(
				res.Candidates,
				Candidate{Value: name, Description: f.Help},
			)

			long, ok := strings.CutPrefix(name, "--")

			if ok && negated && f.Type == "bool" {
				res.Candidates = append(
					res.Candidates,
					Candidate{Value: "--no-" + long, Description: f.Help},
				)
			}
		}
	}

	return res, nil
}

func (c *wordCompleter) completeFlagValue(ctx context.Context, name, prefix string) (Completion, error) {
	key := strings.TrimPrefix(strings.TrimPrefix(name, "-"), "-")

	// The provider ignores the value of the negated flags.
	if strings.HasPrefix(key, "no-") {
		return Completion{}, nil
	}

	return c.completeValue(
		ctx,
		prefix,
		func(f fieldspec.Field) bool { return slices.Contains(f.Flags, key) },
	)
}

// completeValue suggests the values of the field accepted by match.
func (c *wordCompleter) completeValue(ctx context.Context, prefix string, match func(fieldspec.Field) bool) (Completion, error) {
	cfgs, err := commandConfigs(c.cmd)

	if err != nil {
		return Completion{}, err
	}

	fn, err := c.findFunc(
		ctx,
		cfgs,
		func(cc *configCompletions) CompleteFunc { return cc.field(match) },
	)

	if err != nil {
		return Completion{}, err
	}

	if fn != nil {
		return fn.call(ctx, c.cctx, prefix)
	}

	fs, err := configFields(cfgs)

	if err != nil {
		return Completion{}, err
	}

	idx := slices.IndexFunc(fs, match)

	if idx == -1 {
		return Completion{}, nil
	}

	return fieldCompletion(fs[idx], prefix), nil
}

// findFunc returns the first function found in the configurations, nil if there
// is none. The configurations are populated beforehand for the function to use
// the default values of the command and the input already typed.
func (c *wordCompleter) findFunc(ctx context.Context, cfgs []any, find func(*configCompletions) CompleteFunc) (CompleteFunc, error) {
	for _, cfg := range cfgs {
		cfg = fieldspec.Clone(cfg)

		// An invalid input only matters to the functions, it must not prevent
		// the other fields from being completed.
		populateErr := c.cctx.Configurator.Populate(ctx, cfg)
		cc, err := newConfigCompletions(cfg)

		if err != nil {
			return nil, err
		}

		if fn := find(cc); fn != nil {
			return fn, errors.Wrap(populateErr, "populate config")
		}
	}

	return nil, nil
}

func fieldCompletion(f fieldspec.Field, prefix string) Completion {
	switch f.Complete {
	case "file":
		return Completion{Files: true}
	case "dir":
		return Completion{Dirs: true}
	}

	if f.IsList {
		return completeList(f.Values, prefix)
	}

	if len(f.Values) > 0 {
		return Completion{Candidates: valueCandidates(f.Values)}
	}

	if f.Type == "bool" {
		return Completion{
			Candidates: valueCandidates([]string{"true", "false"}),
		}
	}

	return Completion{}
}

func configFields(cfgs []any) ([]fieldspec.Field, error) {
	var res []fieldspec.Field

	for _, cfg := range cfgs {
		cc, err := newConfigCompletions(cfg)

		if err != nil {
			return nil, err
		}

		res = append(res, cc.fields...)
	}

	return res, nil
}

// commandConfigs returns the configurations read by cmd, or by the command
// found once its arguments are given.
func commandConfigs(cmd Command) ([]any, error) {
	var cfgs []any

	for {
		switch tcmd := cmd.(type) {
		case *baseCommand:
			cfgs = []any{&baseConfig{}}
			cmd = tcmd.Command

			continue
		case ArgumentCommand:
			cmd = tcmd.Command

			continue
		case SubCommand:
			return []any{&helpConfig{}}, nil
		}

		break
	}

	opts := IntrospectionOptions{
		collect: func(defs []CommandDefinition) {
			for _, def := range defs {
				cfgs = append(cfgs, def.Configs...)
			}
		},
	}

	// Both are needed, a command may only define its flags in one of them.
	if _, err := cmd.WriteSynopsis(io.Discard, opts); err != nil {
		return nil, errors.Wrap(err, "synopsis")
	}

	if _, err := cmd.WriteHelp(io.Discard, opts); err != nil {
		return nil, errors.Wrap(err, "help")
	}

	return cfgs, nil
}
