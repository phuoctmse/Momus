package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxHeaderLength = 72

var (
	headerFormat = regexp.MustCompile(
		`^(feat|fix|docs|test|refactor|perf|build|ci|chore|revert)(\([a-z0-9][a-z0-9._/-]*\))?!?: (\S.*)$`)
	gitMerge   = regexp.MustCompile(`^Merge (branch|branches|commit|pull request|remote-tracking branch|tag) `)
	gitRevert  = regexp.MustCompile(`^(Revert|Reapply) ".+"$`)
	dependabot = regexp.MustCompile(
		`^build(\([a-z-]+\))?: (\[[Ss]ecurity\] )?([Bb]ump .+|[Uu]pdate .+ requirements? .+)$`)
)

func checkMessage(message string) error {
	header, rest, hasMore := strings.Cut(strings.TrimRight(message, "\r\n"), "\n")
	header = strings.TrimSuffix(header, "\r")

	if gitMerge.MatchString(header) {
		return nil
	}

	second, _, _ := strings.Cut(rest, "\n")
	if hasMore && strings.TrimSpace(second) != "" {
		return errors.Join(checkHeader(header), errors.New("the second line must be empty"))
	}

	return checkHeader(header)
}

func checkHeader(header string) error {
	if gitRevert.MatchString(header) || dependabot.MatchString(header) {
		return nil
	}

	parts := headerFormat.FindStringSubmatch(header)
	if parts == nil {
		return errors.New("the first line must be `type(optional scope): subject`, with type one of " +
			"feat, fix, docs, test, refactor, perf, build, ci, chore, revert")
	}

	return errors.Join(checkLength(header), checkSubject(parts[len(parts)-1]))
}

func checkLength(header string) error {
	if length := utf8.RuneCountInString(header); length > maxHeaderLength {
		return fmt.Errorf("the first line has %d characters, at most %d are allowed", length, maxHeaderLength)
	}

	return nil
}

func checkSubject(subject string) error {
	var problems []error

	if first, _ := utf8.DecodeRuneInString(subject); unicode.IsUpper(first) {
		problems = append(problems, errors.New("the subject must start in lower case"))
	}

	if strings.HasSuffix(strings.TrimSpace(subject), ".") {
		problems = append(problems, errors.New("the subject must not end with a period"))
	}

	if word, _, _ := strings.Cut(strings.ToLower(subject), " "); !looksImperative(word) {
		problems = append(problems, fmt.Errorf("the subject must be imperative, such as \"add\", not %q", word))
	}

	return errors.Join(problems...)
}

func looksImperative(word string) bool {
	switch {
	case strings.HasSuffix(word, "ed"):
		return slices.Contains([]string{
			"bed", "embed", "exceed", "feed", "need", "proceed", "seed", "shed", "speed", "succeed", "wed",
		}, word)
	case strings.HasSuffix(word, "ing"):
		return slices.Contains([]string{"bring", "ping", "ring", "sing", "spring", "string", "swing"}, word)
	default:
		return !slices.Contains([]string{
			"adds", "allows", "builds", "changes", "checks", "drops", "fixes", "makes", "moves", "removes",
			"renames", "replaces", "runs", "sets", "shows", "updates", "uses", "built", "made", "ran", "wrote",
		}, word)
	}
}
