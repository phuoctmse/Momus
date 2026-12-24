// Package compare runs two images the same way and judges what differs.
package compare

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

type Status string

const (
	OK    Status = "ok"
	Break Status = "break"
	Note  Status = "note"
	Skip  Status = "skip"
)

type Check struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
}

type Report struct {
	Old     string  `json:"old"`
	New     string  `json:"new"`
	Checks  []Check `json:"checks"`
	Seconds float64 `json:"seconds"`
}

func (r Report) Count(s Status) (n int) {
	for _, c := range r.Checks {
		if c.Status == s {
			n++
		}
	}
	return n
}

// BaselineError means the old image itself did not work, so there is nothing
// to compare with.
type BaselineError struct{ Msg string }

func (e *BaselineError) Error() string { return e.Msg }

// upgrade is what the new image did with the old image's data.
type upgrade struct {
	ran   bool
	fail  string
	probe Probe
}

func Run(ctx context.Context, c *engine.Client, o Options, logf func(string, ...any)) (rep Report, err error) {
	begin := time.Now()
	mask := newMasker(o.Env)
	log := func(f string, a ...any) { logf("%s", mask(fmt.Sprintf(f, a...))) }
	rep = Report{Old: o.Old, New: o.New}
	// Every way out goes through the masker.
	defer func() {
		if b, ok := errors.AsType[*BaselineError](err); ok {
			err = &BaselineError{mask(b.Msg)}
		} else if err != nil && ctx.Err() == nil {
			err = errors.New(mask(err.Error()))
		}
		for i := range rep.Checks {
			rep.Checks[i].Detail = mask(rep.Checks[i].Detail)
		}
		rep.Seconds = time.Since(begin).Seconds()
	}()

	images := map[string]engine.Image{}
	for _, ref := range []string{o.Old, o.New} {
		im, err := c.Image(ctx, ref)
		if engine.IsNotFound(err) {
			return rep, fmt.Errorf("image %s is not on this machine; run: docker pull %s", ref, ref)
		} else if err != nil {
			return rep, err
		}
		images[ref] = im
	}
	// People mount what the old image documents, so its volumes are the default.
	if len(o.Volumes) == 0 {
		for p := range images[o.Old].Config.Volumes {
			o.Volumes = append(o.Volumes, p)
		}
		sort.Strings(o.Volumes)
	}

	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		return rep, err
	}
	r := &runner{c: c, o: o, id: hex.EncodeToString(raw), log: log}
	vols := map[string]map[string]string{"old": {}, "new": {}}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, m := range vols {
			for _, name := range m {
				if err := c.RemoveVolume(ctx, name); err != nil {
					log("could not remove volume %s: %v (run: momus clean)", name, err)
				}
			}
		}
	}()
	for side, m := range vols {
		for i, p := range o.Volumes {
			name := fmt.Sprintf("momus-%s-%s-%d", r.id, side, i)
			m[p] = name
			if err := c.CreateVolume(context.WithoutCancel(ctx), name); err != nil {
				return rep, err
			}
		}
	}

	var a, b Facts
	var ea, eb error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); a, ea = r.observe(ctx, "old", o.Old, images[o.Old], vols["old"]) }()
	go func() { defer wg.Done(); b, eb = r.observe(ctx, "new", o.New, images[o.New], vols["new"]) }()
	wg.Wait()
	if err := errors.Join(ea, eb); err != nil {
		return rep, err
	}
	if err := baseline(a); err != nil {
		return rep, err
	}

	var up upgrade
	if a.volumeFiles() > 0 {
		log("new: starting on the data the old image wrote")
		up.ran = true
		name := "momus-" + r.id + "-upgrade"
		defer r.remove(name)
		id, err := r.create(ctx, name, o.New, vols["old"])
		if err != nil {
			return rep, err
		}
		if up.fail, err = r.up(ctx, id); err != nil {
			return rep, err
		}
		if up.fail == "" {
			if up.probe, err = r.probe(ctx, id, o.Read); err != nil {
				return rep, err
			}
		}
	}
	rep.Checks = judge(a, b, up, o)
	return rep, nil
}

func baseline(a Facts) error {
	fail := func(f string, x ...any) error {
		return &BaselineError{"the old image does not pass, so there is nothing to compare with: " + fmt.Sprintf(f, x...)}
	}
	switch {
	case !a.Started:
		return fail("%s", a.StartError)
	case a.Write.Ran && !a.Write.OK:
		return fail("the -write command failed: %s", a.Write.Output)
	case a.Read.Ran && !a.Read.OK:
		return fail("the -read command failed: %s", a.Read.Output)
	case a.Health.Ran && !a.Health.OK:
		return fail("the -health command failed: %s", a.Health.Output)
	}
	return nil
}

