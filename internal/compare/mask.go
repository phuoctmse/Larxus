package compare

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	masked            = "***"
	shortestMaskedLen = 4
	encodedByteLen    = len("%20")
	listSeparators    = ",;|\"' \t\r\n"
)

var sensitiveName = regexp.MustCompile(
	`(?i)pass|secret|token|key|cred|auth|dsn|conn|url|uri|pwd|salt|cert|private`)

var (
	encodedByte = regexp.MustCompile(`%[0-9a-fA-F]{2}`)
	urlStart    = regexp.MustCompile(`^//|://`)
	nextURL     = regexp.MustCompile(`[` + listSeparators + `][a-zA-Z][a-zA-Z0-9+.-]*://`)
)

func newMasker(env []string) func(string) string {
	hidden := map[string]int{}
	hide := func(secret string, sensitive bool) {
		hidden[secret] = len(decoded(secret))
		for _, line := range maskedLines(secret, sensitive) {
			hidden[line] = len(decoded(line))
		}
	}

	for _, variable := range env {
		name, value, ok := strings.Cut(variable, "=")
		sensitive := sensitiveName.MatchString(name)

		if !ok || value == "" || (harmless(value) && !sensitive) {
			continue
		}

		hide(value, sensitive)

		for _, password := range urlPasswords(value) {
			hide(password, true)
			hide(decoded(password), true)
			hide(decoded(strings.ReplaceAll(password, "+", " ")), true)
		}
	}

	longestFirst := make([]string, 0, len(hidden))
	for value := range hidden {
		longestFirst = append(longestFirst, value)
	}

	slices.SortFunc(longestFirst, func(a, b string) int {
		return cmp.Or(hidden[b]-hidden[a], len(b)-len(a))
	})

	return func(text string) string {
		for _, value := range longestFirst {
			text = withoutSecret(text, value)
		}

		return text
	}
}

func withoutSecret(text, secret string) string {
	var result strings.Builder

	for text != "" {
		if length := spelledLen(text, secret); length > 0 {
			result.WriteString(masked)

			text = text[length:]
		} else {
			result.WriteByte(text[0])

			text = text[1:]
		}
	}

	return result.String()
}

func spelledLen(text, secret string) int {
	rest := text

	for _, char := range []byte(secret) {
		switch {
		case startsEncoded(rest, char):
			rest = rest[encodedByteLen:]
		case rest != "" && (rest[0] == char || rest[0] == '+' && char == ' '):
			rest = rest[1:]
		case strings.HasPrefix(text, secret):
			return len(secret)
		default:
			return 0
		}
	}

	return len(text) - len(rest)
}

func startsEncoded(text string, char byte) bool {
	if len(text) < encodedByteLen || text[0] != '%' {
		return false
	}

	code, err := strconv.ParseUint(text[1:encodedByteLen], 16, 8)

	return err == nil && code == uint64(char)
}

func decoded(text string) string {
	return encodedByte.ReplaceAllStringFunc(text, func(encoded string) string {
		char, err := url.PathUnescape(encoded)
		if err != nil {
			return encoded
		}

		return char
	})
}

func maskedLines(value string, sensitive bool) []string {
	var lines []string

	for untrimmed := range strings.Lines(value) {
		line := strings.TrimSpace(untrimmed)
		if len(line) >= shortestMaskedLen && (sensitive || !harmless(line)) {
			lines = append(lines, line)
		}
	}

	return lines
}

func urlPasswords(value string) []string {
	var passwords []string

	for _, start := range urlStart.FindAllStringIndex(value, -1) {
		rest := value[start[1]:]
		if next := nextURL.FindStringIndex(rest); next != nil {
			rest = rest[:next[0]]
		}

		passwords = append(passwords, passwordsBeforeAt(rest)...)
	}

	return passwords
}

func passwordsBeforeAt(rest string) []string {
	var passwords []string

	likelyEnd, previous := passwordEnd(rest), 0

	for at, char := range rest {
		if char != '@' {
			continue
		}

		_, password, _ := strings.Cut(rest[:at], ":")
		if password != "" && (at >= likelyEnd || len(password) >= shortestMaskedLen) {
			passwords = append(passwords, password)
		}

		if separator := strings.IndexAny(rest[previous:at], listSeparators); separator >= 0 {
			_, password, _ = strings.Cut(rest[previous+separator:at], ":")
			if len(password) >= shortestMaskedLen {
				passwords = append(passwords, password)
			}
		}

		previous = at + 1
	}

	return passwords
}

func passwordEnd(rest string) int {
	authority := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		authority = rest[:end]
	}

	colon, last := strings.Index(rest, ":"), strings.LastIndex(authority, "@")
	if colon < 0 || last > colon {
		return last
	}

	return colon + strings.Index(rest[colon:], "@")
}

func harmless(value string) bool {
	if len(value) < shortestMaskedLen {
		return true
	}

	if _, err := strconv.ParseFloat(value, 64); err == nil {
		return true
	}

	_, err := strconv.ParseBool(value)

	return err == nil
}
