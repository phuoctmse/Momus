//go:build e2e

package e2e

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/momus/internal/compare"
	"github.com/phuoctmse/momus/internal/engine"
)

const base = `FROM scratch
COPY app /app
COPY app /bin/sh
COPY --chown=1000:1000 empty /data
COPY --chown=1000:1000 empty /other
COPY --chown=2000:2000 empty /data2000
ENV DATA=/data LISTEN=0.0.0.0:8080
USER 1000
VOLUME /data
CMD ["/app","serve"]
`

const (
	ownerVariable = "MOMUS_E2E_OWNER"
	fixtureLabel  = "momus-fixture"
)

const (
	app       = "/app"
	placement = "data placement"
	recreate  = "recreate"
	oldData   = "old data"
)

const memoryLimit = 64 << 20

func dockerfiles() map[string]string {
	withoutVolume := strings.Replace(base, "VOLUME /data\n", "", 1)
	ownedByOther := strings.Replace(base,
		"COPY --chown=1000:1000 empty /data\n", "COPY --chown=2000:2000 empty /data\n", 1)

	nested := strings.Replace(base,
		"VOLUME /data\n", "COPY --chown=1000:1000 empty /data/deep\nENV DATA=/data/deep\nVOLUME /data/deep\n", 1)

	withoutShell := strings.Replace(ownedByOther, "COPY app /bin/sh\n", "", 1)

	return map[string]string{
		"base":     base,
		"shared":   base + "ENV SHARED=1\n",
		"open":     base + "ENV SHARED=1 OPEN=1\n",
		"reader":   withoutShell + "ENV SHARED=1\nUSER 2000\n",
		"nested":   nested,
		"around":   nested + "VOLUME /data\n",
		"moved":    withoutVolume + "ENV DATA=/other\n",
		"anon":     withoutVolume + "ENV DATA=/other\nVOLUME /other\n",
		"uid":      ownedByOther + "USER 2000\n",
		"novolume": withoutVolume,
		"noshell":  strings.Replace(base, "COPY app /bin/sh\n", "", 1),
		"stubborn": base + "ENV STUBBORN=1\n",
		"loopback": base + "ENV LISTEN=127.0.0.1:8080\n",
		"port":     base + "ENV LISTEN=0.0.0.0:9090\n",
		"crash":    base + "ENV CRASH=1\n",
		"writes":   base + "ENV ALSO_WRITE=/other/file\n",
		"root":     base + "USER 0\n",
		"hungry":   base + "ENV HUNGRY=1\n",
		"fragile":  base + "ENV FRAGILE=1\n",
		"warns":    base + "ENV WARN=1\n",
		"reversed": base + "ENV REVERSE=1\n",
		"drops":    base + "ENV DROP=1\n",
		"rebuilt":  base + "LABEL rebuilt=1\nENV UNRELATED=1\n",
		"wrongcmd": base + "CMD [\"/app\",\"wrong\"]\n",
		"entry":    base + "ENTRYPOINT [\"/app\"]\nCMD [\"serve\"]\n",
	}
}

func owner() string { return os.Getenv(ownerVariable) }

func imageRef(name string) string { return "momus-fixture:" + owner() + "-" + name }

func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("", "momus")
	if err != nil {
		panic(err)
	}

	defer func() {
		if err := os.RemoveAll(folder); err != nil {
			panic(err)
		}
	}()

	if err := os.Setenv(ownerVariable, rand.Text()); err != nil {
		panic(err)
	}

	ctx := context.Background()

	defer removeImages(ctx)

	buildImages(ctx, folder)
	m.Run()
}

func buildImages(ctx context.Context, folder string) {
	build := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(folder, "app"), "./fixture")

	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
	mustRun(build)

	if err := os.Mkdir(filepath.Join(folder, "empty"), 0o750); err != nil {
		panic(err)
	}

	from := "FROM scratch\n"
	labelled := from + "LABEL " + fixtureLabel + "=" + owner() + "\n"

	for name, dockerfile := range dockerfiles() {
		image := exec.CommandContext(ctx, "docker", "build", "-q", "-t", imageRef(name), "-f", "-", folder)
		image.Stdin = strings.NewReader(strings.Replace(dockerfile, from, labelled, 1))
		mustRun(image)
	}
}

func removeImages(ctx context.Context) {
	args := []string{"image", "rm", "--force"}
	for name := range dockerfiles() {
		args = append(args, imageRef(name))
	}

	mustRun(exec.CommandContext(ctx, "docker", args...))
}

func mustRun(command *exec.Cmd) {
	if output, err := command.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("%v: %v\n%s", command.Args, err, output))
	}
}

