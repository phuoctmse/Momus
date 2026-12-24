// Command momus runs two container images the same way and reports what
// would break if one replaced the other.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/phuoctmse/momus/internal/compare"
	"github.com/phuoctmse/momus/internal/engine"
)

const usage = `momus: can the new image replace the old one?

Usage:
  momus [flags] OLD_IMAGE NEW_IMAGE
  momus clean      remove what interrupted runs left behind

Both images run at the same time, with temporary volumes and no network.
Exit code: 0 nothing broke, 1 something broke, 2 could not compare.

Flags:
`

var version string

func versionLine(override string, bi *debug.BuildInfo) string {
	v, commit := override, "unknown"
	if v == "" {
		v = bi.Main.Version
	}
	if v == "" {
		v = "(devel)"
	}
	for _, s := range bi.Settings {
		if s.Key == "vcs.revision" {
			commit = s.Value
		}
	}
	return fmt.Sprintf("momus %s (commit %s, %s)", v, commit, bi.GoVersion)
}

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx)
	stop()
	os.Exit(code)
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "momus:", err)
	return 2
}

func run(ctx context.Context) int {
	fs := flag.NewFlagSet("momus", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage); fs.PrintDefaults() }
	var env, vols list
	var o compare.Options
	fs.Var(&env, "e", "environment variable `NAME=VALUE`, or NAME to take it from your shell; repeatable")
	fs.Var(&vols, "v", "`path` inside the container to keep in a temporary volume; repeatable (default: the old image's VOLUMEs)")
	fs.StringVar(&o.User, "user", "", "run both images as this `uid[:gid]`")
	ready := fs.String("ready", "", "`command` that succeeds once the service is ready")
	write := fs.String("write", "", "`command` that stores some data")
	read := fs.String("read", "", "`command` that prints that data")
	health := fs.String("health", "", "health `command` from your Compose file; runs through /bin/sh like CMD-SHELL")
	fs.DurationVar(&o.Timeout, "timeout", 60*time.Second, "how long an image may take to become ready")
	fs.DurationVar(&o.Settle, "settle", 3*time.Second, "how long an image must stay up when there is no -ready and no HEALTHCHECK")
	fs.DurationVar(&o.StopGrace, "stop-timeout", 10*time.Second, "how long an image may take to stop")
	fs.BoolVar(&o.AllowNetwork, "allow-network", false, "give the containers network access; they can then reach real systems")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	showVersion := fs.Bool("version", false, "print the version, commit and Go version, then exit")
	if err := fs.Parse(os.Args[1:]); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if *showVersion {
		bi, ok := debug.ReadBuildInfo()
		if !ok {
			return fail(errors.New("this binary has no build information"))
		}
		fmt.Println(versionLine(version, bi))
		return 0
	}
	if fs.NArg() == 1 && fs.Arg(0) == "clean" {
		c, err := engine.New(ctx)
		if err != nil {
			return fail(err)
		}
		n, err := c.Clean(ctx)
		if err != nil {
			return fail(err)
		}
		fmt.Printf("removed %d containers and volumes\n", n)
		return 0
	}
	if fs.NArg() != 2 {
		fs.Usage()
		return 2
	}
	o.Old, o.New = fs.Arg(0), fs.Arg(1)
	for _, kv := range env {
		if !strings.Contains(kv, "=") {
			v, ok := os.LookupEnv(kv)
			if !ok {
				return fail(fmt.Errorf("-e %s: not set in your shell", kv))
			}
			kv += "=" + v
		}
		o.Env = append(o.Env, kv)
	}
	for _, v := range vols {
		if err := compare.CheckVolume(v); err != nil {
			return fail(err)
		}
		o.Volumes = append(o.Volumes, strings.TrimSuffix(v, "/"))
	}
	for _, p := range []struct {
		name, in string
		out      *[]string
	}{{"ready", *ready, &o.Ready}, {"write", *write, &o.Write}, {"read", *read, &o.Read}} {
		argv, err := compare.Split(p.in)
		if err != nil {
			return fail(fmt.Errorf("-%s: %w", p.name, err))
		}
		*p.out = argv
	}
	if *health != "" {
		o.Health = []string{"/bin/sh", "-c", *health}
	}
	if len(o.Write) > 0 && len(o.Read) == 0 {
		return fail(errors.New("-write needs -read, to see whether the data is still there"))
	}

	c, err := engine.New(ctx)
	if err != nil {
		return fail(err)
	}
	rep, err := compare.Run(ctx, c, o, func(f string, a ...any) { fmt.Fprintf(os.Stderr, "  "+f+"\n", a...) })
	if err != nil {
		if ctx.Err() != nil {
			err = errors.New("interrupted; temporary containers and volumes were removed")
		}
		return fail(err)
	}
	if *asJSON {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		if err := e.Encode(rep); err != nil {
			return fail(err)
		}
	} else {
		print(rep)
	}
	if rep.Count(compare.Break) > 0 {
		return 1
	}
	return 0
}

func print(r compare.Report) {
	tag := map[compare.Status]string{compare.OK: "ok   ", compare.Break: "BREAK", compare.Note: "note ", compare.Skip: "-    "}
	fmt.Printf("\n%s -> %s\n\n", r.Old, r.New)
	for _, c := range r.Checks {
		fmt.Printf("%s  %-15s %s\n", tag[c.Status], c.Name, strings.ReplaceAll(c.Detail, "\n", "\n"+strings.Repeat(" ", 23)))
	}
	ran := len(r.Checks) - r.Count(compare.Skip)
	if n := r.Count(compare.Break); n > 0 {
		fmt.Printf("\n%d of %d checks found a break", n, ran)
	} else {
		fmt.Printf("\nNo break found in %d checks. This does not prove the swap is safe", ran)
	}
	fmt.Printf(". Not checked: %d. (%.1fs)\n", r.Count(compare.Skip), r.Seconds)
}
