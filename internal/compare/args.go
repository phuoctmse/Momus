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

	return state.words, nil
}

func (s *splitter) add(char rune) {
	switch {
	case s.escaped:
		s.word.WriteRune(char)
		s.escaped = false
	case char == '\\' && s.quote != '\'':
		s.escaped, s.open = true, true
	case s.quote != 0 && char == s.quote:
		s.quote = 0
	case s.quote != 0:
		s.word.WriteRune(char)
	case char == '\'' || char == '"':
		s.quote, s.open = char, true
	case char == ' ' || char == '\t' || char == '\n':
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

	s.words = append(s.words, s.word.String())
	s.word.Reset()
	s.open = false
}

func CheckVolume(volume string) error {
	if strings.Contains(volume, ":") {
		return fmt.Errorf("-v %s: give only the path inside the container; "+
			"momus never mounts host folders or existing volumes, it uses temporary ones", volume)
	}

	if !path.IsAbs(volume) || path.Clean(volume) == "/" {
		return fmt.Errorf("-v %s: must be an absolute path inside the container, such as /data", volume)
	}

	return nil
}
