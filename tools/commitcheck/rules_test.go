package main

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

func TestAcceptsGoodMessages(t *testing.T) {
	t.Parallel()

	for _, message := range []string{
		"fix(compare): mask passwords in URLs",
		"feat: add a check for the working folder",
		"feat!: drop the -json flag",
		"build(deps)!: update to Go 1.27.5",
		"docs: explain the exit codes\n",
		"docs: explain the exit codes\n\nA body. With a period.\n\nRefs: #12\n",
		"docs: explain the exit codes\r\n\r\nA body from Windows.\r\n",
		"test: embed a fixture",
		"fix: " + strings.Repeat("x", maxHeaderLength-len("fix: ")),
		"fix: " + strings.Repeat("ă", maxHeaderLength-len("fix: ")),
		"Merge branch 'a/b' into c",
		"Merge pull request #3 from someone/branch\n\nfeat: add a flag",
		"Revert \"feat: add a check for something with a header that is already as long as allowed\"",
		"Reapply \"feat: add a flag\"\n\nThis reverts commit 0123.",
		"build(deps): bump the github-actions group across 1 directory with 12 updates in total",
		"build: update golang.org/x/something-with-a-long-name requirement from 1.2.3 to 1.2.4",
		"build: [security] bump golang.org/x/something-with-a-long-name from 1.2.3 to 1.2.4",
		"build: Bump actions/checkout from 6 to 7\n\nBumps actions/checkout.",
	} {
		if err := checkMessage(message); err != nil {
			t.Errorf("%q was refused: %v", message, err)
		}
	}
}

func TestRefusesBadMessages(t *testing.T) {
	t.Parallel()

	for message, reason := range map[string]string{
		"":                                 "type(optional scope)",
		"update README":                    "type(optional scope)",
		"Fixed masking.":                   "type(optional scope)",
		"feature: add a flag":              "type(optional scope)",
		"Feat: add a flag":                 "type(optional scope)",
		"feat : add a flag":                "type(optional scope)",
		"feat:add a flag":                  "type(optional scope)",
		"feat:  add a flag":                "type(optional scope)",
		"feat(): add a flag":               "type(optional scope)",
		"feat: ":                           "type(optional scope)",
		"\nfeat: add a flag":               "type(optional scope)",
		"Merge everything":                 "type(optional scope)",
		"Revert something":                 "type(optional scope)",
		"feat: Add a new check":            "lower case",
		"feat: add a new check.":           "period",
		"feat: Added a new check":          "imperative",
		"feat: added a new check":          "imperative",
		"fix: fixes the masking":           "imperative",
		"ci: running the linter":           "imperative",
		"docs: explain\nwithout a gap":     "second line",
		"fix: " + strings.Repeat("x", 68):  "73 characters",
		"chore: bump " + repeatedWords(15): "at most 72",
	} {
		if err := checkMessage(message); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%q: got %v, want a reason with %q", message, err, reason)
		}
	}
}

func repeatedWords(count int) string { return strings.TrimSpace(strings.Repeat("many ", count)) }

func TestTitleIsNotAMerge(t *testing.T) {
	t.Parallel()

	for _, title := range []string{"Merge branch 'a' into b", "feat: add a flag\n", ""} {
		if checkTitle(title) == nil {
			t.Errorf("%q was accepted as a title", title)
		}
	}
}

func TestExitCodes(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name, stdin string
		args        []string
		want        int
	}{
		{"good title", "", []string{"-title", "feat: add a flag"}, exitAccepted},
		{"title that looks like a flag", "", []string{"-title", "-range"}, exitRefused},
		{"title that looks like shell", "", []string{"-title", "$(touch x)`id`"}, exitRefused},
		{"empty title", "", []string{"-title", ""}, exitRefused},
		{"good message", "feat: add a flag\n", []string{"-stdin"}, exitAccepted},
		{"bad message", "add a flag\n", []string{"-stdin"}, exitRefused},
		{"empty message", "", []string{"-stdin"}, exitRefused},
		{"not a range", "", []string{"-range", "HEAD"}, exitRefused},
		{"empty range", "", []string{"-range", ""}, exitRefused},
		{"nothing to check", "", nil, exitCouldNotCheck},
		{"two things to check", "", []string{"-stdin", "-title", "x"}, exitCouldNotCheck},
		{"unknown flag", "", []string{"-nope"}, exitCouldNotCheck},
	} {
		var stdout, stderr bytes.Buffer

		got := run(t.Context(), test.args, strings.NewReader(test.stdin), &stdout, &stderr)
		if got != test.want {
			t.Errorf("%s: exit code %d, want %d\n%s", test.name, got, test.want, stderr.String())
		}

		if got != exitAccepted && stderr.Len() == 0 {
			t.Errorf("%s: refused without a reason", test.name)
		}
	}
}

func TestReadsCommitsFromGit(t *testing.T) {
	folder := t.TempDir()
	git := func(args ...string) {
		t.Helper()

		command := exec.CommandContext(t.Context(), "git", append([]string{
			"-c", "user.name=test", "-c", "user.email=test", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=",
		}, args...)...)
		command.Dir = folder

		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, output)
		}
	}
	commit := func(message string) { git("commit", "-q", "--allow-empty", "-m", message) }

	git("init", "-q", "-b", "main")
	commit("start without a type")
	git("tag", "start")
	git("checkout", "-q", "-b", "side")
	commit("feat: add a flag\n\nA body\nwith two lines.")
	git("checkout", "-q", "main")
	commit("fix: mask the flag")
	git("merge", "-q", "--no-ff", "-m", "bring both together", "side")
	git("tag", "good")
	commit("Broke the rules.")
	t.Chdir(folder)

	for revisions, want := range map[string]int{
		"start..good": exitAccepted, "good..good": exitAccepted,
		"good..main": exitRefused, "start..main": exitRefused, "start..nowhere": exitRefused,
	} {
		var stdout, stderr bytes.Buffer
		if got := run(t.Context(), []string{"-range", revisions}, nil, &stdout, &stderr); got != want {
			t.Errorf("%s: exit code %d, want %d\n%s", revisions, got, want, stderr.String())
		}
	}
}
