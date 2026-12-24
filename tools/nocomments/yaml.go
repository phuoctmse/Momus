package nocomments

import "strings"

const (
	yamlBlanks  = " \t"
	yamlEnds    = " \t\n"
	noBlock     = -2
	documentTop = -1
)

type yaml struct {
	cursor

	lineStart    int
	valueStart   bool
	flowDepth    int
	nodeColumn   int
	parentColumn int
	blockParent  int
	blockIndent  int
}

func yamlComments(source string) []int {
	state := &yaml{text: source}
	state.startLine()

	for !state.done() {
		switch {
		case state.at("#") && state.previousIn(yamlEnds):
			state.lineComment()
		case state.take("\n"):
			state.skipBlockScalar()
			state.startLine()
		case state.atAny(yamlBlanks):
			state.position++
		case state.valueStart && state.atIndicator():
			state.readIndicator()
		case state.flowDepth > 0 && state.atAny("[]{},"):
			state.readFlow()
		case state.at(":") && state.endsToken(1):
			state.position++
			state.valueStart = true
			state.parentColumn = state.nodeColumn
		default:
			state.readPlain()
		}
	}

	return state.comments
}

func (y *yaml) startLine() {
	y.lineStart = y.position
	y.valueStart = true
	y.nodeColumn = noBlock
	y.parentColumn = noBlock
	y.blockParent = noBlock
	y.blockIndent = 0
}

func (y *yaml) column() int { return y.position - y.lineStart }

func (y *yaml) endsToken(length int) bool {
	next := y.position + length

	return next >= len(y.text) || strings.IndexByte(yamlEnds, y.text[next]) >= 0
}

func (y *yaml) readPlain() {
	if y.nodeColumn == noBlock {
		y.nodeColumn = y.column()
	}

	y.valueStart = false
	y.position++
}

func (y *yaml) atIndicator() bool {
	return y.atAny(`"'[{!&|>`) || (y.atAny("-?") && y.endsToken(1)) || (y.at("---") && y.endsToken(len("---")))
}

func (y *yaml) readIndicator() {
	column := y.column()

	switch {
	case y.take("---"):
		y.parentColumn = documentTop
	case y.take("-"), y.take("?"):
		y.parentColumn = column
	case y.take(`"`):
		y.markNode(column)
		y.skipQuoted(`"`)
	case y.take("'"):
		y.markNode(column)
		y.skipSingleQuoted()
	case y.atAny("[{"):
		y.markNode(column)
		y.readFlow()
	case y.flowDepth == 0 && y.atAny("|>"):
		y.readBlockHeader(column)
	default:
		y.skipToken()
	}
}

func (y *yaml) skipSingleQuoted() {
	y.skipPast("'")

	for y.take("'") {
		y.skipPast("'")
	}
}

func (y *yaml) markNode(column int) {
	if y.nodeColumn == noBlock {
		y.nodeColumn = column
	}

	y.valueStart = false
}

func (y *yaml) readFlow() {
	switch {
	case y.atAny("[{"):
		y.flowDepth++
		y.valueStart = true
	case y.atAny("]}"):
		y.flowDepth--
		y.valueStart = false
	default:
		y.valueStart = true
	}

	y.position++
}

func (y *yaml) skipToken() {
	for !y.done() && !y.atAny(yamlEnds) {
		y.position++
	}
}

func (y *yaml) readBlockHeader(column int) {
	y.valueStart = false
	y.blockParent = y.parentColumn

	if y.blockParent == noBlock {
		y.blockParent = column - 1
	}

	for y.position++; y.atAny("+-123456789"); y.position++ {
		if !y.atAny("+-") {
			y.blockIndent = max(y.blockParent, 0) + int(y.text[y.position]-'0')
		}
	}
}

func (y *yaml) skipBlockScalar() {
	if y.blockParent == noBlock {
		return
	}

	for !y.done() {
		line := firstLine(y.rest())
		indent := len(line) - len(strings.TrimLeft(line, " "))
		blank := strings.TrimSpace(line) == ""

		if !blank && y.blockIndent == 0 {
			y.blockIndent = max(indent, y.blockParent+1)
		}

		if !blank && indent < y.blockIndent {
			return
		}

		y.position += len(line) + 1
	}
}
