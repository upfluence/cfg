package cli

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/upfluence/cfg"
	"github.com/upfluence/cfg/provider"
	pflags "github.com/upfluence/cfg/provider/flags"
)

type App struct {
	ps      []provider.Provider
	opts    []cfg.Option
	newFunc NewConfiguratorFunc

	name string
	args []string

	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	cmd Command
}

func NewApp(opts ...Option) *App {
	o := defaultOptions()

	for _, opt := range opts {
		opt(o)
	}

	return &App{
		ps:      o.ps,
		name:    o.name,
		args:    o.args,
		stdin:   o.stdin,
		stdout:  o.stdout,
		stderr:  o.stderr,
		opts:    o.opts,
		newFunc: o.newFunc,
		cmd:     o.command(),
	}
}

type parsedArgs struct {
	cmds  []string
	flags []string

	// isFlag is true when the last argument is a flag which takes the next
	// one as its value.
	isFlag bool

	// nested is true once "--" is found.
	nested bool
}

func parseArgs(args []string) parsedArgs {
	var pa parsedArgs

	for _, arg := range args {
		if len(arg) == 0 {
			continue
		}

		if pa.nested {
			pa.cmds = append(pa.cmds, arg)
			continue
		}

		if arg == "--" {
			pa.isFlag = false

			pa.cmds = append(pa.cmds, arg)

			pa.nested = true

			continue
		}

		if arg[0] == '-' {
			pa.isFlag = true

			pa.flags = append(pa.flags, arg)

			if strings.Contains(arg, "=") {
				pa.isFlag = false
			}

			continue
		}

		if pa.isFlag {
			pa.isFlag = false

			pa.flags = append(pa.flags, arg)

			continue
		}

		pa.cmds = append(pa.cmds, arg)
	}

	return pa
}

func (a *App) parseArgs() ([]string, []string) {
	pa := parseArgs(a.args)

	return pa.cmds, pa.flags
}

func (a *App) commandContext() CommandContext {
	return a.buildCommandContext(a.parseArgs())
}

func (a *App) buildCommandContext(cmds, flags []string) CommandContext {
	var (
		args = make(map[string]string)
		ps   = append(
			a.ps,
			pflags.NewProvider(flags),
			argProvider(args),
		)
	)

	return newCommandContext(
		a,
		cmds,
		args,
		a.newFunc(append(a.opts, cfg.WithProviders(ps...))...),
	)
}

func (a *App) Run(ctx context.Context) {
	var msg, code = a.Execute(ctx)

	if msg != "" {
		_, _ = io.WriteString(os.Stderr, msg+"\n")
	}

	os.Stdout.Sync()
	os.Stderr.Sync()

	os.Exit(code)
}

func (a *App) run(ctx context.Context) error {
	if args, ok := completionRequestArgs(a.args); ok {
		return a.runCompletion(ctx, args)
	}

	if len(a.args) == 2 && a.args[0] == completionScriptCommand {
		return writeCompletionScript(a.stdout, a.args[1], a.name)
	}

	return a.cmd.Run(ctx, a.commandContext()) //nolint:wrapcheck // Execute checks the type of the error
}

func (a *App) Execute(ctx context.Context) (string, int) {
	var (
		msg  string
		code int
	)

	if err := a.run(ctx); err != nil {
		code = 1

		switch serr := err.(type) {
		case *exec.ExitError:
			os.Exit(serr.ExitCode())
		case interface{ StatusCode() int }:
			code = serr.StatusCode()
		}

		msg = err.Error()
	}

	return msg, code
}
