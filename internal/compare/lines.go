package compare

import (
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
	var lines []string

	for line := range strings.Lines(p.answerLike(first)) {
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

func (p Probe) newWarning(first Probe) string {
	if p.Stderr == first.Stderr || (p.Stdout == "" && first.Stdout == "") {
		return ""
	}

	return firstLine(p.Stderr)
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

func countOf(line string, lines []string) int {
	count := 0

	for _, other := range lines {
		if other == line {
			count++
		}
	}

	return count
}
