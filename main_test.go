package main

import (
	"bytes"
	"runtime"
	"runtime/debug"
	"testing"
)

func TestVersionLine(t *testing.T) {
	t.Parallel()

	const sha = "0123456789abcdef0123456789abcdef01234567"

	build := func(version string, settings ...debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{GoVersion: "go1.27.5", Main: debug.Module{Version: version}, Settings: settings}
	}
	revision := debug.BuildSetting{Key: "vcs.revision", Value: sha}

	for _, test := range []struct {
		name     string
		override string
		info     *debug.BuildInfo
		want     string
	}{
		{
			"go install of a tag records no commit", "", build("v0.1.0"),
			"momus v0.1.0 (commit unknown, go1.27.5)",
		},
		{
			"build in a checkout", "", build("v0.1.0+dirty", revision),
			"momus v0.1.0+dirty (commit " + sha + ", go1.27.5)",
		},
		{
			"release build sets the version", "v0.2.0", build("(devel)", revision),
			"momus v0.2.0 (commit " + sha + ", go1.27.5)",
		},
		{
			"no version recorded", "", build(""),
			"momus (devel) (commit unknown, go1.27.5)",
		},
	} {
		if got := versionLine(test.override, test.info); got != test.want {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestVersionFlagPrintsToStdoutAndExitsZero(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer

	code := app{stdout: &stdout, stderr: &stderr}.run(t.Context(), []string{"-version"})
	if code != exitNothingBroke || stderr.Len() > 0 {
		t.Errorf("exit code %d, want %d; stderr %q", code, exitNothingBroke, stderr.String())
	}

	build, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("no build information")
	}

	if build.GoVersion != runtime.Version() {
		t.Fatalf("build information says %s, runtime says %s", build.GoVersion, runtime.Version())
	}

	if want := versionLine("", build) + "\n"; stdout.String() != want {
		t.Errorf("stdout %q, want %q", stdout.String(), want)
	}
}
