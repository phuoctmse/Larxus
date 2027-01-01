package compare

import (
	"regexp"
	"slices"
	"strings"
)

const (
	shellVariable = `\$(?:[\w@*#?!$-]|\{[^}$\x60]*\})`
	shellQuoted   = `'[^']*'|"(?:[^"$\\\x60]|\\.|` + shellVariable + `)*"`
	shellPlain    = `[^\s;&|()<>'"$\\\x60]|\\[^\n]`
	shellWord     = `(?:` + shellPlain + `|` + shellQuoted + `|` + shellVariable + `)+`
)

const (
	blankOrComment = `[ \t\r]+|\\\n|#[^\n]*`
	storesNothing  = `[0-9]*>&[0-9-]|(?:&|[0-9]*)>>?[ \t]*/dev/null\b`
	storesOutput   = `(?:&|[0-9]*<?)>[>|&]?`
	readsInput     = `[0-9]*<&?`
	opensCommand   = `(?:[A-Za-z_]\w*="?\$)?\(`
	endsCommand    = `[;&|\n]|\)"?`
)

const (
	newLookup = "cd"
	newFile   = ">"
)

var (
	shellAssignment = regexp.MustCompile(`^[A-Za-z_]\w*\+?=`)
	shellQuotes     = regexp.MustCompile(`'([^']*)'|"([^"]*)"`)
	shellToken      = regexp.MustCompile(`(?s)^(?:` + blankOrComment + `|` + storesNothing + `|(` + storesOutput +
		`)|` + readsInput + `|(` + opensCommand + `)|(` + endsCommand + `)|(` + shellWord + `))`)
)

func nothingRanBefore(script string, missing []string) bool {
	programs, known := programsIn(script)
	if !known {
		return false
	}

	for len(programs) > 0 && programs[0] == newLookup {
		programs = programs[1:]
	}

	last := missing[len(missing)-1]
	if !slices.Contains(programs, last) {
		return len(programs) == 1 && strings.HasPrefix(programs[0], "$")
	}

	for programs[len(programs)-1] != last {
		programs = programs[:len(programs)-1]
	}

	return !slices.ContainsFunc(programs, func(program string) bool { return !slices.Contains(missing, program) })
}

type scriptReader struct {
	programs, words []string
	stores          bool
}

func programsIn(script string) ([]string, bool) {
	var reader scriptReader

	for script != "" {
		token := shellToken.FindStringSubmatch(script)
		if token == nil || !reader.take(token[1], token[2], token[3], token[4]) {
			return nil, false
		}

		script = script[len(token[0]):]
	}

	known := reader.endCommand()

	return reader.programs, known
}

func (r *scriptReader) take(stores, opens, ends, word string) bool {
	switch {
	case stores != "":
		r.stores = true
	case word != "":
		r.words = append(r.words, word)
	case opens != "" && len(withoutPrefixes(r.words)) > 0:
		return false
	case opens != "" || ends != "":
		return r.endCommand()
	}

	return true
}

func (r *scriptReader) endCommand() bool {
	programs, known := programsOf(r.words)
	r.programs = append(r.programs, programs...)

	if slices.ContainsFunc(r.words, changesLookup) {
		r.programs = append(r.programs, newLookup)
	}

	if r.stores {
		r.programs = append(r.programs, newFile)
	}

	r.words, r.stores = nil, false

	return known
}

func programsOf(words []string) ([]string, bool) {
	words = withoutPrefixes(words)
	if len(words) == 0 {
		return nil, true
	}

	name := withoutQuotes(words[0])

	switch {
	case storesNoData(name):
		return nil, true
	case name == "eval":
		return programsInQuoted(strings.Join(words[1:], " "))
	case isShell(name):
		if script := shellCallIn(words).script; script != "" {
			return programsInQuoted(script)
		}
	}

	return []string{name}, true
}

func programsInQuoted(script string) ([]string, bool) {
	if strings.ContainsAny(script, "$\\`") {
		return nil, false
	}

	return programsIn(withoutQuotes(script))
}

func withoutQuotes(word string) string { return shellQuotes.ReplaceAllString(word, "$1$2") }

func withoutPrefixes(words []string) []string {
	for len(words) > 0 && (shellAssignment.MatchString(words[0]) || comesBeforeACommand(words[0])) {
		words = words[1:]
	}

	return words
}

func comesBeforeACommand(word string) bool {
	switch word {
	case "exec", "command", "!", "{", "}", "if", "then", "else", "elif", "fi":
		return true
	default:
		return false
	}
}

func storesNoData(command string) bool {
	switch command {
	case ":", "true", "false", "cd", "pwd", "echo", "printf", "test", "[", "[[", "read", "shift",
		"set", "unset", "export", "readonly", "umask", "ulimit", "exit":
		return true
	default:
		return false
	}
}

func changesLookup(word string) bool { return word == "cd" || strings.HasPrefix(word, "PATH") }
