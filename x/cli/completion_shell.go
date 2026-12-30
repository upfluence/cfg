package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/upfluence/errors"
)

const (
	bashShell = "bash"
	zshShell  = "zsh"

	// bashListing is the value of COMP_TYPE when the candidates are listed
	// without being inserted.
	bashListing = "63"
)

// completionRequestPrefix starts the arguments sent by the completion scripts.
//
// The script may call a binary which does not support the completion, e.g. an
// older build with the same name. Asking for the help makes sure that such a
// binary does not execute any command.
var completionRequestPrefix = []string{"__complete", "--help=true", "--"}

func completionRequestArgs(args []string) ([]string, bool) {
	n := len(completionRequestPrefix)

	if len(args) < n || !slices.Equal(args[:n], completionRequestPrefix) {
		return nil, false
	}

	return args[n:], true
}

// runCompletion answers to the completion scripts, args are:
//   - the name of the shell
//   - the command line, up to the cursor
//   - bash only, the part of the last word replaced by the candidates
//   - bash only, the value of COMP_TYPE
//
// The first line of the output is a colon followed by the directives given to
// the script, the next ones are the candidates.
func (a *App) runCompletion(ctx context.Context, args []string) error {
	if len(args) < 2 {
		return errors.New("invalid completion request")
	}

	words, quote := splitLine(args[1])

	if len(words) < 2 {
		return errors.New("no word to complete")
	}

	word := words[len(words)-1]
	assign, c, err := a.complete(ctx, words[1:len(words)-1], word)

	if err != nil {
		return err
	}

	var (
		lines []string

		directives = completionDirectives(c)
	)

	switch shell := args[0]; {
	case shell == zshShell:
		if assign != "" {
			directives = append(directives, "assign")
		}

		lines = zshLines(c)
	case shell == bashShell && len(args) == 4:
		lines = bashLines(
			c,
			assign,
			replacedPrefix(word, args[2], quote),
			quote,
			args[3] == bashListing,
		)
	default:
		return errors.Newf("invalid completion request for shell %q", shell)
	}

	_, err = io.WriteString(
		a.stdout,
		strings.Join(
			append([]string{":" + strings.Join(directives, " ")}, lines...),
			"\n",
		)+"\n",
	)

	return errors.Wrap(err, "write completion")
}

func completionDirectives(c Completion) []string {
	var res []string

	if c.Files {
		res = append(res, "files")
	}

	if c.Dirs {
		res = append(res, "dirs")
	}

	if c.NoSpace {
		res = append(res, "nospace")
	}

	return res
}

// zshLines formats the candidates for _describe.
func zshLines(c Completion) []string {
	var (
		res []string

		escaper = strings.NewReplacer(`\`, `\\`, `:`, `\:`)
	)

	for _, cd := range printableCandidates(c) {
		line := escaper.Replace(cd.Value)

		if cd.Description != "" {
			line += ":" + cd.Description
		}

		res = append(res, line)
	}

	return res
}

// bashLines formats the candidates for COMPREPLY. Bash has no notion of
// description, they are added to the values when bash only displays them.
func bashLines(c Completion, assign, replaced string, quote rune, listing bool) []string {
	var (
		res   []string
		width int

		cds   = printableCandidates(c)
		files = c.Files || c.Dirs
	)

	// Bash quotes the candidates on its own when it handles files, but not all
	// the special characters nor in all its versions.
	if files {
		cds = slices.DeleteFunc(
			cds,
			func(cd Candidate) bool { return escapeWord(cd.Value, 0) != cd.Value },
		)
	}

	for i, cd := range cds {
		cds[i].Value = escapeWord(
			strings.TrimPrefix(assign+cd.Value, replaced),
			quote,
		)

		width = max(width, utf8.RuneCountInString(cds[i].Value))
	}

	for _, cd := range cds {
		line := cd.Value

		if listing && !files && len(cds) > 1 && cd.Description != "" {
			line = fmt.Sprintf("%-*s  (%s)", width, line, cd.Description)
		}

		res = append(res, line)
	}

	return res
}

// printableCandidates returns the candidates fitting on a single line.
func printableCandidates(c Completion) []Candidate {
	var res []Candidate

	for _, cd := range c.Candidates {
		if cd.Value == "" || strings.ContainsFunc(cd.Value, unicode.IsControl) {
			continue
		}

		cd.Description = strings.Join(strings.Fields(cd.Description), " ")
		res = append(res, cd)
	}

	return res
}

// replacedPrefix returns the part of word that is kept by bash. It splits the
// words on more characters than the spaces (e.g. = and :) and only replaces
// the last part.
func replacedPrefix(word, replaced string, quote rune) string {
	if quote != 0 {
		replaced = string(quote) + replaced
	}

	ws, _ := splitLine(replaced)
	replaced = ws[len(ws)-1]

	prefix, ok := strings.CutSuffix(word, replaced)

	if !ok {
		return ""
	}

	return prefix
}

var (
	singleQuoteEscaper = strings.NewReplacer(`'`, `'\''`)
	doubleQuoteEscaper = strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		"$", `\$`,
		"`", "\\`",
	)
)

// escapeWord escapes the special characters of v, given the quote opened before
// it. The quote is 0 if there is none.
func escapeWord(v string, quote rune) string {
	switch quote {
	case '\'':
		return singleQuoteEscaper.Replace(v)
	case '"':
		return doubleQuoteEscaper.Replace(v)
	}

	var b strings.Builder

	for _, r := range v {
		if r < utf8.RuneSelf && !unicode.IsLetter(r) && !unicode.IsDigit(r) &&
			!strings.ContainsRune("_@%+=:,./-", r) {
			b.WriteByte('\\')
		}

		b.WriteRune(r)
	}

	return b.String()
}

// splitLine splits a command line into words and removes their quotes, the
// expansions are left untouched. The last word is the one under the cursor, it
// is empty when the line ends with a space. The returned rune is the quote left
// open by this word, 0 if there is none.
func splitLine(line string) ([]string, rune) {
	var (
		words   []string
		word    strings.Builder
		quote   rune
		escaped bool
		started bool
	)

	for _, r := range line {
		switch {
		case escaped:
			escaped = false

			if quote == '"' && !strings.ContainsRune("\"\\$`\n", r) {
				word.WriteByte('\\')
			}

			if r != '\n' {
				word.WriteRune(r)
			}
		case r == '\\' && quote != '\'':
			escaped = true
			started = true
		case r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote = r
			started = true
		case unicode.IsSpace(r):
			if started {
				words = append(words, word.String())
			}

			word.Reset()

			started = false
		default:
			word.WriteRune(r)

			started = true
		}
	}

	return append(words, word.String()), quote
}