func compareOptions(oldName, newName string) compare.Options {
	return compare.Options{
		Old: imageRef(oldName), New: imageRef(newName),
		Ready: []string{app, "ok"}, Write: []string{app, "put", "42"}, Read: []string{app, "get"},
		Health:  []string{"/bin/sh", "-c", "/app ok"},
		Timeout: 10 * time.Second, Settle: time.Second, StopGrace: 2 * time.Second,
	}
}

func connect(t *testing.T) *engine.Client {
	t.Helper()

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	docker.Owner = owner()

	return docker
}

func runMomus(t *testing.T, options compare.Options) (compare.Report, error) {
	t.Helper()

	report, err := compare.Run(t.Context(), connect(t), options, t.Logf)

	checkNothingLeft(t)

	return report, err
}

func checkNothingLeft(t *testing.T) {
	t.Helper()

	if left := leftovers(t); len(left) > 0 {
		t.Errorf("left behind %q", left)
	}
}

func leftovers(t *testing.T) []string {
	t.Helper()

	var names []string

	for _, list := range [][]string{
		{"ps", "--all", "--format", "container {{.Names}}"},
		{"volume", "ls", "--format", "volume {{.Name}}"},
	} {
		args := slices.Concat(list, []string{"--filter", "label=" + engine.Label + "=" + owner()})

		output, err := exec.CommandContext(t.Context(), "docker", args...).Output()
		if err != nil {
			t.Fatalf("docker %v: %v", args, err)
		}

		names = slices.AppendSeq(names, strings.Lines(string(output)))
	}

	return names
}

func breaksIn(report compare.Report) ([]string, string) {
	var names, details []string

	for _, check := range report.Checks {
		if check.Status == compare.Break {
			names = append(names, check.Name)
			details = append(details, check.Detail)
		}
	}

	return names, strings.Join(details, "\n")
}

func TestFindsEachBreakAndNothingElse(t *testing.T) {
	for _, test := range []struct {
		image       string
		onlyBreaks  []string
		mentionedAs string
	}{
		{"base", nil, ""},
		{"rebuilt", nil, ""},
		{"moved", []string{placement, recreate, oldData}, "/other"},
		{"anon", []string{placement, recreate, oldData}, "/other"},
		{"nested", []string{placement, recreate, oldData}, "/data/deep"},
		{"uid", []string{oldData}, "permission denied"},
		{"noshell", []string{"health command"}, "/bin/sh"},
		{"stubborn", []string{"shutdown"}, "ignores the stop signal"},
		{"loopback", []string{"ports"}, "8080"},
		{"port", []string{"ports"}, "8080"},
		{"crash", []string{"start", oldData}, "cannot log in"},
		{"fragile", []string{"start", oldData}, "cannot keep the value"},
	} {
		t.Run(test.image, func(t *testing.T) {
			report, err := runMomus(t, compareOptions("base", test.image))
			if err != nil {
				t.Fatal(err)
			}

			breaks, details := breaksIn(report)
			if !slices.Equal(breaks, test.onlyBreaks) {
				t.Errorf("breaks = %q, want %q\n%+v", breaks, test.onlyBreaks, report.Checks)
			}

			if !strings.Contains(details, test.mentionedAs) {
				t.Errorf("report does not mention %q:\n%s", test.mentionedAs, details)
			}

			if len(test.onlyBreaks) == 0 && report.Count(compare.OK) != len(report.Checks) {
				t.Errorf("same behaviour, but not every check is ok: %+v", report.Checks)
			}
		})
	}
}

func TestFindsOldDataThatCanOnlyBeRead(t *testing.T) {
	options := compareOptions("shared", "reader")
	options.Health = nil
	checkBreaks(t, options, []string{oldData}, "runs as uid 2000 and cannot write to /data (uid 1000, mode 0755)")

	options.Old = imageRef("open")
	checkBreaks(t, options, []string{oldData}, "the -write command fails")

	options.Old, options.Write, options.Read = imageRef("shared"), nil, nil
	checkBreaks(t, options, []string{oldData}, "/data (uid 1000, mode 0755)")

	checkBreaks(t, compareOptions("open", "open"), nil, "")
}

func TestVolumeInsideAnAnonymousOneIsAllOK(t *testing.T) {
	report, err := runMomus(t, compareOptions("nested", "around"))
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(compare.OK) != len(report.Checks) {
		t.Errorf("not every check is ok: %+v", report.Checks)
	}
}

func TestNamesTheVolumeThatTheOldImageUses(t *testing.T) {
	options := compareOptions("nested", "base")
	options.Volumes, options.Write, options.Read = []string{"/data"}, nil, nil

	report, err := runMomus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	got := report.Checks[1]
	if got.Status != compare.Skip || !strings.Contains(got.Detail, "/data/deep") {
		t.Errorf("got %+v, want a skip that names /data/deep", got)
	}
}

