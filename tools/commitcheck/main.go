package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
)

const (
	exitAccepted = iota
	exitRefused
	exitCouldNotCheck
)

const (
	fieldSeparator  = "\x1f"
	commitSeparator = "\x00"
	fieldsPerCommit = 3
	shownHashLength = 12
)

const usage = `commitcheck: do commit messages follow CONTRIBUTING.md?

Usage:
  commitcheck -title TITLE       check a pull request title
  commitcheck -range BASE..HEAD  check every commit in a git range
  commitcheck -stdin             check one message from standard input
`

type commit struct {
	hash, parents, message string
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)

	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("commitcheck", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	title := flags.String("title", "", "")
	revisions := flags.String("range", "", "")
	fromStdin := flags.Bool("stdin", false, "")

	if err := flags.Parse(args); err != nil {
		return exitCouldNotCheck
	}

	given := map[string]bool{}

	flags.Visit(func(used *flag.Flag) { given[used.Name] = true })

	if len(given) != 1 || flags.NArg() > 0 {
		flags.Usage()

		return exitCouldNotCheck
	}

	var err error

	switch {
	case given["title"]:
		err = describe("title", *title, checkTitle(*title))
	case given["range"]:
		err = checkRange(ctx, *revisions, stdout, stderr)
	case *fromStdin:
		err = checkInput(stdin)
	default:
		err = errors.New("nothing to check")
	}

	if err != nil {
		fmt.Fprintln(stderr, "commitcheck:", err)
		fmt.Fprintln(stderr, "The rules are in CONTRIBUTING.md, under Commit messages.")

		return exitRefused
	}

	return exitAccepted
}

func checkTitle(title string) error {
	if strings.ContainsAny(title, "\r\n") {
		return errors.New("a title has one line")
	}

	return checkHeader(title)
}

func checkInput(stdin io.Reader) error {
	message, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}

	return describe("message", string(message), checkMessage(string(message)))
}

func checkRange(ctx context.Context, revisions string, stdout, stderr io.Writer) error {
	commits, err := readCommits(ctx, revisions, stderr)
	if err != nil {
		return err
	}

	var problems []error

	for _, found := range commits {
		if !found.isMerge() {
			problems = append(problems, describe(found.hash, found.message, checkMessage(found.message)))
		}
	}

	fmt.Fprintf(stdout, "checked %d commits in %s\n", len(commits), revisions)

	return errors.Join(problems...)
}

func (c commit) isMerge() bool { return strings.Contains(c.parents, " ") }

func readCommits(ctx context.Context, revisions string, stderr io.Writer) ([]commit, error) {
	if !strings.Contains(revisions, "..") {
		return nil, fmt.Errorf("%q is not a range such as BASE..HEAD", revisions)
	}

	format := "--format=" + strings.Join([]string{"%H", "%P", "%B"}, "%x1f")
	args := []string{"log", "-z", "--reverse", format, "--end-of-options", revisions, "--"}
	log := exec.CommandContext(ctx, "git", args...) //nolint:gosec
	log.Stderr = stderr

	output, err := log.Output()
	if err != nil {
		return nil, fmt.Errorf("git log %s: %w", revisions, err)
	}

	return parseCommits(string(output))
}

func parseCommits(output string) ([]commit, error) {
	var commits []commit

	for record := range strings.SplitSeq(strings.TrimSuffix(output, commitSeparator), commitSeparator) {
		if record == "" {
			continue
		}

		fields := strings.SplitN(record, fieldSeparator, fieldsPerCommit)
		if len(fields) != fieldsPerCommit {
			return nil, fmt.Errorf("unexpected git log record %q", record)
		}

		commits = append(commits, commit{hash: fields[0][:shownHashLength], parents: fields[1], message: fields[2]})
	}

	return commits, nil
}

func describe(what, message string, problem error) error {
	if problem == nil {
		return nil
	}

	header, _, _ := strings.Cut(message, "\n")

	return fmt.Errorf("%s %q:\n%w", what, header, problem)
}
