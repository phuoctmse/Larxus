package compare

import (
	"fmt"
	"slices"
	"strings"
)

func (p Probe) answerLike(first Probe) string {
	if first.Stdout == "" {
		return p.Output
	}

	return p.Stdout
}

func (p Probe) linesLike(first Probe) []string {
	return trimmedLines(p.answerLike(first))
}

func trimmedLines(text string) []string {
	var lines []string

	for line := range strings.Lines(text) {
		lines = append(lines, strings.TrimSpace(line))
	}

	return lines
}

func (p Probe) showsSameAs(first Probe) bool {
	return p.answerLike(first) == first.answerLike(first)
}

func (p Probe) showsSameLinesAs(first Probe) bool {
	lines, firstLines := p.linesLike(first), first.linesLike(first)

	return len(lines) == len(firstLines) && len(withoutEach(firstLines, lines)) == 0
}

func (p Probe) rearranged(first Probe) string {
	switch {
	case p.showsSameAs(first) || !p.showsSameLinesAs(first):
		return ""
	case slices.Equal(p.linesLike(first), first.linesLike(first)):
		return "with other white space around them"
	default:
		return "in another order"
	}
}

func (c Check) notingEmptyAnswers(answers ...Probe) Check {
	if c.Status != OK && c.Status != Note {
		return c
	}

	for _, answer := range answers {
		if !answer.Ran || answer.Output != "" {
			return c
		}
	}

	c.Detail += "; -read printed nothing, so only its exit code was compared"

	return c
}

func (p Probe) newWarning(first Probe) string {
	if p.Stderr == first.Stderr || (p.Stdout == "" && first.Stdout == "") {
		return ""
	}

	return firstLine(p.Stderr)
}

func (p Probe) printsOnlyStderr(first Probe) bool {
	return first.Stdout == "" && p.Stdout == "" && p.Output != ""
}

func (f Facts) lostOnStderrAlone(read Probe) bool {
	return read.printsOnlyStderr(f.Read) && len(withoutEach(f.Read.linesLike(f.Read), read.linesLike(f.Read))) > 0
}

func (f Facts) warningNeverPrinted(read Probe) string {
	known := slices.Concat(trimmedLines(f.Read.Stderr), trimmedLines(f.ReadAgain.Stderr))

	for _, line := range trimmedLines(read.Stderr) {
		if line != "" && !slices.Contains(known, line) {
			return line
		}
	}

	return ""
}

func withoutEach(lines, removed []string) []string {
	left := map[string]int{}
	for _, line := range removed {
		left[line]++
	}

	var rest []string

	for _, line := range lines {
		if left[line] > 0 {
			left[line]--
		} else {
			rest = append(rest, line)
		}
	}

	return rest
}

const (
	oldAnswer   = "the old answer"
	firstAnswer = "the first answer"
)

const maxShownRunes = 100

func lostLine(oldLines, newLines []string, answer string, mask func(string) string) string {
	missing := withoutEach(oldLines, newLines)
	if len(missing) == 0 {
		return ""
	}

	var lines, names []string

	verb := "are missing"

	for _, line := range missing {
		if slices.Contains(lines, line) {
			continue
		}

		lines = append(lines, line)
		name := clipped(mask(shown(line)))

		if count := countOf(line, newLines); count > 0 {
			verb = "are missing or come less often"
			name += fmt.Sprintf(" (%d instead of %d times)", count, countOf(line, oldLines))
		}

		names = append(names, name)
	}

	if len(lines) > 1 {
		return fmt.Sprintf("these lines of %s %s: %s", answer, verb, strings.Join(shorten(names), " | "))
	}

	name := clipped(mask(shown(lines[0])))
	if count := countOf(lines[0], newLines); count > 0 {
		return fmt.Sprintf("it prints this line of %s less often, %d instead of %d times: %s",
			answer, count, countOf(lines[0], oldLines), name)
	}

	return fmt.Sprintf("this line of %s is missing: %s", answer, name)
}

func lostOnStderr(oldRead, newRead Probe, mask func(string) string) string {
	if !newRead.printsOnlyStderr(oldRead) {
		return ""
	}

	loss := lostLine(oldRead.linesLike(oldRead), newRead.linesLike(oldRead), oldAnswer, mask)
	if loss == "" {
		return ""
	}

	return "; " + loss
}

func clipped(line string) string {
	runes := []rune(line)
	if len(runes) <= maxShownRunes {
		return line
	}

	return string(runes[:maxShownRunes]) + "..."
}

func countOf(line string, lines []string) int {
	count := 0

	for _, other := range lines {
		if other == line {
			count++
		}
	}

	return count
}
