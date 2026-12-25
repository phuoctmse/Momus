package nocomments

func tomlComments(source string) []int {
	state := &cursor{text: source}

	for !state.done() {
		switch {
		case state.take(`"""`):
			state.skipQuoted(`"""`)
		case state.take(`'''`):
			state.skipPast(`'''`)
		case state.take(`"`):
			state.skipQuoted(`"`)
		case state.take(`'`):
			state.skipPast(`'`)
		case state.at("#"):
			state.lineComment()
		default:
			state.position++
		}
	}

	return state.comments
}
