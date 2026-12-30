package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/errors"

	"github.com/upfluence/cfg/x/cli"
	"github.com/upfluence/cfg/x/cli/output"
	"github.com/upfluence/cfg/x/cli/output/printer/table"
)

type completionConfig struct {
	Namespace string `flag:"n,namespace" help:"Namespace of the resource"`
	Replicas  int    `flag:"replicas"`
	Force     bool   `flag:"force"       help:"Skip the confirmation"`
	Type      string `arg:"type"         flag:"-"`

	Path customPath `arg:"path"     complete:"file" flag:"path"`
	Dir  string     `complete:"dir" flag:"dir"`
}

type customPath string

func (cp *customPath) Parse(v string) error {
	*cp = customPath(v)

	return nil
}

// customCommand is a command defined outside of the package.
type customCommand struct {
	cli.Command
}

func (cc customCommand) WriteHelp(w io.Writer, opts cli.IntrospectionOptions) (int, error) {
	opts.Definitions = append(
		opts.Definitions,
		cli.CommandDefinition{
			Configs: []any{
				&struct {
					Selector string `flag:"s,selector"`
					MaxItems int    `flag:"maxItems"`
				}{},
			},
		},
	)

	return cc.Command.WriteHelp(w, opts) //nolint:wrapcheck
}

func completionLeaf(t *testing.T) cli.StaticCommand {
	t.Helper()

	cmd := cli.DefaultStaticCommand(
		func(context.Context, cli.CommandContext, completionConfig) error {
			return nil
		},
		cli.WithShortHelp[completionConfig]("Describe a:\nresource"),
	)

	cmd.Execute = func(context.Context, cli.CommandContext) error {
		t.Error("command executed by the completion")

		return nil
	}

	return cmd
}

func completionTree(t *testing.T) cli.Command {
	t.Helper()

	leaf := completionLeaf(t)

	return cli.SubCommand{
		Commands: map[string]cli.Command{
			"describe": cli.ArgumentCommand{Variable: "type", Command: leaf},
			"apply":    cli.ArgumentCommand{Variable: "path", Command: leaf},
			"nested": cli.SubCommand{
				Commands: map[string]cli.Command{
					"synopsis": cli.StaticCommand{
						Synopsis: cli.SynopsisWriter(&completionConfig{}),
						Execute:  leaf.Execute,
					},
				},
			},
			"output": output.WrapDefaultCommand(
				output.StaticCommand[string]{Help: leaf.Help},
			),
			"custom": customCommand{Command: leaf},
			"broken": cli.StaticCommand{
				Help:    cli.HelpWriter("not a struct"),
				Execute: leaf.Execute,
			},
		},
	}
}

func executeCompletion(t *testing.T, cmd cli.Command, args ...string) string {
	t.Helper()

	var b bytes.Buffer

	msg, code := cli.NewApp(
		cli.WithName("test-app"),
		cli.WithCommand(cmd),
		cli.WithStdout(&b),
		cli.WithStderr(io.Discard),
		cli.WithArgs(append([]string{"__complete", "--help=true", "--"}, args...)),
	).Execute(context.Background())

	require.Equal(t, 0, code, msg)

	return b.String()
}

