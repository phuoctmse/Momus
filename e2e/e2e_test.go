//go:build e2e

// Package e2e runs momus against real containers. It needs Docker but no
// registry: every image is built FROM scratch.
package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// Later instructions override earlier ones, so each fixture only adds a line.
var images = map[string]string{
	"base":     base,
	"moved":    strings.Replace(base, "VOLUME /data\n", "", 1) + "ENV DATA=/other\n",
	"anon":     strings.Replace(base, "VOLUME /data\n", "", 1) + "ENV DATA=/other\nVOLUME /other\n",
	"uid":      strings.Replace(base, "COPY --chown=1000:1000 empty /data\n", "COPY --chown=2000:2000 empty /data\n", 1) + "USER 2000\n",
	"noshell":  strings.Replace(base, "COPY app /bin/sh\n", "", 1),
	"stubborn": base + "ENV STUBBORN=1\n",
	"loopback": base + "ENV LISTEN=127.0.0.1:8080\n",
	"port":     base + "ENV LISTEN=0.0.0.0:9090\n",
	"crash":    base + "ENV CRASH=1\n",
	"rebuilt":  base + "LABEL rebuilt=1\nENV UNRELATED=1\n",
}

func ref(name string) string { return "momus-fixture:" + name }

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "momus")
	if err != nil {
		panic(err)
	}
	must := func(c *exec.Cmd) {
		if out, err := c.CombinedOutput(); err != nil {
			panic(fmt.Sprintf("%v: %v\n%s", c.Args, err, out))
		}
	}
	b := exec.Command("go", "build", "-o", filepath.Join(dir, "app"), "./fixture")
	b.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
	must(b)
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o755); err != nil {
		panic(err)
	}
	for name, df := range images {
		c := exec.Command("docker", "build", "-q", "-t", ref(name), "-f", "-", dir)
		c.Stdin = strings.NewReader(df)
		must(c)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func options(old, new string) compare.Options {
	return compare.Options{
		Old: ref(old), New: ref(new),
		Ready: []string{"/app", "ok"}, Write: []string{"/app", "put", "42"}, Read: []string{"/app", "get"},
		Health:  []string{"/bin/sh", "-c", "/app ok"},
		Timeout: 10 * time.Second, Settle: time.Second, StopGrace: 2 * time.Second,
	}
}

func run(t *testing.T, o compare.Options) (compare.Report, error) {
	t.Helper()
	c, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rep, err := compare.Run(t.Context(), c, o, t.Logf)
	noLeftovers(t)
	return rep, err
}

func noLeftovers(t *testing.T) {
	t.Helper()
	for _, a := range [][]string{{"ps", "-aq"}, {"volume", "ls", "-q"}} {
		out, err := exec.Command("docker", append(a, "--filter", "label="+engine.Label)...).Output()
		if err != nil || len(out) > 0 {
			t.Errorf("docker %v: left behind %q (%v)", a, out, err)
		}
	}
}

func TestFindsEachBreakAndNothingElse(t *testing.T) {
	for _, tc := range []struct {
		new    string
		breaks []string // exactly these
		say    string
	}{
		{"base", nil, ""},
		{"rebuilt", nil, ""},
		{"moved", []string{"data placement", "recreate", "old data"}, "/other"},
		{"anon", []string{"data placement", "recreate", "old data"}, "/other"},
		{"uid", []string{"old data"}, "permission denied"},
		{"noshell", []string{"health command"}, "/bin/sh"},
		{"stubborn", []string{"shutdown"}, "ignores the stop signal"},
		{"loopback", []string{"ports"}, "8080"},
		{"port", []string{"ports"}, "8080"},
		{"crash", []string{"start", "old data"}, "cannot log in"},
	} {
		t.Run(tc.new, func(t *testing.T) {
			rep, err := run(t, options("base", tc.new))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			text := ""
			for _, c := range rep.Checks {
				if c.Status == compare.Break {
					got = append(got, c.Name)
					text += c.Detail + "\n"
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.breaks) {
				t.Errorf("breaks = %q, want %q\n%+v", got, tc.breaks, rep.Checks)
			}
			if !strings.Contains(text, tc.say) {
				t.Errorf("report does not mention %q:\n%s", tc.say, text)
			}
			if len(tc.breaks) == 0 && rep.Count(compare.OK) != len(rep.Checks) {
				t.Errorf("same behaviour, but not every check is ok: %+v", rep.Checks)
			}
		})
	}
}

func TestFindsMovedDataWithoutAnyCommand(t *testing.T) {
	o := options("base", "moved")
	o.Ready, o.Write, o.Read, o.Health = nil, nil, nil, nil
	rep, err := run(t, o)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Count(compare.Break) != 1 || rep.Checks[1].Status != compare.Break {
		t.Errorf("%+v", rep.Checks)
	}
}

func TestHidesSecretsPrintedByTheImage(t *testing.T) {
	o := options("base", "crash")
	o.Env = []string{"DB_PASSWORD=s3cr3t-value"}
	rep, err := run(t, o)
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(rep); strings.Contains(s, "s3cr3t") || !strings.Contains(s, "***") {
		t.Error(s)
	}
	o.Old, o.New = o.New, o.Old
	_, err = run(t, o)
	if err == nil || strings.Contains(err.Error(), "s3cr3t") {
		t.Error(err)
	}
}

func TestNoNetworkByDefault(t *testing.T) {
	o := options("base", "base")
	o.Ready = []string{"/app", "offline"}
	if _, err := run(t, o); err != nil {
		t.Fatal(err)
	}
	o.AllowNetwork, o.Timeout = true, 2*time.Second
	if _, err := run(t, o); err == nil {
		t.Error("the check for a network interface never fails, so it proves nothing")
	}
}

func TestRefusesABrokenBaseline(t *testing.T) {
	var b *compare.BaselineError
	if _, err := run(t, options("crash", "base")); !errors.As(err, &b) {
		t.Errorf("err = %v", err)
	}
}

func TestInterruptedRunCleansUp(t *testing.T) {
	c, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for after := time.Duration(5); after < 1500; after += 5 + after/8 {
		ctx, cancel := context.WithTimeout(t.Context(), after*time.Millisecond)
		_, err := compare.Run(ctx, c, options("base", "stubborn"), t.Logf)
		cancel()
		if err == nil {
			t.Errorf("after %dms: finished before the interruption", after)
		}
		noLeftovers(t)
	}
}
