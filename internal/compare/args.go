package compare

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

type splitter struct {
	words         []string
	word          strings.Builder
	quote         rune
	open, escaped bool
	literal       bool
	operator      string
}

func Split(command string) ([]string, error) {
	var state splitter

	for _, char := range command {
		state.add(char)
	}

	if state.quote != 0 || state.escaped {
		return nil, errors.New("unfinished quote or escape")
	}

	state.endWord()

	if state.operator != "" {
		return nil, fmt.Errorf("%s needs a shell, and this command runs without one; "+
			"write the whole command as sh -c '...', or quote %[1]s to pass it on as an argument", state.operator)
	}

	return state.words, nil
}

func (s *splitter) add(char rune) {
	switch {
	case s.escaped:
		s.word.WriteRune(char)
		s.escaped = false
	case char == '\\' && s.quote != '\'':
		s.escaped, s.open, s.literal = true, true, true
	case s.quote != 0 && char == s.quote:
		s.quote = 0
	case s.quote != 0:
		s.word.WriteRune(char)
	case char == '\'' || char == '"':
		s.quote, s.open, s.literal = char, true, true
	case char == ' ' || char == '\t' || char == '\r' || char == '\n':
		s.endWord()
	default:
		s.word.WriteRune(char)
		s.open = true
	}
}

func (s *splitter) endWord() {
	if !s.open {
		return
	}

	word := s.word.String()
	if s.operator == "" && !s.literal && isShellOperator(word) {
		s.operator = word
	}

	s.words = append(s.words, word)
	s.word.Reset()
	s.open, s.literal = false, false
}

func isShellOperator(word string) bool {
	switch word {
	case "&&", "||", "|", "|&", ";", "&", "<", ">", ">>", "1>", "2>", "2>>", "&>", "2>&1", ">&2":
		return true
	default:
		return false
	}
}

func CheckVolume(volume string) error {
	if strings.Contains(volume, ":") {
		return fmt.Errorf("-v %s: give only the path inside the container; "+
			"larxus never mounts host folders or existing volumes, it uses temporary ones", volume)
	}

	if !path.IsAbs(volume) || path.Clean(volume) == "/" {
		return fmt.Errorf("-v %s: must be an absolute path inside the container, such as /data", volume)
	}

	return nil
}
