package nocomments

import "strings"

type cursor struct {
	text     string
	position int
	comments []int
}

func (c *cursor) done() bool { return c.position >= len(c.text) }

func (c *cursor) rest() string { return c.text[min(c.position, len(c.text)):] }

func (c *cursor) at(prefix string) bool { return strings.HasPrefix(c.rest(), prefix) }

func (c *cursor) atAny(chars string) bool {
	return !c.done() && strings.IndexByte(chars, c.text[c.position]) >= 0
}

func (c *cursor) previousIn(chars string) bool {
	return c.position == 0 || strings.IndexByte(chars, c.text[c.position-1]) >= 0
}

func (c *cursor) take(prefix string) bool {
	if !c.at(prefix) {
		return false
	}

	c.position += len(prefix)

	return true
}

func (c *cursor) skipPast(end string) {
	if index := strings.Index(c.rest(), end); index >= 0 {
		c.position += index + len(end)
	} else {
		c.position = len(c.text)
	}
}

func (c *cursor) skipToLineEnd() {
	c.skipPast("\n")

	if c.position > 0 && c.text[c.position-1] == '\n' {
		c.position--
	}
}

func (c *cursor) skipQuoted(quote string) {
	for !c.done() && !c.take(quote) {
		c.take(`\`)
		c.position++
	}
}

func (c *cursor) lineComment() {
	c.comments = append(c.comments, c.position)
	c.skipToLineEnd()
}
