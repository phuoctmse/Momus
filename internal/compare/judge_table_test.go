package compare

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

type situation struct {
	oldFacts, newFacts Facts
	result             upgrade
	options            Options
}

type judgeCase struct {
	name   string
	change func(seen *situation)
	want   Status
	detail string
}

func answered(output string) Probe {
	return Probe{Ran: true, OK: true, Output: output, Stdout: output}
}

func answeredWithWarning(output, warning string) Probe {
	return Probe{Ran: true, OK: true, Output: warning + "\n" + output, Stdout: output, Stderr: warning}
}

func onlyWarned(warning string) Probe {
	return Probe{Ran: true, OK: true, Output: warning, Stderr: warning}
}

func failed(output string) Probe {
	return Probe{Ran: true, Output: output}
}

func missing() Probe {
	return Probe{Ran: true, CommandMissing: true, Output: "not found"}
}

func wrote(files int) Tally {
	return Tally{Files: files, Bytes: 10}
}

func healthyFacts() Facts {
	return Facts{
		Started:   true,
		Write:     answered(""),
		Read:      answered("42"),
		Health:    answered(""),
		UIDs:      []string{"999"},
		Ports:     []string{"80"},
		Volumes:   map[string]Tally{"/data": wrote(3)},
		StopTime:  500 * time.Millisecond,
		Restarted: true,
		ReadAgain: answered("42"),
		ReadyAt:   time.Unix(readyAt, 0),
	}
}

func healthy() situation {
	return situation{
		oldFacts: healthyFacts(),
		newFacts: healthyFacts(),
		result:   upgrade{ran: true, read: answered("42")},
		options:  Options{Volumes: []string{"/data"}, StopGrace: 10 * time.Second},
	}
}

func (seen *situation) judge() []Check {
	return judge(seen.oldFacts, seen.newFacts, seen.result, seen.options)
}

func expectCheck(t *testing.T, checks []Check, name string, want judgeCase) {
	t.Helper()

	at := slices.IndexFunc(checks, func(check Check) bool { return check.Name == name })
	if at < 0 {
		t.Errorf("%s: there is no %q check", want.name, name)

		return
	}

	if got := checks[at]; got.Status != want.want || !strings.Contains(got.Detail, want.detail) {
		t.Errorf("%s: got %+v, want %s with %q", want.name, got, want.want, want.detail)
	}
}

func expectCases(t *testing.T, check string, cases []judgeCase) {
	t.Helper()

	for _, test := range cases {
		seen := healthy()
		test.change(&seen)
		expectCheck(t, seen.judge(), check, test)
	}
}

func whenAllRead(output string, cases []judgeCase) []judgeCase {
	for i, test := range cases {
		cases[i].change = func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered(output), answered(output)
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered(output), answered(output)
			seen.result.read = answered(output)

			test.change(seen)
		}
	}

	return cases
}

func expectEveryCheckOnce(t *testing.T, checks []Check) {
	t.Helper()

	var got []string
	for _, check := range checks {
		got = append(got, check.Name)
	}

	want := []string{
		checkStart, checkPlacement, checkRecreate, checkOldData, checkHealth, checkPorts, checkUser, checkShutdown,
	}

	slices.Sort(got)
	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Errorf("got the checks %q, want %q", got, want)
	}
}

func TestJudgeHealthy(t *testing.T) {
	t.Parallel()

	seen := healthy()
	checks := seen.judge()
	expectEveryCheckOnce(t, checks)

	for name, detail := range map[string]string{
		checkStart:     "both start",
		checkPlacement: "both write to /data",
		checkRecreate:  "data survives in both",
		checkOldData:   "reads data written by the old one",
		checkHealth:    "works on both",
		checkPorts:     "both listen on 80",
		checkUser:      "both run as uid 999",
		checkShutdown:  "both stop on their own with exit code 0",
	} {
		expectCheck(t, checks, name, judgeCase{name: "healthy", want: OK, detail: detail})
	}
}

