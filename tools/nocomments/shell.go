package nocomments

import "strings"

const shellWordStart = " \t\n;&|()`"

type heredoc struct {
	delimiter string
	tabs      bool
}

type shell struct {
	cursor

	pending     []heredoc
	afterEscape int
}

func shellComments(source string) []int {
	state := &shell{text: source}
	if state.at("#!") {
		state.skipToLineEnd()
	}

	for !state.done() {
		state.code("")
	}

	return state.comments
}

func (s *shell) code(end string) {
	for !s.done() {
		switch {
		case end != "" && s.take(end):
			return
		case s.at("#") && s.previousIn(shellWordStart) && s.position != s.afterEscape:
			s.lineComment()
		case s.take("\n"):
			s.skipHeredocs()
		case s.at("<<"):
			s.redirection()
		case s.take("$'"):
			s.skipQuoted("'")
		case s.take("'"):
			s.skipPast("'")
		case s.take(`"`):
			s.quoted()
		case s.take("(("):
			s.arithmetic()
		case s.take("("):
			s.code(")")
		default:
			s.expansion()
		}
	}
}

func (s *shell) expansion() {
	switch {
	case s.take(`\`):
		s.position++
		s.afterEscape = s.position
	case s.take("$(("):
		s.arithmetic()
	case s.take("$("):
		s.code(")")
	case s.take("${"):
		s.parameter()
	default:
		s.position++
	}
}

func (s *shell) quoted() {
	for !s.done() && !s.take(`"`) {
		s.expansion()
	}
}

func (s *shell) parameter() {
	for !s.done() {
		switch {
		case s.take("}"):
			return
		case s.take("'"):
			s.skipPast("'")
		case s.take(`"`):
			s.quoted()
		default:
			s.expansion()
		}
	}
}

func (s *shell) arithmetic() {
	for depth := 2; depth > 0 && !s.done(); {
		switch {
		case s.take("("):
			depth++
		case s.take(")"):
			depth--
		default:
			s.expansion()
		}
	}
}

func (s *shell) redirection() {
	if !s.take("<<<") && s.take("<<") {
		s.pending = append(s.pending, s.readHeredoc())
	}
}

func (s *shell) readHeredoc() heredoc {
	document := heredoc{tabs: s.take("-")}

	for s.atAny(" \t") {
		s.position++
	}

	start := s.position
	for !s.done() && !s.atAny(" \t\n;&|<>()") {
		s.position++
	}

	document.delimiter = strings.NewReplacer(`'`, "", `"`, "", `\`, "").Replace(s.text[start:s.position])

	return document
}

func (s *shell) skipHeredocs() {
	for _, document := range s.pending {
		for !s.done() {
			line := firstLine(s.rest())
			s.position += len(line) + 1

			if document.tabs {
				line = strings.TrimLeft(line, "\t")
			}

			if line == document.delimiter {
				break
			}
		}
	}

	s.pending = nil
}
