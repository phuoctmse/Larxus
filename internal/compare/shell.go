package compare

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/phuoctmse/larxus/internal/engine"
)

const exitCommandNotFound = 127

const betweenShellWords = " \t\r\n;&|()<>{}'\"`$=!\\"

var shellNotFound = regexp.MustCompile(
	`^(?:(?:exec|eval): )?(?:(?:line )?\d+: )?(?:(?:exec|eval): )?([^:\s]+): (?:command )?not found$`)

func missingInShell(argv []string, result engine.ExecResult) bool {
	call := shellCallIn(argv)
	if result.Code != exitCommandNotFound || call.script == "" {
		return false
	}

	missing := call.missingPrograms(cmp.Or(result.Stderr, result.Stdout))
	last := missing[len(missing)-1]

	return slices.Contains(shellWords(call.script), last) && nothingRanBefore(call.script, missing)
}

type shellCall struct{ speaker, script string }

func (c shellCall) missingPrograms(output string) []string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	programs := make([]string, len(lines))

	for i, line := range lines {
		message, isShell := strings.CutPrefix(strings.TrimSpace(line), c.speaker+": ")
		if found := shellNotFound.FindStringSubmatch(message); isShell && found != nil {
			programs[i] = found[1]
		}
	}

	return programs
}

func shellCallIn(argv []string) shellCall {
	shell := slices.IndexFunc(argv, isShell)
	if shell < 0 {
		return shellCall{}
	}

	speaker, rest := argv[shell], argv[shell+1:]

	option := slices.IndexFunc(rest, isCommandOption)
	if option < 0 {
		return shellCall{}
	}

	rest = rest[option+1:]
	for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
		rest = rest[1:]
	}

	switch len(rest) {
	case 0:
		return shellCall{}
	case 1:
		return shellCall{speaker, rest[0]}
	default:
		return shellCall{rest[1], rest[0]}
	}
}

func isShell(word string) bool {
	switch path.Base(word) {
	case "sh", "ash", "dash", "bash":
		return true
	default:
		return false
	}
}

func isCommandOption(word string) bool {
	return strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") && strings.Contains(word, "c")
}

func shellWords(script string) []string {
	return strings.FieldsFunc(script, func(char rune) bool { return strings.ContainsRune(betweenShellWords, char) })
}
