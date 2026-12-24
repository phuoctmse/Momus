package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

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

const (
	exitNothingBroke = iota
	exitSomethingBroke
	exitCouldNotCompare
)

const detailColumn = 23

var version string

type app struct {
	stdout, stderr io.Writer
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := app{stdout: os.Stdout, stderr: os.Stderr}.run(ctx, os.Args[1:])

	stop()
	os.Exit(code)
}

func (a app) run(ctx context.Context, args []string) int {
	var in input

	flags := in.flagSet(a.stderr)
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return exitNothingBroke
	} else if err != nil {
		return exitCouldNotCompare
	}

	switch {
	case in.showVersion:
		return a.printVersion()
	case flags.NArg() == 1 && flags.Arg(0) == "clean":
		return a.clean(ctx)
	case flags.NArg() != 2:
		flags.Usage()

		return exitCouldNotCompare
	default:
	}

	options, err := in.options(flags.Arg(0), flags.Arg(1))
	if err != nil {
		return a.fail(err)
	}

	return a.compare(ctx, options, in.asJSON)
}

func (a app) fail(err error) int {
	fmt.Fprintln(a.stderr, "momus:", err)

	return exitCouldNotCompare
}

func (a app) printVersion() int {
	build, ok := debug.ReadBuildInfo()
	if !ok {
		return a.fail(errors.New("this binary has no build information"))
	}

	fmt.Fprintln(a.stdout, versionLine(version, build))

	return exitNothingBroke
}

func versionLine(override string, build *debug.BuildInfo) string {
	number, commit := override, "unknown"
	if number == "" {
		number = build.Main.Version
	}

	if number == "" {
		number = "(devel)"
	}

	for _, setting := range build.Settings {
		if setting.Key == "vcs.revision" {
			commit = setting.Value
		}
	}

	return fmt.Sprintf("momus %s (commit %s, %s)", number, commit, build.GoVersion)
}

func (a app) clean(ctx context.Context) int {
	docker, err := engine.New(ctx)
	if err != nil {
		return a.fail(err)
	}

	removed, err := docker.Clean(ctx)
	if err != nil {
		return a.fail(err)
	}

	fmt.Fprintf(a.stdout, "removed %d containers and volumes\n", removed)

	return exitNothingBroke
}

func (a app) compare(ctx context.Context, options compare.Options, asJSON bool) int {
	docker, err := engine.New(ctx)
	if err != nil {
		return a.fail(err)
	}

	progress := func(format string, args ...any) { fmt.Fprintf(a.stderr, "  "+format+"\n", args...) }

	report, err := compare.Run(ctx, docker, options, progress)
	if err != nil {
		if ctx.Err() != nil {
			err = errors.New("interrupted; temporary containers and volumes were removed")
		}

		return a.fail(err)
	}

	if asJSON {
		if err = a.printJSON(report); err != nil {
			return a.fail(err)
		}
	} else {
		a.printText(report)
	}

	if report.Count(compare.Break) > 0 {
		return exitSomethingBroke
	}

	return exitNothingBroke
}

func (a app) printJSON(report compare.Report) error {
	encoder := json.NewEncoder(a.stdout)
	encoder.SetIndent("", "  ")

	return encoder.Encode(report)
}

func (a app) printText(report compare.Report) {
	tags := map[compare.Status]string{
		compare.OK: "ok   ", compare.Break: "BREAK", compare.Note: "note ", compare.Skip: "-    ",
	}

	fmt.Fprintf(a.stdout, "\n%s -> %s\n\n", report.Old, report.New)

	for _, check := range report.Checks {
		detail := strings.ReplaceAll(check.Detail, "\n", "\n"+strings.Repeat(" ", detailColumn))
		fmt.Fprintf(a.stdout, "%s  %-15s %s\n", tags[check.Status], check.Name, detail)
	}

	skipped := report.Count(compare.Skip)
	ran := len(report.Checks) - skipped

	if broken := report.Count(compare.Break); broken > 0 {
		fmt.Fprintf(a.stdout, "\n%d of %d checks found a break", broken, ran)
	} else {
		fmt.Fprintf(a.stdout, "\nNo break found in %d checks. This does not prove the swap is safe", ran)
	}

	fmt.Fprintf(a.stdout, ". Not checked: %d. (%.1fs)\n", skipped, report.Seconds)
}