func TestCompleteZsh(t *testing.T) {
	const (
		baseFlags = `-h:Display this message
--help:Display this message
-v:Display the app version
--version:Display the app version
--verbose:Enable verbose logging
--log-level:Set the log level (debug, info, notice, warning, error)
`
		configFlags = `-n:Namespace of the resource
--namespace:Namespace of the resource
--replicas
--force:Skip the confirmation
--path
--dir
`
	)

	for _, tt := range []struct {
		name     string
		haveLine string
		want     string
	}{
		{
			name:     "sub commands",
			haveLine: "test-app ",
			want: `:
apply:Describe a: resource
broken
completion:Generate the shell completion scripts
custom:Describe a: resource
describe:Describe a: resource
help:Print this message
nested
output:Describe a: resource
version:Print the app version
`,
		},
		{
			name:     "sub commands with a prefix",
			haveLine: "test-app de",
			want:     ":\ndescribe:Describe a: resource\n",
		},
		{
			name:     "nested sub commands",
			haveLine: "test-app nested ",
			want:     ":\nhelp:Print this message\nsynopsis\n",
		},
		{
			name:     "completion shells",
			haveLine: "test-app completion z",
			want:     ":\nzsh:Generate the zsh completion script\n",
		},
		{
			name:     "unknown sub command",
			haveLine: "test-app unknown ",
			want:     ":\n",
		},
		{
			name:     "flag value before the sub command",
			haveLine: "test-app -n foo de",
			want:     ":\ndescribe:Describe a: resource\n",
		},
		{
			name:     "boolean flag takes the next word",
			haveLine: "test-app --verbose describe nes",
			want:     ":\nnested\n",
		},
		{
			name:     "sub command flags",
			haveLine: "test-app -",
			want:     ":\n-h:Display this message\n--help:Display this message\n",
		},
		{
			name:     "argument",
			haveLine: "test-app describe ",
			want:     ":\n",
		},
		{
			name:     "file argument",
			haveLine: "test-app apply ",
			want:     ":files\n",
		},
		{
			name:     "unexpected argument",
			haveLine: "test-app describe pod ",
			want:     ":\n",
		},
		{
			name:     "help does not take any argument",
			haveLine: "test-app help ",
			want:     ":\n",
		},
		{
			name:     "flags before the argument",
			haveLine: "test-app describe -",
			want:     ":\n" + baseFlags + configFlags,
		},
		{
			name:     "flags after the argument",
			haveLine: "test-app describe pod -",
			want:     ":\n" + baseFlags + configFlags,
		},
		{
			name:     "flags after an unexpected argument",
			haveLine: "test-app describe pod foo -",
			want:     ":\n" + baseFlags + configFlags,
		},
		{
			name:     "flags only defined in the synopsis",
			haveLine: "test-app nested synopsis --re",
			want:     ":\n--replicas\n",
		},
		{
			name:     "flags of a custom command",
			haveLine: "test-app custom --s",
			want:     ":\n--selector\n",
		},
		{
			name:     "flag with an uppercase tag",
			haveLine: "test-app custom --max",
			want:     ":\n--maxitems\n",
		},
		{
			name:     "value of a flag with an uppercase tag",
			haveLine: "test-app custom --maxitems ",
			want:     ":\n",
		},
		{
			name:     "flags of an output command",
			haveLine: "test-app output --output",
			want: `:
--output:Output format (formats: [json yaml])
--output.json.indent:Indent JSON output
`,
		},
		{
			name:     "negated flags",
			haveLine: "test-app describe --no-f",
			want:     ":\n--no-force:Skip the confirmation\n",
		},
		{
			name:     "string flag value",
			haveLine: "test-app describe --namespace ",
			want:     ":\n",
		},
		{
			name:     "file flag value",
			haveLine: "test-app describe --path ",
			want:     ":files\n",
		},
		{
			name:     "file flag value with equal",
			haveLine: "test-app describe --path=fo",
			want:     ":files assign\n",
		},
		{
			name:     "directory flag value",
			haveLine: "test-app describe --dir ",
			want:     ":dirs\n",
		},
		{
			name:     "unknown flag value",
			haveLine: "test-app describe --unknown ",
			want:     ":\n",
		},
		{
			name:     "boolean flag value",
			haveLine: "test-app describe --force t",
			want:     ":\ntrue\n",
		},
		{
			name:     "boolean flag value with equal",
			haveLine: "test-app describe --force=",
			want:     ":assign\ntrue\nfalse\n",
		},
		{
			name:     "negated flag value",
			haveLine: "test-app describe --no-force ",
			want:     ":\n",
		},
		{
			name:     "integer flag value",
			haveLine: "test-app describe --replicas ",
			want:     ":\n",
		},
		{
			name:     "flag following a flag",
			haveLine: "test-app describe --force --rep",
			want:     ":\n--replicas\n",
		},
		{
			name:     "after a double dash",
			haveLine: "test-app describe pod -- -",
			want:     ":files\n",
		},
		{
			name:     "quoted words",
			haveLine: `test-app -n "foo bar" 'nested' s\yn`,
			want:     ":\nsynopsis\n",
		},
		{
			name:     "unterminated quote",
			haveLine: `test-app "nes`,
			want:     ":\nnested\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(
				t,
				tt.want,
				executeCompletion(t, completionTree(t), "zsh", tt.haveLine),
			)
		})
	}
}

