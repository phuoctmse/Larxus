package compare

import (
	"regexp"
	"slices"
	"strings"
)

const (
	shellVariable = `\$(?:[A-Za-z]\w*|\{[A-Za-z]\w*\})`
	shellPlain    = `[\w\pL./:,=+@%-]|` + shellVariable + `|"(?:[^"$\\\x60]|\\[^$\x60]|` + shellVariable + `)*"`
	shellWord     = `2>&1|>/dev/null|(?:` + shellPlain + `|'[^']*')+`
	shellValue    = `(?:` + shellPlain + `|'[^'$\x60]*')`
	shellCommand  = `(?:` + shellWord + `)(?:[ \t]+(?:` + shellWord + `))*`
	shellJoin     = `&&|[;|\n]`
	shellAssigns  = `[A-Za-z_]\w*=` + shellValue + `*`
)

const timesACommand = "time"

var (
	simpleScript = regexp.MustCompile(`^[ \t\n]*` + shellCommand +
		`(?:[ \t]*(?:` + shellJoin + `)[ \t\n]*` + shellCommand + `)*[ \t]*;?[ \t\n]*$`)
	shellPart     = regexp.MustCompile(shellWord + `|` + shellJoin)
	storesNothing = regexp.MustCompile(`^(?:echo(?: |$)|set(?: (?:` + optionLetters + `|` + optionName + `))*$)`)
	changesLookup = regexp.MustCompile(`^(?:` + shellAssigns + `(?: ` + shellAssigns + `)*|` +
		`(?:cd|export)(?: (?:2>&1|>/dev/null|` + shellValue + `+))*)$`)
	beforeAProgram = regexp.MustCompile(`^(?:` + shellAssigns + ` )*(?:(?:exec|command) )?`)
)

func onlyMisses(script string, missing []string) bool {
	if !simpleScript.MatchString(script) {
		return false
	}

	var programs []string

	prefixed := false

	for _, command := range commandsIn(script) {
		prefix := beforeAProgram.FindString(command)
		program, _, _ := strings.Cut(command[len(prefix):], " ")

		switch {
		case storesNothing.MatchString(command):
		case changesLookup.MatchString(command):
			if len(programs) > 0 {
				return false
			}
		case program == timesACommand || !slices.Contains(missing, program):
			return false
		default:
			programs = append(programs, program)
			prefixed = prefixed || prefix != ""
		}
	}

	return slices.Contains(programs, missing[len(missing)-1]) && (!prefixed || len(programs) == 1)
}

func commandsIn(script string) []string {
	commands := []string{""}

	for _, part := range shellPart.FindAllString(script, -1) {
		switch part {
		case "&&", ";", "|", "\n":
			commands = append(commands, "")
		default:
			last := len(commands) - 1
			commands[last] = strings.TrimPrefix(commands[last]+" "+part, " ")
		}
	}

	return slices.DeleteFunc(commands, func(command string) bool { return command == "" })
}
