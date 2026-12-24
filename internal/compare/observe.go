package compare

import (
	"context"
	"fmt"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

// Options describe one comparison. The same options drive both images.
type Options struct {
	Old, New     string
	Env          []string
	Volumes      []string // paths inside the container
	User         string
	Ready        []string
	Write, Read  []string
	Health       []string
	Timeout      time.Duration // to become ready
	Settle       time.Duration // wait used when there is no readiness check
	StopGrace    time.Duration
	AllowNetwork bool
}

// Stray is data written outside the volumes under test.
type Stray struct {
	Path string `json:"path"`
	engine.Tally
}

// Probe is the result of one user-supplied command.
type Probe struct {
	Ran, OK, Missing bool
	Output           string
}

// Facts is what one image did.
type Facts struct {
	Image      string
	Started    bool
	StartError string
	Write      Probe
	Read       Probe
	Health     Probe
	HasHealth  bool
	UIDs       []string
	Ports      []string
	PortsKnown bool
	Volumes    map[string]engine.Tally
	Strays     []Stray
	StopTime   time.Duration
	ExitCode   int
	Killed     bool
	Restarted  bool // started again on its own volumes
	RestartErr string
	ReadAgain  Probe
}

func (f Facts) volumeFiles() (n int) {
	for _, t := range f.Volumes {
		n += t.Files
	}
	return n
}

type runner struct {
	c   *engine.Client
	o   Options
	id  string // unique per run
	log func(string, ...any)
}

func (r *runner) create(ctx context.Context, name, image string, vols map[string]string) (string, error) {
	net := "none"
	if r.o.AllowNetwork {
		net = "bridge"
	}
	s := engine.Spec{Name: name, Image: image, User: r.o.User, Network: net, Env: r.o.Env}
	for _, p := range r.o.Volumes {
		s.Mounts = append(s.Mounts, engine.Mount{Type: "volume", Source: vols[p], Target: p})
	}
	// Creating is never interrupted halfway: Docker would finish it after the
	// cleanup had already looked for the container.
	id, err := r.c.Create(context.WithoutCancel(ctx), s)
	if err != nil {
		return "", err
	}
	return id, ctx.Err()
}

// up starts a container and waits until it is ready. The returned string says
// why it is not; the error is for failures of momus or Docker itself.
func (r *runner) up(ctx context.Context, id string) (string, error) {
	if err := r.c.Start(ctx, id); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "Docker could not start it: " + firstLine(err.Error()), nil
	}
	start, passes := time.Now(), 0
	last := "no answer yet"
	for {
		ct, err := r.c.Inspect(ctx, id)
		if err != nil {
			return "", err
		}
		if !ct.State.Running {
			return fmt.Sprintf("exited with code %d%s", ct.State.ExitCode, r.tail(ctx, id)), nil
		}
		ok := false
		switch {
		case len(r.o.Ready) > 0:
			res, err := r.c.Exec(ctx, id, r.o.Ready)
			if err != nil {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				last = firstLine(err.Error()) // the container may have just exited
				break
			}
			if res.Missing {
				return "the -ready command is not in this image: " + firstLine(res.Output), nil
			}
			ok = res.Code == 0
			last = firstLine(res.Output)
		case ct.State.Health != nil:
			ok = ct.State.Health.Status == "healthy"
			last = "health status is " + ct.State.Health.Status
		default:
			// Nothing to ask, so staying up for the settle time counts.
			ok = time.Since(start) >= r.o.Settle
		}
		// Two passes in a row: some images start a temporary server first.
		if ok {
			passes++
		} else {
			passes = 0
		}
		if passes >= 2 {
			return "", nil
		}
		if time.Since(start) > r.o.Timeout {
			return fmt.Sprintf("not ready after %s (%s)%s", r.o.Timeout, last, r.tail(ctx, id)), nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (r *runner) tail(ctx context.Context, id string) string {
	s, err := r.c.Logs(ctx, id, 6)
	if s = strings.TrimSpace(s); err != nil || s == "" {
		return ""
	}
	return "; last log lines:\n" + s
}

func (r *runner) probe(ctx context.Context, id string, argv []string) (Probe, error) {
	if len(argv) == 0 {
		return Probe{}, nil
	}
	res, err := r.c.Exec(ctx, id, argv)
	if err != nil {
		return Probe{}, err
	}
	return Probe{Ran: true, OK: res.Code == 0, Missing: res.Missing, Output: res.Output}, nil
}

// observe runs one image twice on its own temporary volumes: once from empty,
// then again after the container has been deleted.
func (r *runner) observe(ctx context.Context, side, image string, img engine.Image, vols map[string]string) (Facts, error) {
	f := Facts{Image: image, Volumes: map[string]engine.Tally{}}
	f.HasHealth = img.Config.Healthcheck != nil && len(img.Config.Healthcheck.Test) > 0 && img.Config.Healthcheck.Test[0] != "NONE"
	// Removal goes by name and is set up first, so it also covers a container
	// that was created just as the run was interrupted.
	name := "momus-" + r.id + "-" + side
	defer r.remove(name + "-1")
	id, err := r.create(ctx, name+"-1", image, vols)
	if err != nil {
		return f, err
	}
	r.log("%s: starting %s", side, image)
	if f.StartError, err = r.up(ctx, id); err != nil {
		return f, err
	}
	if f.Started = f.StartError == ""; !f.Started {
		return f, nil
	}
	if f.Write, err = r.probe(ctx, id, r.o.Write); err != nil {
		return f, err
	}
	if f.Read, err = r.probe(ctx, id, r.o.Read); err != nil {
		return f, err
	}
	if f.Health, err = r.probe(ctx, id, r.o.Health); err != nil {
		return f, err
	}
	if f.UIDs, err = r.c.UIDs(ctx, id); err != nil {
		return f, err
	}
	ct, err := r.c.Inspect(ctx, id)
	if err != nil {
		return f, err
	}
	f.Ports, f.PortsKnown = listening(ct.State.Pid, id)

	r.log("%s: stopping, then checking where data went", side)
	t0 := time.Now()
	if err := r.c.Stop(ctx, id, r.o.StopGrace); err != nil {
		return f, err
	}
	f.StopTime = time.Since(t0)
	after, err := r.c.Inspect(ctx, id)
	if err != nil {
		return f, err
	}
	f.ExitCode = after.State.ExitCode
	f.Killed = f.ExitCode == 137 && f.StopTime >= r.o.StopGrace-200*time.Millisecond
	if err := r.placement(ctx, id, ct, &f); err != nil {
		return f, err
	}
	r.remove(name + "-1")

	if len(r.o.Volumes) == 0 {
		return f, nil
	}
	r.log("%s: recreating the container on the same volumes", side)
	defer r.remove(name + "-2")
	id2, err := r.create(ctx, name+"-2", image, vols)
	if err != nil {
		return f, err
	}
	if f.RestartErr, err = r.up(ctx, id2); err != nil {
		return f, err
	}
	if f.Restarted = f.RestartErr == ""; f.Restarted {
		if f.ReadAgain, err = r.probe(ctx, id2, r.o.Read); err != nil {
			return f, err
		}
	}
	return f, r.c.Stop(ctx, id2, r.o.StopGrace)
}

// remove runs even when the run was interrupted.
func (r *runner) remove(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := r.c.Remove(ctx, name); err != nil && !engine.IsNotFound(err) {
		r.log("could not remove container %s: %v (run: momus clean)", name, err)
	}
}

// scratch lists places where data is expected to be thrown away.
var scratch = []string{"/tmp", "/var/tmp", "/run", "/var/run", "/dev", "/proc", "/sys", "/var/cache", "/var/log",
	"/etc/hosts", "/etc/hostname", "/etc/resolv.conf", "/etc/mtab"}

func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// placement finds what was written, inside and outside the volumes under test.
func (r *runner) placement(ctx context.Context, id string, ct engine.Container, f *Facts) error {
	ours := map[string]bool{}
	for _, p := range r.o.Volumes {
		ours[p] = true
		t, err := r.c.Tally(ctx, id, p+"/.")
		if err != nil {
			return fmt.Errorf("reading volume %s: %w", p, err)
		}
		f.Volumes[p] = t
	}
	add := func(p string) error {
		t, err := r.c.Tally(ctx, id, p)
		if err != nil {
			return fmt.Errorf("reading %s: %w", p, err)
		}
		if t.Files > 0 {
			f.Strays = append(f.Strays, Stray{p, t})
		}
		return nil
	}
	// Anonymous volumes disappear with the container too.
	for _, m := range ct.Mounts {
		if m.Type == "volume" && !ours[m.Destination] {
			if err := add(m.Destination); err != nil {
				return err
			}
		}
	}
	changes, err := r.c.Changes(ctx, id)
	if err != nil {
		return err
	}
	for _, p := range written(changes) {
		skip := false
		for _, s := range scratch {
			skip = skip || under(p, s)
		}
		for _, m := range ct.Mounts {
			skip = skip || under(p, m.Destination)
		}
		if skip {
			continue
		}
		if err := add(p); err != nil {
			return err
		}
	}
	f.Strays = group(f.Strays)
	sort.Slice(f.Strays, func(i, j int) bool { return f.Strays[i].Bytes > f.Strays[j].Bytes })
	return nil
}

// group reports a folder once when three or more things were written in it.
func group(in []Stray) (out []Stray) {
	n, sum := map[string]int{}, map[string]engine.Tally{}
	for _, s := range in {
		d := path.Dir(s.Path)
		n[d]++
		sum[d] = engine.Tally{Files: sum[d].Files + s.Files, Bytes: sum[d].Bytes + s.Bytes}
	}
	done := map[string]bool{}
	for _, s := range in {
		d := path.Dir(s.Path)
		if d == "/" || n[d] < 3 {
			out = append(out, s)
		} else if !done[d] {
			done[d] = true
			out = append(out, Stray{d, sum[d]})
		}
	}
	return out
}

// written reduces a change list to the top of each new tree, plus the files
// that were modified in place.
func written(cs []engine.Change) []string {
	sort.Slice(cs, func(i, j int) bool { return cs[i].Path < cs[j].Path })
	added, parent := map[string]bool{}, map[string]bool{}
	for _, c := range cs {
		if c.Kind == 1 {
			added[c.Path] = true
		}
		parent[path.Dir(c.Path)] = true
	}
	var out []string
	for _, c := range cs {
		switch {
		case c.Kind == 1 && !added[path.Dir(c.Path)]:
			out = append(out, c.Path)
		case c.Kind == 0 && !parent[c.Path]:
			out = append(out, c.Path)
		}
	}
	return out
}

// listening reads the ports from the host's /proc, so the image needs no
// tools. It answers false when the daemon runs in another machine or VM.
func listening(pid int, id string) ([]string, bool) {
	dir := fmt.Sprintf("/proc/%d", pid)
	cg, err := os.ReadFile(dir + "/cgroup")
	if err != nil || !strings.Contains(string(cg), id) {
		return nil, false
	}
	seen := map[string]bool{}
	for _, name := range []string{"tcp", "tcp6"} {
		b, err := os.ReadFile(dir + "/net/" + name)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n")[1:] {
			if p, ok := parseListen(l); ok {
				seen[p] = true
			}
		}
	}
	out := []string{}
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, true
}

// parseListen returns the port of a listening socket that other containers
// could reach. Loopback sockets and randomly assigned ports are left out.
func parseListen(line string) (string, bool) {
	fs := strings.Fields(line)
	if len(fs) < 4 || fs[3] != "0A" {
		return "", false
	}
	addr, hex, ok := strings.Cut(fs[1], ":")
	if !ok || (len(addr) == 8 && strings.HasSuffix(addr, "7F")) || addr == "00000000000000000000000001000000" ||
		(strings.HasPrefix(addr, "0000000000000000FFFF0000") && strings.HasSuffix(addr, "7F")) {
		return "", false
	}
	n, err := strconv.ParseUint(hex, 16, 16)
	if err != nil || n >= 32768 {
		return "", false
	}
	return strconv.FormatUint(n, 10), true
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}
