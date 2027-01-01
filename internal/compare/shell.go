package compare

import (
	"cmp"
	"path"
	"regexp"
	"strings"

	"github.com/phuoctmse/larxus/internal/engine"
)

const exitCommandNotFound = 127

const (
	optionLetters = `[-+][a-hjl-zA-Z]+`
	optionName    = `allexport|errexit|errtrace|functrace|noglob|nounset|pipefail|posix|verbose|xtrace`
)

var (
	shellNotFound = regexp.MustCompile(
		`^(?:(?:exec|eval): )?(?:(?:line )?\d+: )?(?:(?:exec|eval): )?([^:\s]+): (?:command )?not found$`)
	shellOptions    = regexp.MustCompile(`^` + optionLetters + `$`)
	shellOptionName = regexp.MustCompile(`^(?:` + optionName + `)$`)
)

func missingInShell(argv []string, result engine.ExecResult) bool {
	call := shellCallIn(argv)
	if result.Code != exitCommandNotFound || call.script == "" {
		return false
	}

	return onlyMisses(call.script, call.missingPrograms(cmp.Or(result.Stderr, result.Stdout)))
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
	if len(argv) == 0 || !isShell(argv[0]) {
		return shellCall{}
	}

	speaker, rest := argv[0], argv[1:]
	hasCommand := false

	for len(rest) > 0 && shellOptions.MatchString(rest[0]) {
		hasCommand = hasCommand || isCommandOption(rest[0])
		needsName := strings.Contains(rest[0], "o")
		rest = rest[1:]

		if needsName && len(rest) > 0 && shellOptionName.MatchString(rest[0]) {
			rest = rest[1:]
		}
	}

	switch {
	case !hasCommand || len(rest) == 0:
		return shellCall{}
	case len(rest) == 1:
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
	return strings.HasPrefix(word, "-") && strings.Contains(word, "c")
}
