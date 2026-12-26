package main

import (
	"slices"
	"testing"
)

func TestRepeatedVolumeIsUsedOnce(t *testing.T) {
	t.Parallel()

	in := input{volumes: list{"/data", "/data/", "/srv//db", "/srv/db", "/data/sub"}}

	options, err := in.options("old", "new")
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"/data", "/srv/db", "/data/sub"}; !slices.Equal(options.Volumes, want) {
		t.Errorf("got %q, want %q", options.Volumes, want)
	}
}
