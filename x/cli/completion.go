package cli

import (
	"bytes"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/upfluence/errors"

	"github.com/upfluence/cfg/internal/fieldspec"
)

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

// complete suggests the values of word, given the words preceding it. When
// word is of the form --flag=value, the suggestions only cover the value and
// the first returned value is the "--flag=" part.
//
// The commands are never executed, only their introspection methods are
// called.
func complete(root Command, words []string, word string) (string, Completion, error) {
	pa := parseArgs(words)
	cmd, args, ok := resolveCommand(root, pa.cmds)

	if !ok {
		return "", Completion{}, nil
	}

	if !pa.nested && strings.HasPrefix(word, "-") {
		if name, value, ok := strings.Cut(word, "="); ok {
			c, err := completeFlagValue(cmd, name)

			return name + "=", c.filter(value), err
		}

		c, err := completeFlagName(cmd, strings.HasPrefix(word, "--no"))

		return "", c.filter(word), err
	}

	if pa.isFlag {
		c, err := completeFlagValue(cmd, pa.flags[len(pa.flags)-1])

		return "", c.filter(word), err
	}

	c, err := completeArgument(cmd, args)

	return "", c.filter(word), err
}

// resolveCommand returns the command reading the argument following args, and
// the arguments left to it.
func resolveCommand(cmd Command, args []string) (Command, []string, bool) {
	for {
		switch tcmd := cmd.(type) {
		case *baseCommand:
			// The baseCommand has to be kept when it wraps the command reading
			// the next argument, it holds its own flags.
			if len(args) == 0 || isLeaf(tcmd.Command) {
				return cmd, args, true
			}

			cmd = tcmd.Command
		case SubCommand:
			if len(args) == 0 {
				return cmd, args, true
			}

			next, ok := tcmd.Commands[args[0]]

			if !ok {
				return nil, nil, false
			}

			cmd = next
			args = args[1:]
		case ArgumentCommand:
			if len(args) == 0 {
				return cmd, args, true
			}

			cmd = tcmd.Command
			args = args[1:]
		default:
			return cmd, args, true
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

func completeArgument(cmd Command, args []string) (Completion, error) {
	if bcmd, ok := cmd.(*baseCommand); ok {
		cmd = bcmd.Command
	}

	switch tcmd := cmd.(type) {
	case SubCommand:
		return completeSubCommand(tcmd), nil
	case ArgumentCommand:
		return completeValue(
			tcmd,
			func(f fieldspec.Field) bool {
				return slices.Contains(f.Args, tcmd.Variable)
			},
		)
	case *helpCommand, *versionCommand:
		return Completion{}, nil
	}

	// The words following a double dash are usually given to another command,
	// they are the only ones not described by the configuration.
	return Completion{Files: slices.Contains(args, "--")}, nil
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

func completeFlagName(cmd Command, negated bool) (Completion, error) {
	var (
		c Completion

		seen = make(map[string]struct{})
	)

	fs, err := commandFields(cmd)

	if err != nil {
		return c, err
	}

	for _, f := range fs {
		for _, name := range f.FlagNames() {
			// The same flag may be defined by the synopsis and by the help.
			if _, ok := seen[name]; ok {
				continue
			}

			seen[name] = struct{}{}

			c.Candidates = append(
				c.Candidates,
				Candidate{Value: name, Description: f.Help},
			)

			long, ok := strings.CutPrefix(name, "--")

			if ok && negated && f.Type == "bool" {
				c.Candidates = append(
					c.Candidates,
					Candidate{Value: "--no-" + long, Description: f.Help},
				)
			}
		}
	}

	return c, nil
}

func completeFlagValue(cmd Command, name string) (Completion, error) {
	key := strings.TrimPrefix(strings.TrimPrefix(name, "-"), "-")

	// The provider ignores the value of the negated flags.
	if strings.HasPrefix(key, "no-") {
		return Completion{}, nil
	}

	return completeValue(
		cmd,
		func(f fieldspec.Field) bool { return slices.Contains(f.Flags, key) },
	)
}

// completeValue suggests the values of the first field of cmd accepted by
// match.
func completeValue(cmd Command, match func(fieldspec.Field) bool) (Completion, error) {
	fs, err := commandFields(cmd)

	if err != nil {
		return Completion{}, err
	}

	idx := slices.IndexFunc(fs, match)

	if idx == -1 {
		return Completion{}, nil
	}

	return fieldCompletion(fs[idx]), nil
}

func fieldCompletion(f fieldspec.Field) Completion {
	switch f.Complete {
	case "file":
		return Completion{Files: true}
	case "dir":
		return Completion{Dirs: true}
	}

	if f.Type == "bool" {
		return Completion{
			Candidates: []Candidate{{Value: "true"}, {Value: "false"}},
		}
	}

	return Completion{}
}

func commandFields(cmd Command) ([]fieldspec.Field, error) {
	var res []fieldspec.Field

	cfgs, err := commandConfigs(cmd)

	if err != nil {
		return nil, err
	}

	for _, cfg := range cfgs {
		fs, err := fieldspec.List(cfg)

		if err != nil {
			return nil, errors.WithStack(err)
		}

		res = append(res, fs...)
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