func TestCompleteRootWithoutSubCommands(t *testing.T) {
	assert.Equal(
		t,
		":\n--force:Skip the confirmation\n",
		executeCompletion(t, completionLeaf(t), "zsh", "test-app --f"),
	)
}

// describe suggests a value made of the given input.
func describe(format string, args ...any) cli.CompleteFunc {
	return func(_ context.Context, cctx cli.CommandContext, prefix string) (cli.Completion, error) {
		// This must not be mixed with the candidates.
		if _, err := io.WriteString(cctx.Stdout, "noise"); err != nil {
			return cli.Completion{}, err //nolint:wrapcheck
		}

		cctx.Logger.Notice("noise")

		return cli.Completion{
			Candidates: []cli.Candidate{
				{Value: prefix + fmt.Sprintf(format, args...)},
				{Value: "!ignored"},
			},
			NoSpace: true,
		}, nil
	}
}

type stageConfig struct {
	Stage string `flag:"s,stage"`
	Env   string `flag:"env"`
	Token string `flag:"token"   required:"true"`
}

func (c stageConfig) Completions() map[string]cli.CompleteFunc {
	return map[string]cli.CompleteFunc{
		"stage": describe("[env=%s]", c.Env),
		"env":   describe("[stage=%s]", c.Stage),
	}
}

type appConfig struct {
	App string `arg:"app"`
}

func (c *appConfig) Completions() map[string]cli.CompleteFunc {
	return map[string]cli.CompleteFunc{"app": describe("[app]")}
}

type udsConfig struct {
	Env string `flag:"e,env"`
}

func (c udsConfig) Completions() map[string]cli.CompleteFunc {
	return map[string]cli.CompleteFunc{"env": describe("[uds]")}
}

// PointerConfig is exported to be populated once embedded as a pointer.
type PointerConfig struct {
	Region string `flag:"region"`
	Zone   string `flag:"zone"`
}

func (c PointerConfig) Completions() map[string]cli.CompleteFunc {
	return map[string]cli.CompleteFunc{"zone": describe("[region=%s]", c.Region)}
}

// pointerConfig gets the method of a nil pointer.
type pointerConfig struct {
	*PointerConfig
}

// dynamicConfig embeds structs with completions, none of them is promoted.
type dynamicConfig struct {
	*PointerConfig
	stageConfig
	appConfig

	Uds      udsConfig     `flag:"uds"`
	UserID   string        `flag:"userID"`
	Duration time.Duration `flag:"duration"`
}

// overrideConfig hides the completion of a field of stageConfig.
type overrideConfig struct {
	stageConfig

	Name string `arg:"name"`
}

func (c overrideConfig) Completions() map[string]cli.CompleteFunc {
	return map[string]cli.CompleteFunc{
		"env":  describe("[override]"),
		"name": describe("[name stage=%s]", c.Stage),
		cli.PassthroughArgs: func(_ context.Context, cctx cli.CommandContext, _ string) (cli.Completion, error) {
			return cli.Completion{
				Candidates: []cli.Candidate{
					{Value: strings.Join(append(cctx.Args, c.Env), ",")},
				},
			}, nil
		},
	}
}

// taggedConfig gets the method of an embedded struct with its own prefix.
type taggedConfig struct {
	udsConfig `flag:"tagged"`
}

