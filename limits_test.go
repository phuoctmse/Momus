package main

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/phuoctmse/momus/internal/compare"
)

func parseOptions(t *testing.T, args ...string) (compare.Options, error) {
	t.Helper()

	var in input
	if err := in.flagSet(io.Discard).Parse(args); err != nil {
		return compare.Options{}, err
	}

	return in.options("old", "new")
}

func TestLimitFlagsReachTheOptions(t *testing.T) {
	t.Parallel()

	options, err := parseOptions(t, "-read-only", "-cap-drop", "NET_RAW", "-cap-drop", "CHOWN", "-memory", "512m")
	if err != nil {
		t.Fatal(err)
	}

	if !options.ReadOnly || !slices.Equal(options.CapDrop, []string{"NET_RAW", "CHOWN"}) || options.Memory != 512<<20 {
		t.Errorf("%+v", options)
	}
}

func TestNoLimitsByDefault(t *testing.T) {
	t.Parallel()

	options, err := parseOptions(t)
	if err != nil {
		t.Fatal(err)
	}

	if options.ReadOnly || len(options.CapDrop) > 0 || options.Memory != 0 {
		t.Errorf("%+v", options)
	}
}

func TestMemoryAcceptsDockerSizes(t *testing.T) {
	t.Parallel()

	for value, want := range map[string]int64{
		"6291456": 6 << 20, "6291456b": 6 << 20, "6144k": 6 << 20, "6m": 6 << 20, "64M": 64 << 20, "2g": 2 << 30,
	} {
		options, err := parseOptions(t, "-memory", value)
		if err != nil || options.Memory != want {
			t.Errorf("-memory %s: got %d, %v; want %d", value, options.Memory, err, want)
		}
	}
}

func TestMemoryRefusesBadSizes(t *testing.T) {
	t.Parallel()

	const malformed, tooSmall, tooLarge = "whole number", "minimum is 6m", "too large"

	for value, want := range map[string]string{
		"": malformed, "m": malformed, "lots": malformed, "-64m": malformed, "-8589934593g": malformed,
		"0.5g": malformed,
		"64mb": malformed, "64t": malformed, "64 m": malformed, "m64": malformed,
		"0": tooSmall, "64": tooSmall, "5m": tooSmall, "6291455": tooSmall,
		"8589934592g": tooLarge, "99999999999999999999": tooLarge,
	} {
		_, err := parseOptions(t, "-memory", value)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("-memory %q: err = %v, want %q", value, err, want)
		}
	}
}
