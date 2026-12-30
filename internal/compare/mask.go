package compare

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	masked            = "***"
	shortestMaskedLen = 4
	longestShownStart = 8
	encodedByteLen    = len("%20")
	listSeparators    = ",;|\"' \t\r\n"
	digits            = "0123456789"
)

var (
	secretName   = regexp.MustCompile(`(?i)pass|secret|token|key|cred|auth|pwd|salt|cert|private`)
	locationName = regexp.MustCompile(`(?i)dsn|conn|url|uri`)
	pathName     = regexp.MustCompile(`(?i)(?:file|path|dir)$`)
	keyName      = regexp.MustCompile(`(?i)key|cert`)
	passwordName = regexp.MustCompile(`(?i)pass|pwd|secret|token|salt`)
)

var (
	plainFolders = regexp.MustCompile(`^/(?:[a-z]+/)+`)

	encodedByte = regexp.MustCompile(`%[0-9a-fA-F]{2}`)
	urlStart    = regexp.MustCompile(`^//|://`)
	nextURL     = regexp.MustCompile(`[` + listSeparators + `][a-zA-Z][a-zA-Z0-9+.-]*://`)

	passwordParameter = regexp.MustCompile(
		`(?is)((?:password|passwd|pwd|secret|token)(?:=|[ \t]+=[ \t]*))` +
			`(?:(\\*")(?:\\""\w|""|\\.?|[^"\\])+|(\\*')(?:\\''\w|''|\\.?|[^'\\])+|(?:\\[ \t]|["']\w|[^\s&;"'])+)`)
	escapedChar  = regexp.MustCompile(`\\([\\'" \t])`)
	doubledQuote = regexp.MustCompile(`(')'|(")"`)
	userPassword = regexp.MustCompile(`(?s)^[^:@/]*:(?:(/?[^/].*)@[\w.+-]*\(|([^/].*)@/)`)
)

type masker map[string]hiding

type hiding struct {
	whole, start, tellingStart bool

	folderLen int
}

func newMasker(env []string) func(string) string {
	hidden := masker{}

	for _, variable := range env {
		if name, value, ok := strings.Cut(variable, "="); ok && value != "" {
			hidden.add(name, value)
		}
	}

	return hidden.mask
}

func (m masker) add(name, value string) {
	sensitive := secretName.MatchString(name) || locationName.MatchString(name)

	if harmless(value) && !sensitive {
		return
	}

	m.hide(value, sensitive)

	passwords := slices.Concat(urlPasswords(value), connectionPasswords(value))
	for _, password := range passwords {
		for _, spelling := range []string{
			password.text, decoded(password.text), decoded(strings.ReplaceAll(password.text, "+", " ")),
		} {
			m.hide(spelling, true)

			if !password.mayHoldHost {
				m.hideStart(spelling, true, "")
			}
		}
	}

	m.hideStartOfValue(name, value, len(passwords) > 0)
}

func (m masker) hideStartOfValue(name, value string, holdsPassword bool) {
	secret, isPath := secretName.MatchString(name), value[0] == '/' && pathName.MatchString(name)
	_, address, isURL := strings.Cut(value, "://")
	folder := ""

	if keyName.MatchString(name) && !passwordName.MatchString(name) {
		folder = plainFolders.FindString(value)
	}

	switch {
	case isURL && !holdsPassword:
		if path := strings.IndexAny(address, "/?#"); path >= 0 {
			m.hideStart(address[path:], false, "")
		}
	case !isURL && (secret || !holdsPassword):
		m.hideStart(value, secret && !isPath, folder)
	default:
	}
}

func (m masker) hide(value string, sensitive bool) {
	for _, part := range append(maskedLines(value, sensitive), value) {
		how := m[part]
		how.whole = true
		m[part] = how
	}
}

func (m masker) hideStart(value string, ordinaryToo bool, folder string) {
	for _, part := range append(maskedLines(value, true), value) {
		folderLen := 0
		if strings.HasPrefix(part, folder) {
			folderLen = len(folder)
		}

		how := m[part]
		if ordinaryToo && (!how.start || folderLen < how.folderLen) {
			how.folderLen = folderLen
		}

		how.tellingStart = true
		how.start = how.start || ordinaryToo
		m[part] = how
	}
}

func (m masker) mask(text string) string {
	whole, ends := make([]int, len(text)), make([]int, len(text))

	for secret, how := range m {
		for at := range len(text) {
			length, isWhole := how.hiddenLen(text, at, secret)
			if length > 0 {
				ends[at] = max(ends[at], at+length)
			}

			if isWhole {
				whole[at] = max(whole[at], at+length)
			}
		}
	}

	for _, printed := range []string{text, withoutHidden(text, whole, blank), withoutHidden(text, ends, blank)} {
		hideParameters(printed, ends)
	}

	return withoutHidden(text, ends, func(int) string { return masked })
}

func blank(length int) string { return strings.Repeat("*", length) }

func hideParameters(text string, ends []int) {
	lineStart := 0

	for line := range strings.SplitSeq(text, "\n") {
		for _, found := range passwordParameter.FindAllStringSubmatchIndex(line, -1) {
			at := lineStart + max(found[3], found[5], found[7])
			ends[at] = max(ends[at], lineStart+found[1])
		}

		lineStart += len(line) + 1
	}
}

