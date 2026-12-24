package main

import (
	"context"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"testing"
)

func TestVersionLine(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	build := func(version string, settings ...debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{GoVersion: "go1.27.5", Main: debug.Module{Version: version}, Settings: settings}
	}
	rev := debug.BuildSetting{Key: "vcs.revision", Value: sha}
	for _, tc := range []struct {
		name     string
		override string
		info     *debug.BuildInfo
		want     string
	}{
		{"go install of a tag records no commit", "", build("v0.1.0"),
			"momus v0.1.0 (commit unknown, go1.27.5)"},
		{"build in a checkout", "", build("v0.1.0+dirty", rev),
			"momus v0.1.0+dirty (commit " + sha + ", go1.27.5)"},
		{"release build sets the version", "v0.2.0", build("(devel)", rev),
			"momus v0.2.0 (commit " + sha + ", go1.27.5)"},
		{"no version recorded", "", build(""),
			"momus (devel) (commit unknown, go1.27.5)"},
	} {
		if got := versionLine(tc.override, tc.info); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestVersionFlagPrintsToStdoutAndExitsZero(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	args, stdout := os.Args, os.Stdout
	defer func() { os.Args, os.Stdout = args, stdout }()
	os.Args, os.Stdout = []string{"momus", "-version"}, w

	code := run(context.Background())
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("no build information")
	}
	if bi.GoVersion != runtime.Version() {
		t.Fatalf("build information says %s, runtime says %s", bi.GoVersion, runtime.Version())
	}
	if want := versionLine("", bi) + "\n"; string(out) != want {
		t.Errorf("stdout %q, want %q", out, want)
	}
}