func TestJudgeNewImageDoesNotStart(t *testing.T) {
	t.Parallel()

	seen := healthy()
	seen.newFacts = Facts{StartError: "exited with code 1"}
	seen.result = upgrade{ran: true, startError: "exited with code 2"}

	checks := seen.judge()
	expectEveryCheckOnce(t, checks)
	expectCheck(t, checks, checkStart, judgeCase{
		name: "no start", want: Break, detail: "the new image exited with code 1",
	})
	expectCheck(t, checks, checkOldData, judgeCase{
		name: "no start on old data", want: Break, detail: "the new image exited with code 2",
	})

	for _, name := range []string{
		checkPlacement, checkRecreate, checkHealth, checkPorts, checkUser, checkShutdown,
	} {
		expectCheck(t, checks, name, judgeCase{
			name: "not checked", want: Skip, detail: "the new image did not stay up",
		})
	}

	seen.result = upgrade{ran: true, read: answered("42")}
	expectCheck(t, seen.judge(), checkOldData, judgeCase{
		name: "starts on old data only", want: OK, detail: "reads data written by the old one",
	})
}

func TestJudgePlacement(t *testing.T) {
	t.Parallel()

	stray := []Stray{{Path: "/var/db", Tally: wrote(2)}}

	expectCases(t, checkPlacement, []judgeCase{
		{"no volumes", func(seen *situation) {
			seen.options.Volumes = nil
			seen.newFacts.Strays = stray
		}, Skip, "no volumes"},
		{"the new image writes nothing to the volume", func(seen *situation) {
			seen.newFacts.Volumes = nil
		}, Break, "the old image wrote 3 files to /data, the new one wrote none there"},
		{"the new image writes elsewhere instead", func(seen *situation) {
			seen.newFacts.Volumes = nil
			seen.newFacts.Strays = stray
		}, Break, "it wrote to /var/db (2 files, 10 B) instead"},
		{"one of two volumes is lost", func(seen *situation) {
			seen.options.Volumes = []string{"/data", "/more"}
			seen.oldFacts.Volumes["/more"] = wrote(7)
		}, Break, "wrote 7 files to /more"},
		{"the new image also writes elsewhere", func(seen *situation) {
			seen.newFacts.Strays = stray
		}, Note, "also writes outside the volumes: /var/db (2 files, 10 B)"},
		{"both images write elsewhere", func(seen *situation) {
			seen.oldFacts.Strays = stray
			seen.newFacts.Strays = stray
		}, OK, "both write to /data"},
		{"the old image wrote to no volume", func(seen *situation) {
			seen.options.Volumes = []string{"/data", "/more"}
			seen.oldFacts.Volumes = nil
		}, Skip, "the old image wrote nothing to /data, /more; add -write"},
		{"the old image wrote only elsewhere", func(seen *situation) {
			seen.oldFacts.Volumes = nil
			seen.oldFacts.Strays = stray
		}, Skip, "wrote nothing to /data, but to /var/db (2 files, 10 B); name the right folder with -v"},
		{"unused volumes and data elsewhere", func(seen *situation) {
			seen.oldFacts.Volumes = nil
			seen.newFacts.Strays = stray
		}, Note, "also writes outside the volumes"},
		{"the old image wrote to one of two volumes", func(seen *situation) {
			seen.options.Volumes = []string{"/data", "/more"}
		}, OK, "both write to /data; the old image wrote nothing to /more"},
	})
}

func TestNewPlaces(t *testing.T) {
	t.Parallel()

	strays := []Stray{
		{Path: "/a", Files: 1, Bytes: kilobyte - 1},
		{Path: "/b", Files: 2, Bytes: kilobyte},
		{Path: "/c", Files: 3, Bytes: megabyte - kilobyte},
		{Path: "/d", Files: 4, Bytes: megabyte + megabyte/2},
		{Path: "/e", Tally: wrote(5)},
		{Path: "/f", Tally: wrote(6)},
	}
	listed := []string{
		"/a (1 files, 1023 B)", "/b (2 files, 1.0 KB)", "/c (3 files, 1023.0 KB)", "/d (4 files, 1.5 MB)",
	}

	for _, test := range []struct {
		name                 string
		oldStrays, newStrays []Stray
		want                 []string
	}{
		{"none", nil, nil, nil},
		{"all known", strays, strays, nil},
		{"the most that is listed", nil, strays[:4], listed},
		{"one too many", nil, strays[:5], append(slices.Clone(listed), "1 more")},
		{"two too many", nil, strays, append(slices.Clone(listed), "2 more")},
		{"known ones do not count", strays[4:], strays, listed},
	} {
		if got := newPlaces(test.oldStrays, test.newStrays); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestJudgeRecreate(t *testing.T) {
	t.Parallel()

	expectCases(t, checkRecreate, []judgeCase{
		{"no volumes", func(seen *situation) {
			seen.options.Volumes = nil
		}, Skip, "no volumes"},
		{"neither image restarts", func(seen *situation) {
			seen.oldFacts.Restarted = false
			seen.newFacts.Restarted = false
		}, Skip, "the old image does not restart"},
		{"only the new image does not restart", func(seen *situation) {
			seen.newFacts.Restarted = false
			seen.newFacts.RestartError = "exited with code 3"
		}, Break, "after recreating the container, the new image exited with code 3"},
		{"nothing was read", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = Probe{}, Probe{}
			seen.newFacts.Read, seen.newFacts.ReadAgain = Probe{}, Probe{}
		}, Skip, "the data was not read back"},
		{"neither image keeps the data", func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("")
			seen.newFacts.ReadAgain = answered("")
		}, Skip, "the old image does not keep the -write data either"},
		{"the old image cannot read again", func(seen *situation) {
			seen.oldFacts.ReadAgain = failed("42")
		}, Skip, "the old image does not keep the -write data either"},
	})
}