func judge(a, b Facts, up upgrade, o Options) []Check {
	var out []Check
	add := func(name string, s Status, f string, x ...any) {
		out = append(out, Check{name, s, fmt.Sprintf(f, x...)})
	}
	if !b.Started {
		add("start", Break, "the new image %s", b.StartError)
		upgradeCheck(add, a, up, o)
		for _, n := range []string{"data placement", "recreate", "health command", "ports", "user", "shutdown"} {
			add(n, Skip, "the new image did not start")
		}
		return out
	}
	add("start", OK, "both start")

	placementCheck(add, a, b, o)

	switch {
	case len(o.Volumes) == 0:
		add("recreate", Skip, "no volumes; name one with -v")
	case !a.Restarted:
		add("recreate", Skip, "the old image does not restart on its own data either")
	case !b.Restarted:
		add("recreate", Break, "after recreating the container, the new image %s", b.RestartErr)
	case !a.Read.Ran:
		add("recreate", Skip, "both start again, but the data was not read back; add -write and -read")
	case !a.ReadAgain.OK || a.ReadAgain.Output != a.Read.Output:
		add("recreate", Skip, "the old image does not keep the -write data either")
	case b.Write.Missing || b.Read.Missing:
		add("recreate", Skip, "the -write or -read command is not in the new image; use one that both images have")
	case b.Write.Ran && !b.Write.OK:
		add("recreate", Break, "the -write command fails on the new image: %s", firstLine(b.Write.Output))
	case !b.Read.OK:
		add("recreate", Break, "the -read command fails on the new image: %s", firstLine(b.Read.Output))
	case !b.ReadAgain.OK || b.ReadAgain.Output != b.Read.Output:
		add("recreate", Break, "DATA LOST: it was readable, then gone once the container was recreated (%s)", said(b.ReadAgain))
	default:
		add("recreate", OK, "data survives in both")
	}

	upgradeCheck(add, a, up, o)

	switch {
	case a.Health.Ran && !b.Health.OK:
		add("health command", Break, "works on the old image, fails on the new one: %s", said(b.Health))
	case a.Health.Ran:
		add("health command", OK, "works on both")
	case a.HasHealth && !b.HasHealth:
		add("health command", Note, "the old image has a built-in HEALTHCHECK, the new one has none")
	default:
		add("health command", Skip, "add -health with the command from your Compose file")
	}

	if !a.PortsKnown || !b.PortsKnown {
		add("ports", Skip, "Docker runs in another machine or VM, so its sockets are not visible")
	} else if gone := minus(a.Ports, b.Ports); len(gone) > 0 {
		add("ports", Break, "the new image no longer listens on %s", strings.Join(gone, ", "))
	} else if extra := minus(b.Ports, a.Ports); len(extra) > 0 {
		add("ports", Note, "the new image also listens on %s", strings.Join(extra, ", "))
	} else if len(a.Ports) == 0 {
		add("ports", OK, "neither listens on a reachable port")
	} else {
		add("ports", OK, "both listen on %s", strings.Join(a.Ports, ", "))
	}

	if len(minus(a.UIDs, b.UIDs))+len(minus(b.UIDs, a.UIDs)) > 0 {
		add("user", Note, "uid %s became %s; files owned by the old uid may not be writable", strings.Join(a.UIDs, ","), strings.Join(b.UIDs, ","))
	} else {
		add("user", OK, "both run as uid %s", strings.Join(a.UIDs, ","))
	}

	switch {
	case b.Killed && !a.Killed:
		add("shutdown", Break, "the old image stops in %.1fs; the new one ignores the stop signal and is killed after %s", a.StopTime.Seconds(), o.StopGrace)
	case b.Killed:
		add("shutdown", Note, "both ignore the stop signal and get killed")
	case a.ExitCode != b.ExitCode:
		add("shutdown", Note, "exit code %d became %d", a.ExitCode, b.ExitCode)
	default:
		add("shutdown", OK, "both stop on their own with exit code %d", a.ExitCode)
	}
	return out
}

func placementCheck(add func(string, Status, string, ...any), a, b Facts, o Options) {
	if len(o.Volumes) == 0 {
		add("data placement", Skip, "no volumes; name one with -v")
		return
	}
	var lost, quiet []string
	for _, p := range o.Volumes {
		switch t := a.Volumes[p]; {
		case t.Files > 0 && b.Volumes[p].Files == 0:
			lost = append(lost, fmt.Sprintf("the old image wrote %d files to %s, the new one wrote none there", t.Files, p))
		case t.Files == 0:
			quiet = append(quiet, p)
		}
	}
	var news []string
	for _, s := range b.Strays {
		known := false
		for _, x := range a.Strays {
			known = known || x.Path == s.Path
		}
		if !known {
			news = append(news, fmt.Sprintf("%s (%d files, %s)", s.Path, s.Files, size(s.Bytes)))
		}
	}
	if len(news) > 4 {
		news = append(news[:4], fmt.Sprintf("%d more", len(news)-4))
	}
	where := strings.Join(news, ", ")
	switch {
	case len(lost) > 0 && where != "":
		add("data placement", Break, "%s; it wrote to %s instead, which is deleted with the container", strings.Join(lost, "; "), where)
	case len(lost) > 0:
		add("data placement", Break, "%s", strings.Join(lost, "; "))
	case where != "":
		add("data placement", Note, "the new image also writes outside the volumes: %s", where)
	case len(quiet) == len(o.Volumes):
		add("data placement", Skip, "the old image wrote nothing to %s; add -write", strings.Join(quiet, ", "))
	default:
		add("data placement", OK, "both write to %s", strings.Join(o.Volumes, ", "))
	}
}

func upgradeCheck(add func(string, Status, string, ...any), a Facts, up upgrade, o Options) {
	switch {
	case !up.ran:
		add("old data", Skip, "the old image left no data to try")
	case up.fail != "":
		add("old data", Break, "on data written by the old image, the new image %s", up.fail)
	case !up.probe.Ran:
		add("old data", Skip, "the new image starts on the old data, but it was not read back; add -write and -read")
	case up.probe.Missing:
		add("old data", Skip, "the -read command is not in the new image; use one that both images have")
	case !up.probe.OK || up.probe.Output != a.Read.Output:
		add("old data", Break, "the new image starts but does not see data written by the old one (%s)", said(up.probe))
	default:
		add("old data", OK, "the new image reads data written by the old one")
	}
}

func said(p Probe) string {
	if s := firstLine(p.Output); s != "" {
		return s
	}
	return "no output"
}

func minus(a, b []string) (out []string) {
	in := map[string]bool{}
	for _, x := range b {
		in[x] = true
	}
	for _, x := range a {
		if !in[x] {
			out = append(out, x)
		}
	}
	return out
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