func noRun[T any](t *testing.T) func(context.Context, cli.CommandContext, T) error {
	t.Helper()

	return func(context.Context, cli.CommandContext, T) error {
		t.Error("command executed by the completion")

		return nil
	}
}

func dynamicCommand(t *testing.T) cli.Command {
	t.Helper()

	return cli.SubCommand{
		Commands: map[string]cli.Command{
			"link": cli.ArgumentCommand{
				Variable: "app",
				Command: cli.DefaultStaticCommand(
					noRun[dynamicConfig](t),
					cli.WithDefaultConfig(
						dynamicConfig{stageConfig: stageConfig{Env: "development"}},
					),
				),
			},
			"override": cli.ArgumentCommand{
				Variable: "name",
				Command:  cli.DefaultStaticCommand(noRun[overrideConfig](t)),
			},
			"argument": cli.ArgumentCommand{
				Variable: "app",
				Complete: cli.CompleteValues("bar", "buz"),
				Command:  cli.DefaultStaticCommand(noRun[appConfig](t)),
			},
			"output": output.WrapDefaultCommand(
				output.DefaultStaticCommand(
					func(context.Context, cli.CommandContext, stageConfig) (string, error) {
						return "", nil
					},
				),
			),
			"tagged":  cli.DefaultStaticCommand(noRun[taggedConfig](t)),
			"pointer": cli.DefaultStaticCommand(noRun[pointerConfig](t)),
		},
	}
}

func TestCompleteDynamic(t *testing.T) {
	for _, tt := range []struct {
		name     string
		haveLine string
		want     string
	}{
		{
			name:     "flag with the default values of the command",
			haveLine: "test-app link foo --stage st",
			want:     ":nospace\nst[env=development]\n",
		},
		{
			name:     "flag with the input already typed",
			haveLine: "test-app --env staging link foo --stage st",
			want:     ":nospace\nst[env=staging]\n",
		},
		{
			name:     "flag alias",
			haveLine: "test-app link -s st",
			want:     ":nospace\nst[env=development]\n",
		},
		{
			name:     "flag with equal",
			haveLine: "test-app link --stage=st",
			want:     ":nospace assign\nst[env=development]\n",
		},
		{
			name:     "argument",
			haveLine: "test-app link fo",
			want:     ":nospace\nfo[app]\n",
		},
		{
			name:     "nested flag",
			haveLine: "test-app link --uds.env st",
			want:     ":nospace\nst[uds]\n",
		},
		{
			name:     "flag of an embedded struct with a prefix",
			haveLine: "test-app tagged --tagged.e st",
			want:     ":nospace\nst[uds]\n",
		},
		{
			name:     "flag of a nil embedded pointer",
			haveLine: "test-app pointer --zone st",
			want:     ":nospace\nst[region=]\n",
		},
		{
			name:     "flag of an embedded pointer already typed",
			haveLine: "test-app pointer --region eu --zone st",
			want:     ":nospace\nst[region=eu]\n",
		},
		{
			name:     "flag of a nil pointer embedded among others",
			haveLine: "test-app link --zone st",
			want:     ":nospace\nst[region=]\n",
		},
		{
			name:     "flag names of a nil embedded pointer",
			haveLine: "test-app pointer --zo",
			want:     ":\n--zone\n",
		},
		{
			name:     "flag completed by the outer struct",
			haveLine: "test-app override --env st",
			want:     ":nospace\nst[override]\n",
		},
		{
			name:     "flag not completed by the outer struct",
			haveLine: "test-app override --stage st",
			want:     ":nospace\nst[env=]\n",
		},
		{
			name:     "argument following a flag",
			haveLine: "test-app override -s foo ba",
			want:     ":nospace\nba[name stage=foo]\n",
		},
		{
			name:     "function of the argument command",
			haveLine: "test-app argument bu",
			want:     ":\nbuz\n",
		},
		{
			name:     "words after a double dash",
			haveLine: "test-app override foo --env bar -- logs -f ",
			want:     ":\nlogs,-f,bar\n",
		},
		{
			name:     "files after a double dash",
			haveLine: "test-app link foo -- logs ",
			want:     ":files\n",
		},
		{
			name:     "flag of an output command",
			haveLine: "test-app output -s fo",
			want:     ":nospace\nfo[env=]\n",
		},
		{
			name:     "flag without any function",
			haveLine: "test-app link --userid ",
			want:     ":\n",
		},
		{
			name:     "invalid input without any function",
			haveLine: "test-app link --duration abc --verbose=",
			want:     ":assign\ntrue\nfalse\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(
				t,
				tt.want,
				executeCompletion(t, dynamicCommand(t), "zsh", tt.haveLine),
			)
		})
	}
}