func TestJudgeKeptData(t *testing.T) {
	t.Parallel()

	expectCases(t, checkRecreate, []judgeCase{
		{"the write command is missing", func(seen *situation) {
			seen.newFacts.Write = missing()
		}, Skip, "the -write or -read command is not in the new image"},
		{"the read command is missing", func(seen *situation) {
			seen.newFacts.Read = missing()
		}, Skip, "the -write or -read command is not in the new image"},
		{"the write command fails", func(seen *situation) {
			seen.newFacts.Write = failed("read-only\nmore")
			seen.newFacts.Read = failed("no table")
		}, Break, "the -write command fails on the new image: read-only"},
		{"the read command fails", func(seen *situation) {
			seen.newFacts.Read = failed("no table\nmore")
		}, Break, "the -read command fails on the new image: no table"},
		{"the data changed", func(seen *situation) {
			seen.newFacts.ReadAgain = answered("\n0\nrows")
		}, Break, "DATA LOST: it was readable, then gone once the container was recreated (0)"},
		{"the data cannot be read again", func(seen *situation) {
			seen.newFacts.ReadAgain = failed("42")
		}, Break, "DATA LOST"},
		{"the data is gone without a word", func(seen *situation) {
			seen.newFacts.ReadAgain = answered(" \n")
		}, Break, "(no output)"},
		{"the new image never shows the data", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered(""), answered("")
		}, Break, "the -read command prints no data on the new image (no output), but 42 on the old one"},
		{"the new image only warns", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = onlyWarned("no such key"), onlyWarned("no such key")
		}, Break, "prints no data on the new image (no such key), but 42 on the old one"},
		{"a warning appears after the restart", func(seen *situation) {
			seen.newFacts.ReadAgain = answeredWithWarning("42", "recovered")
		}, OK, "data survives in both"},
		{"the new image shows something else", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("0\nrows"), answered("0\nrows")
		}, Note, "each keeps what it shows, but the -read command prints 42 on the old image and 0 on the new one"},
		{"neither image shows anything", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered(""), answered("")
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered(""), answered("")
		}, OK, "data survives in both"},
		{"there was no write command", func(seen *situation) {
			seen.oldFacts.Write = Probe{}
			seen.newFacts.Write = Probe{}
		}, OK, "data survives in both"},
	})
}