func TestWarningWhileReadingIsOnlyANote(t *testing.T) {
	report, err := runMomus(t, compareOptions("base", "warns"))
	if err != nil {
		t.Fatal(err)
	}

	if breaks, _ := breaksIn(report); len(breaks) > 0 || report.Count(compare.Note) != 1 {
		t.Errorf("want one note and no break: %+v", report.Checks)
	}
}

func TestAnotherOrderOfLinesIsOnlyANote(t *testing.T) {
	options := compareOptions("base", "reversed")
	options.Write = []string{app, "put", "first\nsecond\nthird"}

	report, err := runMomus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	if breaks, _ := breaksIn(report); len(breaks) > 0 || report.Count(compare.Note) != 2 {
		t.Errorf("want two notes and no break: %+v", report.Checks)
	}

	for _, check := range report.Checks {
		if check.Status == compare.Note && !strings.Contains(check.Detail, "in another order") {
			t.Errorf("the note does not say that the order changed: %+v", check)
		}
	}
}

func TestFindsAMissingLine(t *testing.T) {
	options := compareOptions("base", "drops")
	options.Write = []string{app, "put", "first\nsecond\nthird"}

	checkBreaks(t, options, []string{oldData}, "missing: third")
}

func TestLeftoverCheckSeesOnlyItsOwnRun(t *testing.T) {
	own, other := connect(t), connect(t)
	other.Owner = "other-than-" + owner()

	for _, docker := range []*engine.Client{own, other} {
		leaveBehind(t, docker, "momus-"+docker.Owner)
	}

	want := []string{"container momus-" + owner() + "\n", "volume momus-" + owner() + "\n"}
	if left := leftovers(t); !slices.Equal(left, want) {
		t.Errorf("leftovers = %q, want %q", left, want)
	}
}

func leaveBehind(t *testing.T, docker *engine.Client, name string) {
	t.Helper()

	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		if err := docker.RemoveWithAnonymousVolumes(ctx, name); err != nil {
			t.Error(err)
		}

		if err := docker.RemoveVolume(ctx, name); err != nil {
			t.Error(err)
		}
	})

	if err := docker.CreateVolume(t.Context(), name); err != nil {
		t.Fatal(err)
	}

	container := engine.Spec{Name: name, Image: imageRef("base"), Network: "none"}
	if _, err := docker.Create(t.Context(), container); err != nil {
		t.Fatal(err)
	}
}

func checkBreaks(t *testing.T, options compare.Options, want []string, mentionedAs string) {
	t.Helper()

	report, err := runMomus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	breaks, details := breaksIn(report)
	if !slices.Equal(breaks, want) || !strings.Contains(details, mentionedAs) {
		t.Errorf("breaks = %q, want %q that mention %q\n%+v", breaks, want, mentionedAs, report.Checks)
	}
}

func TestFindsWhatBreaksOnlyUnderALimit(t *testing.T) {
	for _, test := range []struct {
		image       string
		limit       func(*compare.Options)
		mentionedAs string
	}{
		{"writes", func(options *compare.Options) { options.ReadOnly = true }, "read-only file system"},
		{"root", func(options *compare.Options) { options.CapDrop = []string{"ALL"} }, "permission denied"},
		{"hungry", func(options *compare.Options) { options.Memory = memoryLimit }, "exited with code 137"},
	} {
		t.Run(test.image, func(t *testing.T) {
			options := compareOptions("base", test.image)
			options.Ready = nil

			checkBreaks(t, options, nil, "")

			test.limit(&options)
			checkBreaks(t, options, []string{"start", oldData}, test.mentionedAs)

			options.Old, options.New = options.New, options.Old

			_, err := runMomus(t, options)
			if _, ok := errors.AsType[*compare.BaselineError](err); !ok {
				t.Errorf("the old image breaks under the limit: err = %v", err)
			}
		})
	}
}

func TestSameBehaviourUnderEveryLimitIsAllOK(t *testing.T) {
	for _, image := range []string{"base", "rebuilt"} {
		t.Run(image, func(t *testing.T) {
			options := compareOptions("base", image)
			options.ReadOnly, options.CapDrop, options.Memory = true, []string{"ALL"}, memoryLimit

			report, err := runMomus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			if report.Count(compare.OK) != len(report.Checks) {
				t.Errorf("not every check is ok: %+v", report.Checks)
			}
		})
	}
}

func TestFindsMovedDataWithoutAnyCommand(t *testing.T) {
	options := compareOptions("base", "moved")
	options.Ready, options.Write, options.Read, options.Health = nil, nil, nil, nil

	report, err := runMomus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(compare.Break) != 1 || report.Checks[1].Status != compare.Break {
		t.Errorf("%+v", report.Checks)
	}
}

