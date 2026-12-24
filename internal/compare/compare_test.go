package compare

import (
	"reflect"
	"strings"
	"testing"

	"github.com/phuoctmse/momus/internal/engine"
)

func TestSplit(t *testing.T) {
	for in, want := range map[string][]string{
		"":                        nil,
		"  a  b ":                 {"a", "b"},
		`psql -c "select 'x'" ''`: {"psql", "-c", "select 'x'", ""},
		`a\ b '\n'`:               {"a b", `\n`},
	} {
		if got, err := Split(in); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Split(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{`"a`, `a\`} {
		if _, err := Split(in); err == nil {
			t.Errorf("Split(%q) should fail", in)
		}
	}
}

func TestCheckVolumeRefusesRealData(t *testing.T) {
	for _, p := range []string{"/srv/db:/data", "pgdata:/data", "data", "/", "//", "/a/..", ""} {
		if CheckVolume(p) == nil {
			t.Errorf("%q was accepted", p)
		}
	}
	if err := CheckVolume("/data"); err != nil {
		t.Error(err)
	}
}

func TestMask(t *testing.T) {
	m := newMasker([]string{"POSTGRES_PASSWORD=abc", "PORT=5432", "DEBUG=true", "REGION=ap-southeast-1", "DATABASE_URL=postgres://u:p%40ss@db/x"})
	got := m("abc 5432 true ap-southeast-1 postgres://u:p%40ss@db/x p@ss p%40ss")
	if want := "*** 5432 true *** *** *** ***"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestWritten(t *testing.T) {
	got := written([]engine.Change{{Path: "/var", Kind: 0}, {Path: "/var/lib", Kind: 0}, {Path: "/var/lib/db", Kind: 1},
		{Path: "/var/lib/db/a", Kind: 1}, {Path: "/app", Kind: 0}, {Path: "/app/db.sqlite", Kind: 0}, {Path: "/gone", Kind: 2}})
	if want := []string{"/app/db.sqlite", "/var/lib/db"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseListen(t *testing.T) {
	for addr, want := range map[string]string{
		"00000000:1538":                         "5432",
		"00000000000000000000000000000000:0050": "80",
		"0100007F:1538":                         "",
		"0B00007F:1538":                         "",
		"00000000000000000000000001000000:1538": "",
		"0000000000000000FFFF00000100007F:1538": "",
		"00000000:9C40":                         "", // 40000, randomly assigned
	} {
		if got, _ := parseListen("0: " + addr + " 00000000:0000 0A"); got != want {
			t.Errorf("%s: got %q, want %q", addr, got, want)
		}
	}
	if _, ok := parseListen("0: 00000000:1538 00000000:0000 01"); ok {
		t.Error("an established connection is not a listener")
	}
}

func TestGroup(t *testing.T) {
	one := engine.Tally{Files: 1, Bytes: 10}
	got := group([]Stray{{"/d/a", one}, {"/d/b", one}, {"/x/y", one}, {"/d/c", one}})
	if len(got) != 2 || got[0].Path != "/d" || got[0].Bytes != 30 || !strings.HasPrefix(got[1].Path, "/x") {
		t.Errorf("%+v", got)
	}
}
