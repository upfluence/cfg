package cli_test

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/upfluence/cfg/x/cli"
	"github.com/upfluence/cfg/x/cli/output"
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

func TestCompleteBash(t *testing.T) {
	noop := cli.StaticCommand{Help: cli.StaticString("Do nothing")}

	root := cli.SubCommand{
		Commands: map[string]cli.Command{
			"topic:create": noop,
			"topic:rm":     noop,
			"with space":   noop,
			"leaf":         completionLeaf(t),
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
			name:         "special characters are kept in quotes",
			haveLine:     `test-app "with s`,
			haveReplaced: `with s`,
			haveType:     "9",
			want:         ":\nwith space\n",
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
