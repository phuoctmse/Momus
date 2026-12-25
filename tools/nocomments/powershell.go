package nocomments

import "strings"

func powerShellComments(source string) []int {
	state := &cursor{text: source}
	for !state.done() {
		state.powerShellCode("")
	}

	return state.comments
}

func (c *cursor) powerShellCode(end string) {
	for !c.done() {
		switch {
		case end != "" && c.take(end):
			return
		case c.take("`"):
			c.position++
		case c.takeHereStringStart("@'"):
			c.skipPast("\n'@")
		case c.takeHereStringStart(`@"`):
			c.skipPast("\n\"@")
		case c.take("'"):
			c.skipPast("'")
		case c.take(`"`):
			c.powerShellString()
		case c.take("${"):
			c.skipPast("}")
		case c.take("("):
			c.powerShellCode(")")
		case c.at("<#"):
			c.comments = append(c.comments, c.position)
			c.skipPast("#>")
		case c.at("#"):
			c.lineComment()
		default:
			c.position++
		}
	}
}

func (c *cursor) takeHereStringStart(quote string) bool {
	return strings.TrimSpace(firstLine(c.rest())) == quote && c.take(quote)
}

func (c *cursor) powerShellString() {
	for !c.done() {
		switch {
		case c.take(`"`):
			return
		case c.take("`"):
			c.position++
		case c.take("$("):
			c.powerShellCode(")")
		default:
			c.position++
		}
	}
}