type unknownFieldConfig struct {
	Namespace string `flag:"namespace"`
}

func (unknownFieldConfig) Completions() map[string]cli.CompleteFunc {
	return map[string]cli.CompleteFunc{"namespaces": cli.CompleteValues("foo")}
}

func TestCompleteDynamicFailure(t *testing.T) {
	argument := func(fn cli.CompleteFunc) cli.Command {
		return cli.ArgumentCommand{
			Variable: "app",
			Complete: fn,
			Command:  cli.DefaultStaticCommand(noRun[appConfig](t)),
		}
	}

	for _, tt := range []struct {
		name          string
		haveRoot      cli.Command
		haveLine      string
		assertMessage func(testing.TB, string)
	}{
		{
			name: "error",
			haveRoot: argument(
				func(context.Context, cli.CommandContext, string) (cli.Completion, error) {
					return cli.Completion{}, errors.New("unavailable")
				},
			),
			haveLine:      "test-app ",
			assertMessage: messageContains("completion function: unavailable"),
		},
		{
			name: "context not honored",
			haveRoot: argument(
				func(context.Context, cli.CommandContext, string) (cli.Completion, error) {
					select {}
				},
			),
			haveLine:      "test-app ",
			assertMessage: messageContains("context deadline exceeded"),
		},
		{
			name:          "unknown field",
			haveRoot:      cli.DefaultStaticCommand(noRun[unknownFieldConfig](t)),
			haveLine:      "test-app --namespace ",
			assertMessage: messageContains(`completion of an unknown field "namespaces"`),
		},
		{
			name:          "invalid input",
			haveRoot:      dynamicCommand(t),
			haveLine:      "test-app link --duration abc --stage ",
			assertMessage: messageContains("populate config"),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer

			ctx, cancel := context.WithTimeout(
				context.Background(),
				50*time.Millisecond,
			)

			defer cancel()

			msg, code := cli.NewApp(
				cli.WithName("test-app"),
				cli.WithCommand(tt.haveRoot),
				cli.WithStdout(&b),
				cli.WithArgs(
					[]string{
						"__complete",
						"--help=true",
						"--",
						"zsh",
						tt.haveLine,
					},
				),
			).Execute(ctx)

			assert.Equal(t, 1, code)
			tt.assertMessage(t, msg)
			assert.Empty(t, b.String())
		})
	}
}

func messageContains(want string) func(testing.TB, string) {
	return func(t testing.TB, got string) {
		t.Helper()

		assert.Contains(t, got, want)
	}
}

type level string

func (level) CompletionValues() []string { return []string{"high", "low"} }

type embeddedValuesConfig struct {
	Embedded level `flag:"embedded"`
}

type valuesConfig struct {
	embeddedValuesConfig

	Level     level    `flag:"level"`
	LevelPtr  *level   `flag:"level-ptr"`
	Levels    []level  `flag:"levels"`
	LevelPtrs []*level `flag:"level-ptrs"`
}

type valuesResult struct {
	Name string `table:"name"`
	Size int    `table:"size"`
}