func TestJudgeDataFromTheOldImage(t *testing.T) {
	t.Parallel()

	expectCases(t, checkOldData, []judgeCase{
		{"there was no data", func(seen *situation) {
			seen.result = upgrade{}
		}, Skip, "the old image left no data to try"},
		{"the new image does not start on it", func(seen *situation) {
			seen.result = upgrade{ran: true, startError: "exited with code 1"}
		}, Break, "on data written by the old image, the new image exited with code 1"},
		{"nothing was read", func(seen *situation) {
			seen.result.read = Probe{}
		}, Skip, "the new image starts on the old data, but it was not read back"},
		{"the read command is missing", func(seen *situation) {
			seen.result.read = missing()
		}, Skip, "the -read command is not in the new image"},
		{"the read command fails", func(seen *situation) {
			seen.result.read = failed("42")
		}, Break, "does not see data written by the old one (42)"},
		{"the new image reads something else", func(seen *situation) {
			seen.result.read = answered("0\nrows")
		}, Break, "does not see data written by the old one (0)"},
		{"the new image reads the same and warns", func(seen *situation) {
			seen.result.read = answeredWithWarning("42", "collation changed\nHINT")
		}, Note, "the new image reads data written by the old one, but also prints: collation changed"},
		{"both images warn", func(seen *situation) {
			seen.oldFacts.Read = answeredWithWarning("42", "deprecated")
			seen.oldFacts.ReadAgain = seen.oldFacts.Read
			seen.result.read = answeredWithWarning("42", "deprecated")
		}, OK, "the new image reads data written by the old one"},
		{"the new image warns and reads something else", func(seen *situation) {
			seen.result.read = answeredWithWarning("0", "collation changed")
		}, Break, "does not see data written by the old one (0)"},
		{"the new image only warns", func(seen *situation) {
			seen.result.read = onlyWarned("no such key")
		}, Break, "does not see data written by the old one (no such key)"},
		{"the old image answers on standard error, the new one differs", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("42"), onlyWarned("42")
			seen.result.read = onlyWarned("0")
		}, Break, "does not see data written by the old one (0)"},
		{"the new image reads nothing", func(seen *situation) {
			seen.result.read = answered("")
		}, Break, "does not see data written by the old one (no output)"},
	})
}

func TestJudgeOldDataInAnotherOrder(t *testing.T) {
	t.Parallel()

	const inAnotherOrder = "reads data written by the old one, but prints its lines in another order"

	expectCases(t, checkOldData, whenAllRead("a\nb\nc", []judgeCase{
		{"another order", func(seen *situation) {
			seen.result.read = answered("c\nb\na")
		}, Note, inAnotherOrder},
		{"another order and a new warning", func(seen *situation) {
			seen.result.read = answeredWithWarning("c\nb\na", "collation changed\nHINT")
		}, Note, inAnotherOrder + "; it also prints: collation changed"},
		{"another order and a known warning", func(seen *situation) {
			seen.oldFacts.Read = answeredWithWarning("a\nb\nc", "deprecated")
			seen.result.read = answeredWithWarning("c\nb\na", "deprecated")
		}, Note, inAnotherOrder},
		{"another order on standard error alone", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("a\nb\nc"), onlyWarned("a\nb\nc")
			seen.result.read = onlyWarned("c\nb\na")
		}, Note, inAnotherOrder},
		{"indented lines in another order", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("a\n  b\n  c"), answered("a\n  b\n  c")
			seen.result.read = answered("c\n  b\n  a")
		}, Note, inAnotherOrder},
		{"only the indent changed", func(seen *situation) {
			seen.result.read = answered("a\n  b\nc")
		}, Note, "but prints its lines with other white space around them"},
		{"the old image changes its own order", func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("b\na\nc")
		}, OK, "the new image reads data written by the old one"},
		{"another order, but killed when it stops", func(seen *situation) {
			seen.result.read = answered("c\nb\na")
			seen.result.ending = Ending{Killed: true}
		}, Note, inAnotherOrder + "; it did not stop on that data and was killed after 10s"},
		{"another order, but the command fails", func(seen *situation) {
			seen.result.read = failed("c\nb\na")
		}, Break, "does not see data written by the old one (c)"},
		{"another order, but the data is not writable", func(seen *situation) {
			seen.result.read = answered("c\nb\na")
			seen.newFacts.Files = map[string]engine.File{"/data/value": fileOf(999, 0o600, readyAt)}
			seen.result.files = map[string]engine.File{"/data/value": fileOf(0, 0o600, 1)}
		}, Break, "cannot write to /data/value"},
		{"another order, but the write command fails", func(seen *situation) {
			seen.result.read = answered("c\nb\na")
			seen.newFacts.WriteAgain = answered("")
			seen.result.write = failed("read-only")
		}, Break, "the -write command fails on data written by the old image"},
	}))
}

