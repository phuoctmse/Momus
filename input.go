package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phuoctmse/momus/internal/compare"
)

const (
	defaultTimeout   = 60 * time.Second
	defaultSettle    = 3 * time.Second
	defaultStopGrace = 10 * time.Second
)

const (
	kilobyte      = 1 << 10
	megabyte      = 1 << 20
	gigabyte      = 1 << 30
	minimumMemory = 6 * megabyte
)

type list []string

func (l *list) String() string { return strings.Join(*l, ",") }

func (l *list) Set(value string) error {
	*l = append(*l, value)

	return nil
}

type input struct {
	env, volumes               list
	user, command              string
	ready, write, read, health string
	timeout, settle, stopGrace time.Duration
	allowNetwork               bool
	readOnly                   bool
	capDrop                    list
	memory                     int64
	asJSON                     bool
	showVersion                bool
}

func (in *input) flagSet(output io.Writer) *flag.FlagSet {
	flags := flag.NewFlagSet("momus", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() {
		fmt.Fprint(output, usage)
		flags.PrintDefaults()
	}
	flags.Var(&in.env, "e",
		"environment variable `NAME=VALUE`, or NAME to take it from your shell; repeatable")
	flags.Var(&in.volumes, "v",
		"`path` inside the container to keep in a temporary volume; repeatable "+
			"(default: the old image's VOLUMEs, or the new one's if it has none)")
	flags.StringVar(&in.user, "user", "", "run both images as this `uid[:gid]`")
	flags.StringVar(&in.command, "command", "",
		"`command` that both images run instead of their own CMD, like command in your Compose file")
	flags.StringVar(&in.ready, "ready", "", "`command` that succeeds once the service is ready")
	flags.StringVar(&in.write, "write", "", "`command` that stores some data")
	flags.StringVar(&in.read, "read", "", "`command` that prints that data")
	flags.StringVar(&in.health, "health", "",
		"health `command` from your Compose file; runs through /bin/sh like CMD-SHELL")
	flags.DurationVar(&in.timeout, "timeout", defaultTimeout, "how long an image may take to become ready")
	flags.DurationVar(&in.settle, "settle", defaultSettle,
		"how long an image must stay up when there is no -ready and no HEALTHCHECK")
	flags.DurationVar(&in.stopGrace, "stop-timeout", defaultStopGrace, "how long an image may take to stop")
	flags.BoolVar(&in.allowNetwork, "allow-network", false,
		"give the containers network access; they can then reach real systems")
	flags.BoolVar(&in.readOnly, "read-only", false, "make the root file system of both images read-only")
	flags.Var(&in.capDrop, "cap-drop",
		"Linux `capability` to take from both images, such as NET_RAW, or ALL; repeatable")
	flags.Func("memory", "memory limit for each container, a `size` such as 512m; no swap on top (default: no limit)",
		in.setMemory)
	flags.BoolVar(&in.asJSON, "json", false, "print the report as JSON")
	flags.BoolVar(&in.showVersion, "version", false, "print the version, commit and Go version, then exit")

	return flags
}

func (in *input) setMemory(value string) error {
	size, err := parseSize(value)
	if err != nil {
		return err
	}

	if size < minimumMemory {
		return errors.New("the minimum is 6m")
	}

	in.memory = size

	return nil
}

func parseSize(text string) (int64, error) {
	lower := strings.ToLower(text)
	digits := strings.TrimRight(lower, "bkmg")

	units := map[string]int64{"": 1, "b": 1, "k": kilobyte, "m": megabyte, "g": gigabyte}
	unit, known := units[lower[len(digits):]]

	count, err := strconv.ParseInt(digits, 10, 64)
	if errors.Is(err, strconv.ErrRange) || known && count > math.MaxInt64/unit {
		return 0, errors.New("too large")
	}

	if err != nil || !known || count < 0 {
		return 0, errors.New("want a whole number with b, k, m or g, such as 512m")
	}

	return count * unit, nil
}

func (in *input) options(oldImage, newImage string) (compare.Options, error) {
	options := compare.Options{
		Old: oldImage, New: newImage,
		User:    in.user,
		Timeout: in.timeout, Settle: in.settle, StopGrace: in.stopGrace,
		AllowNetwork: in.allowNetwork,
		ReadOnly:     in.readOnly, CapDrop: in.capDrop, Memory: in.memory,
	}

	if err := in.addEnv(&options); err != nil {
		return options, err
	}

	if err := in.addVolumes(&options); err != nil {
		return options, err
	}

	if err := in.addCommands(&options); err != nil {
		return options, err
	}

	if len(options.Write) > 0 && len(options.Read) == 0 {
		return options, errors.New("-write needs -read, to see whether the data is still there")
	}

	return options, nil
}

func (in *input) addEnv(options *compare.Options) error {
	for _, variable := range in.env {
		if !strings.Contains(variable, "=") {
			value, ok := os.LookupEnv(variable)
			if !ok {
				return fmt.Errorf("-e %s: not set in your shell", variable)
			}

			variable += "=" + value
		}

		options.Env = append(options.Env, variable)
	}

	return nil
}

func (in *input) addVolumes(options *compare.Options) error {
	for _, volume := range in.volumes {
		if err := compare.CheckVolume(volume); err != nil {
			return err
		}

		target := path.Clean(volume)
		if !slices.Contains(options.Volumes, target) {
			options.Volumes = append(options.Volumes, target)
		}
	}

	return nil
}

func (in *input) addCommands(options *compare.Options) error {
	for _, command := range []struct {
		name, line string
		argv       *[]string
	}{
		{"command", in.command, &options.Command},
		{"ready", in.ready, &options.Ready},
		{"write", in.write, &options.Write},
		{"read", in.read, &options.Read},
	} {
		argv, err := compare.Split(command.line)
		if err != nil {
			return fmt.Errorf("-%s: %w", command.name, err)
		}

		*command.argv = argv
	}

	if in.health != "" {
		options.Health = []string{"/bin/sh", "-c", in.health}
	}

	return nil
}
