package compare

import (
	"reflect"
	"strings"
	"testing"

	"github.com/phuoctmse/momus/internal/engine"
)

func TestSplit(t *testing.T) {
	t.Parallel()

	for command, want := range map[string][]string{
		"":                        nil,
		"  a  b ":                 {"a", "b"},
		`psql -c "select 'x'" ''`: {"psql", "-c", "select 'x'", ""},
		`a\ b '\n'`:               {"a b", `\n`},
	} {
		if got, err := Split(command); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Split(%q) = %q, %v", command, got, err)
		}
	}

	for _, command := range []string{`"a`, `a\`} {
		if _, err := Split(command); err == nil {
			t.Errorf("Split(%q) should fail", command)
		}
	}
}

func TestCheckVolumeRefusesRealData(t *testing.T) {
	t.Parallel()

	for _, volume := range []string{"/srv/db:/data", "pgdata:/data", "data", "/", "//", "/a/..", ""} {
		if CheckVolume(volume) == nil {
			t.Errorf("%q was accepted", volume)
		}
	}

	if err := CheckVolume("/data"); err != nil {
		t.Error(err)
	}
}

func TestMask(t *testing.T) {
	t.Parallel()

	mask := newMasker([]string{
		"POSTGRES_PASSWORD=abc", "PORT=5432", "DEBUG=true", "REGION=ap-southeast-1",
		"DATABASE_URL=postgres://u:p%40ss@db/x",
	})

	got := mask("abc 5432 true ap-southeast-1 postgres://u:p%40ss@db/x p@ss p%40ss")
	if want := "*** 5432 true *** *** *** ***"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMaskHidesEachLineOfAValue(t *testing.T) {
	t.Parallel()

	const value = "line-one\n  line-two\r\n123456\nab\n"

	mask := newMasker([]string{"SIGNING_KEY=" + value, "SETTINGS=debug=on\n5432"})

	for text, want := range map[string]string{
		value:                    "***",
		"log:\nline-two\n123456": "log:\n***\n***",
		`"line-one\nline-two"`:   `"***\n***"`,
		"debug=on 5432 ab":       "*** 5432 ab",
	} {
		if got := mask(text); got != want {
			t.Errorf("mask(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestWritten(t *testing.T) {
	t.Parallel()

	got := written([]engine.Change{
		{Path: "/var", Kind: engine.Modified},
		{Path: "/var/lib", Kind: engine.Modified},
		{Path: "/var/lib/db", Kind: engine.Added},
		{Path: "/var/lib/db/a", Kind: engine.Added},
		{Path: "/app", Kind: engine.Modified},
		{Path: "/app/db.sqlite", Kind: engine.Modified},
		{Path: "/gone", Kind: engine.Deleted},
	})
	if want := []string{"/app/db.sqlite", "/var/lib/db"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestReachablePort(t *testing.T) {
	t.Parallel()

	const randomlyAssigned = "00000000:9C40"

	for address, want := range map[string]string{
		"00000000:1538":                         "5432",
		"00000000000000000000000000000000:0050": "80",
		"0100007F:1538":                         "",
		"0B00007F:1538":                         "",
		"00000000000000000000000001000000:1538": "",
		"0000000000000000FFFF00000100007F:1538": "",
		randomlyAssigned:                        "",
	} {
		if got, _ := reachablePort("0: " + address + " 00000000:0000 0A"); got != want {
			t.Errorf("%s: got %q, want %q", address, got, want)
		}
	}

	if _, ok := reachablePort("0: 00000000:1538 00000000:0000 01"); ok {
		t.Error("an established connection is not a listener")
	}
}

func TestGroup(t *testing.T) {
	t.Parallel()

	one := engine.Tally{Files: 1, Bytes: 10}

	got := group([]Stray{
		{Path: "/d/a", Tally: one}, {Path: "/d/b", Tally: one}, {Path: "/x/y", Tally: one}, {Path: "/d/c", Tally: one},
	})
	if len(got) != 2 || got[0].Path != "/d" || got[0].Bytes != 30 || !strings.HasPrefix(got[1].Path, "/x") {
		t.Errorf("%+v", got)
	}
}
