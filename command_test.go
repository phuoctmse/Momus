package main

import (
	"io"
	"slices"
	"strings"
	"testing"
)

func TestCommandFlag(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name string
		args []string
		want []string
	}{
		{"not given", nil, nil},
		{"empty", []string{"-command", ""}, nil},
		{"only spaces", []string{"-command", "  "}, nil},
		{"one empty argument", []string{"-command", `""`}, []string{""}},
		{"split without a shell", []string{"-command", `serve "a b" $HOME`}, []string{"serve", "a b", "$HOME"}},
	} {
		var in input

		if err := in.flagSet(io.Discard).Parse(test.args); err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}

		options, err := in.options("old", "new")
		if err != nil || !slices.Equal(options.Command, test.want) {
			t.Errorf("%s: got %q (%v), want %q", test.name, options.Command, err, test.want)
		}
	}
}

func TestCommandFlagRefusesAnUnfinishedQuoteWithoutRepeatingIt(t *testing.T) {
	t.Parallel()

	in := input{command: `serve --password "s3cr3t`}

	_, err := in.options("old", "new")
	if err == nil || !strings.HasPrefix(err.Error(), "-command: ") || strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("err = %v", err)
	}
}