func TestCompleteValues(t *testing.T) {
	root := output.WrapDefaultCommand(
		output.DefaultStaticCommand(
			func(context.Context, cli.CommandContext, valuesConfig) ([]valuesResult, error) {
				return nil, nil
			},
		),
		table.NewDefaultTablePrinter[valuesResult](),
	)

	for _, tt := range []struct {
		name     string
		haveLine string
		want     string
	}{
		{
			name:     "log level",
			haveLine: "test-app --log-level ",
			want:     ":\ndebug\ninfo\nnotice\nwarning\nerror\n",
		},
		{
			name:     "output format",
			haveLine: "test-app -o ",
			want:     ":\njson\ntable\nyaml\n",
		},
		{
			name:     "columns",
			haveLine: "test-app --output.table.columns ",
			want:     ":nospace\nname\nsize\n",
		},
		{
			name:     "last column",
			haveLine: "test-app --output.table.columns=name,",
			want:     ":assign\nname,size\n",
		},
		{
			name:     "value",
			haveLine: "test-app --level h",
			want:     ":\nhigh\n",
		},
		{
			name:     "nil pointer",
			haveLine: "test-app --level-ptr ",
			want:     ":\nhigh\nlow\n",
		},
		{
			name:     "slice",
			haveLine: "test-app --levels l",
			want:     ":nospace\nlow\n",
		},
		{
			name:     "slice of pointers",
			haveLine: "test-app --level-ptrs low,",
			want:     ":\nlow,high\n",
		},
		{
			name:     "unexported embedded struct",
			haveLine: "test-app --embedded ",
			want:     ":\nhigh\nlow\n",
		},
		{
			name:     "values already typed",
			haveLine: "test-app -o json --output.table.columns name -o t",
			want:     ":\ntable\n",
		},
		{
			name:     "columns already typed",
			haveLine: "test-app --output.table.columns name --output.table.columns ",
			want:     ":nospace\nname\nsize\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(
				t,
				tt.want,
				executeCompletion(t, root, "zsh", tt.haveLine),
			)
		})
	}
}

func TestCompleteBash(t *testing.T) {
	noop := cli.StaticCommand{Help: cli.StaticString("Do nothing")}

	root := cli.SubCommand{
		Commands: map[string]cli.Command{
			"topic:create": noop,
			"topic:rm":     noop,
			"with space":   noop,
			"$(id)`id`":    noop,
			`quo"te\d`:     noop,
			"it's":         noop,
			"leaf":         completionLeaf(t),
			"mixed": cli.ArgumentCommand{
				Variable: "name",
				Complete: func(context.Context, cli.CommandContext, string) (cli.Completion, error) {
					return cli.Completion{
						Candidates: []cli.Candidate{{Value: "foo"}, {Value: "$(id)"}},
						Files:      true,
					}, nil
				},
				Command: noop,
			},
		},
	}

	for _, tt := range []struct {
		name         string
		haveLine     string
		haveReplaced string
		haveType     string
		want         string
	}{
		{
			name:         "plain word",
			haveLine:     "test-app le",
			haveReplaced: "le",
			haveType:     "9",
			want:         ":\nleaf\n",
		},
		{
			name:         "word split on a colon",
			haveLine:     "test-app topic:c",
			haveReplaced: "c",
			haveType:     "9",
			want:         ":\ncreate\n",
		},
		{
			name:     "word split on an equal",
			haveLine: "test-app leaf --force=",
			haveType: "9",
			want:     ":\ntrue\nfalse\n",
		},
		{
			name:         "value kept with its flag",
			haveLine:     "test-app leaf --force=t",
			haveReplaced: "--force=t",
			haveType:     "9",
			want:         ":\n--force=true\n",
		},
		{
			name:         "special characters are escaped",
			haveLine:     `test-app with\ s`,
			haveReplaced: `with\ s`,
			haveType:     "9",
			want:         ":\nwith\\ space\n",
		},
		{
			name:         "spaces are kept in quotes",
			haveLine:     `test-app "with s`,
			haveReplaced: `with s`,
			haveType:     "9",
			want:         ":\nwith space\n",
		},
		{
			name:         "expansions are escaped in double quotes",
			haveLine:     `test-app "\$`,
			haveReplaced: `\$`,
			haveType:     "9",
			want:         ":\n\\$(id)\\`id\\`\n",
		},
		{
			name:         "expansions are kept in single quotes",
			haveLine:     `test-app '$`,
			haveReplaced: `$`,
			haveType:     "9",
			want:         ":\n$(id)`id`\n",
		},
		{
			name:         "double quote in double quotes",
			haveLine:     `test-app "quo`,
			haveReplaced: `quo`,
			haveType:     "9",
			want:         ":\nquo\\\"te\\\\d\n",
		},
		{
			name:         "single quote in single quotes",
			haveLine:     `test-app 'it`,
			haveReplaced: `it`,
			haveType:     "9",
			want:         ":\nit'\\''s\n",
		},
		{
			name:     "special characters are skipped among the files",
			haveLine: "test-app mixed ",
			haveType: "9",
			want:     ":files\nfoo\n",
		},
		{
			name:         "descriptions are only listed",
			haveLine:     "test-app topic",
			haveReplaced: "topic",
			haveType:     "63",
			want:         ":\ntopic:create  (Do nothing)\ntopic:rm      (Do nothing)\n",
		},
		{
			name:         "single candidate is inserted",
			haveLine:     "test-app le",
			haveReplaced: "le",
			haveType:     "63",
			want:         ":\nleaf\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(
				t,
				tt.want,
				executeCompletion(
					t,
					root,
					"bash",
					tt.haveLine,
					tt.haveReplaced,
					tt.haveType,
				),
			)
		})
	}
}