func withoutHidden(text string, ends []int, replacement func(length int) string) string {
	var result strings.Builder

	for at := 0; at < len(text); {
		start, end := at, ends[at]
		if end <= at {
			result.WriteByte(text[at])

			at++

			continue
		}

		for at++; at < end; at++ {
			end = max(end, ends[at])
		}

		result.WriteString(replacement(end - start))
	}

	return result.String()
}

func withoutStart(rest, secret string) (string, int) {
	for i, char := range []byte(secret) {
		switch {
		case startsEncoded(rest, char):
			rest = rest[encodedByteLen:]
		case rest != "" && (rest[0] == char || rest[0] == '+' && char == ' '):
			rest = rest[1:]
		default:
			return rest, i
		}
	}

	return rest, len(secret)
}

func (h hiding) hiddenLen(text string, at int, secret string) (int, bool) {
	rest := text[at:]
	after, matched := withoutStart(rest, secret)
	length := len(rest) - len(after)

	if same := sameStart(rest, secret); matched < len(secret) && (same >= length || same == len(secret)) {
		length, matched = same, same
	}

	switch {
	case length == 0:
		return 0, false
	case matched == len(secret) && h.whole:
		return length, true
	case matched < len(secret):
		length += cutEncodedLen(rest[length:], secret[matched])
	default:
	}

	if !h.hidesStart(secret[:matched], len(secret), standsAlone(text, at, at+length)) {
		return 0, false
	}

	for length < len(rest) && !utf8.RuneStart(rest[length]) {
		length--
	}

	return length, false
}

func sameStart(text, secret string) int {
	same := 0
	for same < min(len(text), len(secret)) && text[same] == secret[same] {
		same++
	}

	return same
}

func standsAlone(text string, start, end int) bool {
	return (start == 0 || !isLetterOrDigit(rune(text[start-1]))) &&
		(end == len(text) || !isLetterOrDigit(rune(text[end])))
}

func cutEncodedLen(text string, char byte) int {
	if !strings.HasPrefix(text, "%") {
		return 0
	}

	encoded := fmt.Sprintf("%%%02X", char)

	for length := encodedByteLen - 1; length > 0; length-- {
		if len(text) >= length && strings.EqualFold(text[:length], encoded[:length]) {
			return length
		}
	}

	return 0
}

func (h hiding) hidesStart(start string, secretLen int, alone bool) bool {
	start, secretLen = start[min(h.folderLen, len(start)):], secretLen-h.folderLen

	switch {
	case h.start && len(start) > longestShownStart:
		return true
	case h.start:
		return alone && len(start) >= max(shortestMaskedLen, (secretLen+1)/2) && mixesLettersAndDigits(start)
	default:
		return h.tellingStart && len(start) > longestShownStart && hasTellingRun(start)
	}
}

func hasTellingRun(text string) bool {
	runs := strings.FieldsFunc(text, func(char rune) bool { return !isLetterOrDigit(char) })

	return slices.ContainsFunc(runs, func(run string) bool {
		return len(run) > longestShownStart && mixesLettersAndDigits(run)
	})
}

func mixesLettersAndDigits(text string) bool {
	return strings.ContainsAny(text, digits) &&
		strings.ContainsFunc(text, func(char rune) bool { return isLetterOrDigit(char) && !isDigit(char) })
}

func isLetterOrDigit(char rune) bool {
	return isDigit(char) || 'a' <= char && char <= 'z' || 'A' <= char && char <= 'Z'
}

func isDigit(char rune) bool { return '0' <= char && char <= '9' }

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

type password struct {
	text        string
	mayHoldHost bool
}

func urlPasswords(value string) []password {
	var passwords []password

	for _, start := range urlStart.FindAllStringIndex(value, -1) {
		rest := value[start[1]:]
		if next := nextURL.FindStringIndex(rest); next != nil {
			rest = rest[:next[0]]
		}

		passwords = append(passwords, passwordsBeforeAt(rest)...)
	}

	return passwords
}

func passwordsBeforeAt(rest string) []password {
	var passwords []password

	likelyEnd, previous, isList := passwordEnd(rest), 0, false

	for at, char := range rest {
		if char != '@' {
			continue
		}

		if separator := strings.IndexAny(rest[previous:at], listSeparators); separator >= 0 {
			_, text, _ := strings.Cut(rest[previous+separator:at], ":")
			if len(text) >= shortestMaskedLen {
				passwords = append(passwords, password{text: text})
				isList = isList || previous > 0
			}
		}

		_, text, _ := strings.Cut(rest[:at], ":")
		if text != "" && (at >= likelyEnd || len(text) >= shortestMaskedLen) {
			passwords = append(passwords, password{text: text, mayHoldHost: isList || at > likelyEnd})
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

	switch {
	case last > colon:
		return last
	case colon < 0 || colon > len(authority):
		return len(rest)
	default:
		return colon + strings.Index(rest[colon:], "@")
	}
}

func connectionPasswords(value string) []password {
	var passwords []password

	if found := userPassword.FindStringSubmatch(value); found != nil {
		passwords = append(passwords, password{text: found[1] + found[2]})
	}

	for _, found := range passwordParameter.FindAllStringSubmatch(value, -1) {
		text := strings.TrimPrefix(found[0], found[1]+found[2]+found[3])
		if _, err := strconv.ParseBool(text); err == nil || len(text) < shortestMaskedLen {
			continue
		}

		passwords = append(passwords, password{text: text},
			password{text: escapedChar.ReplaceAllString(text, "${1}")},
			password{text: doubledQuote.ReplaceAllString(text, "${1}${2}")})
	}

	return passwords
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
