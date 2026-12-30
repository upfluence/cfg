package cli

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/upfluence/errors"
)

const (
	completionCommandName = "completion"

	// completionScriptCommand prints the completion script of the apps which
	// do not have any sub command to expose it.
	completionScriptCommand = "__completion"
)

var (
	//go:embed completion.bash
	bashCompletionScript string

	//go:embed completion.zsh
	zshCompletionScript string

	completionScripts = map[string]string{
		bashShell: bashCompletionScript,
		zshShell:  zshCompletionScript,
	}

	// validAppName restricts the names to the ones which do not need to be
	// quoted in the scripts.
	validAppName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
)

func completionCommand(name string) Command {
	cmds := make(map[string]Command, len(completionScripts))

	for shell := range completionScripts {
		eh := EnhancedHelp{
			Short: fmt.Sprintf("Generate the %s completion script", shell),
			Long: fmt.Sprintf(
				"Generate the %s completion script. Load it from your .%src with:\n\n\teval \"$(%s completion %s)\"",
				shell,
				shell,
				filepath.Base(name),
				shell,
			),
		}

		cmds[shell] = StaticCommand{
			Help:     eh.WriteHelp,
			Synopsis: eh.WriteSynopsis,
			Execute: func(_ context.Context, cctx CommandContext) error {
				return writeCompletionScript(cctx.Stdout, shell, name)
			},
		}
	}

	return SubCommand{
		Variable:  "shell",
		ShortHelp: StaticString("Generate the shell completion scripts"),
		Commands:  cmds,
	}
}

func writeCompletionScript(w io.Writer, shell, name string) error {
	script, ok := completionScripts[shell]

	if !ok {
		return errors.Newf("completion is not supported for shell %q", shell)
	}

	name = filepath.Base(name)

	if !validAppName.MatchString(name) {
		return errors.Newf("completion is not supported for app name %q", name)
	}

	_, err := io.WriteString(w, strings.ReplaceAll(script, "{{name}}", name))

	return errors.Wrap(err, "write script")
}