func TestJudgeAnotherOrderShowsOnlyNewWarnings(t *testing.T) {
	t.Parallel()

	const want = "the new image reads data written by the old one, but prints its lines in another order"

	for _, test := range []struct {
		name             string
		oldRead, newRead Probe
	}{
		{"both warn", answeredWithWarning("a\nb", "deprecated"), answeredWithWarning("b\na", "deprecated")},
		{"the answer is on standard error", onlyWarned("a\nb"), onlyWarned("b\na")},
	} {
		seen := healthy()
		seen.oldFacts.Read, seen.oldFacts.ReadAgain, seen.result.read = test.oldRead, test.oldRead, test.newRead

		got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options)
		if got.Status != Note || got.Detail != want {
			t.Errorf("%s: got %+v, want a note that says only %q", test.name, got, want)
		}
	}
}

func TestJudgeOldDataWithOtherLines(t *testing.T) {
	t.Parallel()

	expectCases(t, checkOldData, whenAllRead("a\nb\nc", []judgeCase{
		{"a line is missing", func(seen *situation) {
			seen.result.read = answered("c\na")
		}, Break, "does not see data written by the old one (c); this line of the old answer is missing: b"},
		{"one value changed", func(seen *situation) {
			seen.result.read = answered("a\nb\nd")
		}, Break, "does not see data written by the old one (a); this line of the old answer is missing: c"},
		{"one of two equal lines is lost", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("a\nb\na"), answered("a\nb\na")
			seen.result.read = answered("b\na")
		}, Break, "(b); it prints this line of the old answer less often, 1 instead of 2 times: a"},
		{"an equal line replaces another one", func(seen *situation) {
			seen.result.read = answered("a\nb\nb")
		}, Break, "this line of the old answer is missing: c"},
		{"an empty line is missing", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("a\n\nb"), answered("a\n\nb")
			seen.result.read = answered("a\nb")
		}, Break, "this line of the old answer is missing: (an empty line)"},
		{"no output", func(seen *situation) {
			seen.result.read = answered("")
		}, Break, "does not see data written by the old one (no output); this line of the old answer is missing: a"},
		{"a line too many", func(seen *situation) {
			seen.result.read = answered("d\na\nb\nc")
		}, Break, "prints all data written by the old image, but also more than the old one did: d"},
		{"a line twice", func(seen *situation) {
			seen.result.read = answered("a\nb\nc\nb")
		}, Break, "prints all data written by the old image, but also more than the old one did: b"},
		{"only the new image prints something", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered(""), answered("")
		}, Break, "on data written by the old image, " +
			"the -read command prints a on the new image, but nothing on the old one"},
		{"only the new image prints something, a warning", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered(""), answered("")
			seen.result.read = onlyWarned("no such key\nHINT")
		}, Break, "the -read command prints no such key on the new image, but nothing on the old one"},
	}))
}

func TestJudgeKeptDataInAnotherOrder(t *testing.T) {
	t.Parallel()

	expectCases(t, checkRecreate, whenAllRead("a\nb\nc", []judgeCase{
		{"the new image has another order", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("c\nb\na"), answered("c\nb\na")
		}, Note, "data survives in both, but the new image prints the lines of the old one in another order"},
		{"the new image changes its own order", func(seen *situation) {
			seen.newFacts.ReadAgain = answered("c\nb\na")
		}, Note, "data survives in both, but the new image prints its lines in another order " +
			"after the container is recreated"},
		{"the new image shows something else and changes its order", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("0\nrows"), answered("rows\n0")
		}, Note, "prints a on the old image and 0 on the new one; " +
			"the new image prints its lines in another order after the container is recreated"},
		{"the old image changes its own order", func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("b\na\nc")
		}, OK, "data survives in both"},
		{"the new image loses a line and changes its order", func(seen *situation) {
			seen.newFacts.ReadAgain = answered("c\na")
		}, Break, "DATA LOST: it was readable, then gone once the container was recreated (c)"},
		{"the new image loses one of two equal lines", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("a\nb\na"), answered("b\na")
		}, Break, "DATA LOST"},
		{"the old image loses a line", func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("b\na")
		}, Skip, "the old image does not keep the -write data either"},
	}))
}

