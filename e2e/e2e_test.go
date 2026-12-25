//go:build e2e

package e2e

import (
	"context"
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

	return map[string]string{
		"base":     base,
		"moved":    withoutVolume + "ENV DATA=/other\n",
		"anon":     withoutVolume + "ENV DATA=/other\nVOLUME /other\n",
		"uid":      ownedByOther + "USER 2000\n",
		"noshell":  strings.Replace(base, "COPY app /bin/sh\n", "", 1),
		"stubborn": base + "ENV STUBBORN=1\n",
		"loopback": base + "ENV LISTEN=127.0.0.1:8080\n",
		"port":     base + "ENV LISTEN=0.0.0.0:9090\n",
		"crash":    base + "ENV CRASH=1\n",
		"writes":   base + "ENV ALSO_WRITE=/other/file\n",
		"root":     base + "USER 0\n",
		"hungry":   base + "ENV HUNGRY=1\n",
		"rebuilt":  base + "LABEL rebuilt=1\nENV UNRELATED=1\n",
	}
}

func imageRef(name string) string { return "momus-fixture:" + name }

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

	buildImages(context.Background(), folder)
	m.Run()
}

func buildImages(ctx context.Context, folder string) {
	build := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(folder, "app"), "./fixture")

	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
	mustRun(build)

	if err := os.Mkdir(filepath.Join(folder, "empty"), 0o750); err != nil {
		panic(err)
	}

	for name, dockerfile := range dockerfiles() {
		image := exec.CommandContext(ctx, "docker", "build", "-q", "-t", imageRef(name), "-f", "-", folder)
		image.Stdin = strings.NewReader(dockerfile)
		mustRun(image)
	}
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

func runMomus(t *testing.T, options compare.Options) (compare.Report, error) {
	t.Helper()

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	report, err := compare.Run(t.Context(), docker, options, t.Logf)

	checkNothingLeft(t)

	return report, err
}

func checkNothingLeft(t *testing.T) {
	t.Helper()

	for _, list := range [][]string{{"ps", "-aq"}, {"volume", "ls", "-q"}} {
		args := slices.Concat(list, []string{"--filter", "label=" + engine.Label})

		output, err := exec.CommandContext(t.Context(), "docker", args...).Output()
		if err != nil || len(output) > 0 {
			t.Errorf("docker %v: left behind %q (%v)", args, output, err)
		}
	}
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
		{"uid", []string{oldData}, "permission denied"},
		{"noshell", []string{"health command"}, "/bin/sh"},
		{"stubborn", []string{"shutdown"}, "ignores the stop signal"},
		{"loopback", []string{"ports"}, "8080"},
		{"port", []string{"ports"}, "8080"},
		{"crash", []string{"start", oldData}, "cannot log in"},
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
	options := compareOptions("base", "crash")
	options.Env = []string{"DB_PASSWORD=s3cr3t-value"}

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

func TestInterruptedRunCleansUp(t *testing.T) {
	const (
		firstAfter = 5 * time.Millisecond
		lastAfter  = 1500 * time.Millisecond
	)

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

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