func TestHidesSecretsPrintedByTheImage(t *testing.T) {
	for _, value := range []string{"s3cr3t-value", strings.Repeat("s3cr3t-line\n", 9)} {
		options := compareOptions("base", "crash")
		options.Env = []string{"DB_PASSWORD=" + value}

		report, err := runMomus(t, options)
		if err != nil {
			t.Fatal(err)
		}

		if text := fmt.Sprint(report); strings.Contains(text, "s3cr3t") || !strings.Contains(text, "***") {
			t.Error(text)
		}

		options.Old, options.New = options.New, options.Old

		_, err = runMomus(t, options)
		if err == nil || strings.Contains(err.Error(), "s3cr3t") {
			t.Error(err)
		}
	}
}

func TestNoNetworkByDefault(t *testing.T) {
	options := compareOptions("base", "base")

	options.Ready = []string{app, "offline"}
	if _, err := runMomus(t, options); err != nil {
		t.Fatal(err)
	}

	options.AllowNetwork, options.Timeout = true, 2*time.Second
	if _, err := runMomus(t, options); err == nil {
		t.Error("the check for a network interface never fails, so it proves nothing")
	}
}

func TestRefusesABrokenBaseline(t *testing.T) {
	_, err := runMomus(t, compareOptions("crash", "base"))
	if _, ok := errors.AsType[*compare.BaselineError](err); !ok {
		t.Errorf("err = %v", err)
	}
}

func TestMissingReadyCommandBlamesNoImage(t *testing.T) {
	options := compareOptions("base", "noshell")
	options.Ready = []string{"/bin/sh", "-c", "/app ok"}

	for range 2 {
		report, err := runMomus(t, options)
		if err == nil || !strings.Contains(err.Error(), "the -ready command is not in "+imageRef("noshell")) {
			t.Errorf("err = %v\n%+v", err, report.Checks)
		}

		if _, ok := errors.AsType[*compare.BaselineError](err); ok {
			t.Errorf("the image is blamed: %v", err)
		}

		options.Old, options.New = options.New, options.Old
	}
}

func TestVolumesComeFromTheNewImageWhenTheOldHasNone(t *testing.T) {
	checkBreaks(t, compareOptions("novolume", "uid"), []string{oldData}, "permission denied")

	report, err := runMomus(t, compareOptions("novolume", "base"))
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(compare.OK) != len(report.Checks) {
		t.Errorf("not every check is ok: %+v", report.Checks)
	}
}

func TestRefusesToReadWithoutAVolume(t *testing.T) {
	options := compareOptions("novolume", "novolume")

	if _, err := runMomus(t, options); err == nil || !strings.Contains(err.Error(), "-v") {
		t.Errorf("err = %v, want advice to use -v", err)
	}

	options.Volumes = []string{"/data"}
	checkBreaks(t, options, nil, "")
}

func TestCommandReplacesTheCommandOfBothImagesInEveryRun(t *testing.T) {
	options := compareOptions("wrongcmd", "wrongcmd")

	_, err := runMomus(t, options)
	if _, ok := errors.AsType[*compare.BaselineError](err); !ok {
		t.Fatalf("the image works with its own command, so it proves nothing: %v", err)
	}

	options.Command = []string{app, "serve"}

	report, err := runMomus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(compare.OK) != len(report.Checks) {
		t.Errorf("not every check is ok: %+v", report.Checks)
	}
}

func TestFindsABreakThatOnlyTheCommandCauses(t *testing.T) {
	options := compareOptions("base", "entry")

	for _, test := range []struct {
		command, onlyBreaks []string
		mentionedAs         string
	}{
		{nil, nil, ""},
		{[]string{app, "serve"}, []string{"start", oldData}, "unknown command /app"},
	} {
		options.Command = test.command

		report, err := runMomus(t, options)
		if err != nil {
			t.Fatal(err)
		}

		breaks, details := breaksIn(report)
		if !slices.Equal(breaks, test.onlyBreaks) || !strings.Contains(details, test.mentionedAs) {
			t.Errorf("command %q: breaks = %q, want %q\n%+v", test.command, breaks, test.onlyBreaks, report.Checks)
		}
	}
}

func TestInterruptedRunCleansUp(t *testing.T) {
	const (
		firstAfter = 5 * time.Millisecond
		lastAfter  = 1500 * time.Millisecond
	)

	docker := connect(t)

	for after := firstAfter; after < lastAfter; after += firstAfter + after/8 {
		ctx, cancel := context.WithTimeout(t.Context(), after)
		_, err := compare.Run(ctx, docker, compareOptions("base", "stubborn"), t.Logf)

		cancel()

		if err == nil {
			t.Errorf("after %s: finished before the interruption", after)
		}

		checkNothingLeft(t)
	}
}