func TestJudgeHealth(t *testing.T) {
	t.Parallel()

	expectCases(t, checkHealth, []judgeCase{
		{"the command fails on the new image", func(seen *situation) {
			seen.newFacts.Health = failed("refused\nmore")
		}, Break, "works on the old image, fails on the new one: refused"},
		{"the command is missing in the new image", func(seen *situation) {
			seen.newFacts.Health = missing()
		}, Break, "fails on the new one: not found"},
		{"the command works and the built-in one is gone", func(seen *situation) {
			seen.oldFacts.HasHealthcheck = true
		}, OK, "works on both"},
		{"the built-in one is gone", func(seen *situation) {
			seen.oldFacts.Health, seen.newFacts.Health = Probe{}, Probe{}
			seen.oldFacts.HasHealthcheck = true
		}, Note, "the old image has a built-in HEALTHCHECK, the new one has none"},
		{"both have a built-in one", func(seen *situation) {
			seen.oldFacts.Health, seen.newFacts.Health = Probe{}, Probe{}
			seen.oldFacts.HasHealthcheck, seen.newFacts.HasHealthcheck = true, true
		}, Skip, "add -health"},
		{"there is nothing to run", func(seen *situation) {
			seen.oldFacts.Health, seen.newFacts.Health = Probe{}, Probe{}
		}, Skip, "add -health"},
	})
}

func TestJudgePorts(t *testing.T) {
	t.Parallel()

	expectCases(t, checkPorts, []judgeCase{
		{"the old ports are unknown", func(seen *situation) {
			seen.oldFacts.Ports, seen.oldFacts.PortsError = nil, "no program for riscv64"
		}, Skip, "no program for riscv64"},
		{"the new ports are unknown", func(seen *situation) {
			seen.newFacts.Ports, seen.newFacts.PortsError = nil, "exit code 1"
		}, Skip, "exit code 1"},
		{"ports closed", func(seen *situation) {
			seen.oldFacts.Ports = []string{"80", "443", "8080"}
		}, Break, "the new image no longer listens on 443, 8080"},
		{"a port moved", func(seen *situation) {
			seen.newFacts.Ports = []string{"8080"}
		}, Break, "the new image no longer listens on 80"},
		{"a port opened", func(seen *situation) {
			seen.newFacts.Ports = []string{"80", "443"}
		}, Note, "the new image also listens on 443"},
		{"no ports", func(seen *situation) {
			seen.oldFacts.Ports, seen.newFacts.Ports = nil, nil
		}, OK, "neither listens on a reachable port"},
	})
}

func TestJudgeUser(t *testing.T) {
	t.Parallel()

	expectCases(t, checkUser, []judgeCase{
		{"another uid", func(seen *situation) {
			seen.newFacts.UIDs = []string{"0"}
		}, Note, "uid 999 became 0"},
		{"one uid more", func(seen *situation) {
			seen.newFacts.UIDs = []string{"0", "999"}
		}, Note, "uid 999 became 0,999"},
		{"one uid less", func(seen *situation) {
			seen.oldFacts.UIDs = []string{"0", "999"}
		}, Note, "uid 0,999 became 999"},
		{"another order", func(seen *situation) {
			seen.oldFacts.UIDs = []string{"0", "999"}
			seen.newFacts.UIDs = []string{"999", "0"}
		}, OK, "both run as uid 0,999"},
	})
}

func TestJudgeShutdown(t *testing.T) {
	t.Parallel()

	expectCases(t, checkShutdown, []judgeCase{
		{"only the new image is killed", func(seen *situation) {
			seen.newFacts.Killed, seen.newFacts.ExitCode = true, exitKilled
		}, Break, "the old image stops in 0.5s; the new one ignores the stop signal and is killed after 10s"},
		{"both are killed", func(seen *situation) {
			seen.oldFacts.Killed, seen.oldFacts.ExitCode = true, exitKilled
			seen.newFacts.Killed, seen.newFacts.ExitCode = true, exitKilled
		}, Note, "both ignore the stop signal and get killed"},
		{"only the old image is killed", func(seen *situation) {
			seen.oldFacts.Killed, seen.oldFacts.ExitCode = true, exitKilled
		}, Note, "the old image ignores the stop signal and gets killed; the new one stops with exit code 0"},
		{"only the old image is killed, with the same exit code", func(seen *situation) {
			seen.oldFacts.Killed, seen.oldFacts.ExitCode = true, exitKilled
			seen.newFacts.ExitCode = exitKilled
		}, Note, "the new one stops with exit code 137"},
		{"another exit code", func(seen *situation) {
			seen.newFacts.ExitCode = 143
		}, Note, "exit code 0 became 143"},
		{"the same exit code", func(seen *situation) {
			seen.oldFacts.ExitCode, seen.newFacts.ExitCode = 143, 143
		}, OK, "both stop on their own with exit code 143"},
	})
}