func lookupShell(t *testing.T, name string) string {
	t.Helper()

	path, err := exec.LookPath(name)

	if err != nil {
		t.Skipf("%s is not installed", name)
	}

	return path
}

func TestCompletionScript(t *testing.T) {
	for _, tt := range []struct {
		name      string
		haveArgs  []string
		haveRoot  cli.Command
		haveName  string
		haveShell string
		wantCode  int
		wantMsg   string
	}{
		{
			name:      "bash",
			haveArgs:  []string{"completion", "bash"},
			haveRoot:  cli.SubCommand{},
			haveName:  "/usr/bin/test-app",
			haveShell: "bash",
		},
		{
			name:      "zsh",
			haveArgs:  []string{"completion", "zsh"},
			haveRoot:  cli.SubCommand{},
			haveName:  "test-app",
			haveShell: "zsh",
		},
		{
			name:      "root without sub commands",
			haveArgs:  []string{"__completion", "bash"},
			haveRoot:  completionLeaf(t),
			haveName:  "test-app",
			haveShell: "bash",
		},
		{
			name:      "unknown shell",
			haveArgs:  []string{"__completion", "fish"},
			haveRoot:  completionLeaf(t),
			haveName:  "test-app",
			haveShell: "bash",
			wantCode:  1,
			wantMsg:   `completion is not supported for shell "fish"`,
		},
		{
			name:      "unsafe app name",
			haveArgs:  []string{"completion", "bash"},
			haveRoot:  cli.SubCommand{},
			haveName:  "test app;",
			haveShell: "bash",
			wantCode:  1,
			wantMsg:   `completion is not supported for app name "test app;"`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sh := lookupShell(t, tt.haveShell)

			var b bytes.Buffer

			msg, code := cli.NewApp(
				cli.WithName(tt.haveName),
				cli.WithCommand(tt.haveRoot),
				cli.WithStdout(&b),
				cli.WithArgs(tt.haveArgs),
			).Execute(context.Background())

			assert.Equal(t, tt.wantCode, code)
			assert.Equal(t, tt.wantMsg, msg)

			cmd := exec.Command(sh, "-n")
			cmd.Stdin = strings.NewReader(b.String())

			out, err := cmd.CombinedOutput()

			assert.NoError(t, err, string(out))
		})
	}
}
