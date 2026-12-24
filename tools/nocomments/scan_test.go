package nocomments

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"testing/fstest"
)

func TestRepositoryHasNoComments(t *testing.T) {
	t.Parallel()

	const root = "../.."
	if _, err := os.Stat(root + "/go.mod"); err != nil {
		t.Fatal(err)
	}

	findings, err := ScanTree(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}

	for _, found := range findings {
		t.Errorf("%s:%d: comment not allowed: %s", found.File, found.Line, found.Text)
	}
}

type scanCase struct {
	name   string
	source string
	lines  []int
}

func checkCases(t *testing.T, file string, cases []scanCase) {
	t.Helper()

	for _, test := range cases {
		findings, err := Scan(file, []byte(test.source))
		if err != nil {
			t.Errorf("%s: %v", test.name, err)
		}

		var lines []int
		for _, found := range findings {
			lines = append(lines, found.Line)
		}

		if !slices.Equal(lines, test.lines) {
			t.Errorf("%s: comments on lines %v, want %v\n%s", test.name, lines, test.lines, test.source)
		}
	}
}

func TestGo(t *testing.T) {
	t.Parallel()

	const open = "/" + "*"

	checkCases(t, "x.go", []scanCase{
		{"doc comment", "package x\n\n// F does it.\nfunc F() {}\n", []int{3}},
		{"package comment", "// Package x is small.\npackage x\n", []int{1}},
		{"end of line", "package x\n\nvar a = 1 // one\n", []int{3}},
		{"block", "package x\n\n" + open + " a\nb */\nvar a = 1\n", []int{3}},
		{"two in a row", "package x\n\n// a\n// b\nvar a = 1\n", []int{3, 4}},
		{"empty comment", "package x\n//\n", []int{2}},
		{"build tag", "//go:build e2e\n\npackage x\n", nil},
		{"embed", "package x\n\nimport _ \"embed\"\n\n//go:embed a.txt\nvar a string\n", nil},
		{"nolint with linters", "package x\n\nvar a = 1 //nolint:gosec,errcheck\n", nil},
		{"nolint without linter", "package x\n\nvar a = 1 //nolint\n", []int{3}},
		{"nolint with a reason", "package x\n\nvar a = 1 //nolint:gosec // it is fine\n", []int{3}},
		{"nolint with a space", "package x\n\nvar a = 1 // nolint:gosec\n", []int{3}},
		{"other directive", "package x\n\n//go:noinline\nfunc a() {}\n", []int{3}},
		{"inside strings", "package x\n\nvar a, b = \"// no\", `\n// no\n" + open + " no */`\n", nil},
		{"windows line ends", "//go:build e2e\r\n\r\npackage x\r\n\r\n// yes\r\n", []int{5}},
	})

	if _, err := Scan("x.go", []byte("package")); err == nil {
		t.Error("a file that does not parse was accepted")
	}
}

func TestShell(t *testing.T) {
	t.Parallel()

	cases := []scanCase{
		{"shebang only", "#!/bin/sh\necho a\n", nil},
		{"shebang on another line", "#!/bin/sh\n#!/bin/sh\n", []int{2}},
		{"whole line", "#!/bin/sh\n# yes\necho a\n  # yes\n", []int{2, 4}},
		{"directive", "#!/bin/sh\n# shellcheck disable=SC2086\n", []int{2}},
		{"end of line", "#!/bin/sh\necho a # yes\necho a;# yes\n(echo a)# yes\n", []int{2, 3, 4}},
		{"inside a word", "#!/bin/sh\necho a#b $# ${#a} ${a#b} ${a##* } \\# \\ #\n", nil},
		{"quotes", "#!/bin/sh\necho '# no' \"# no\" \"a\\\" # no\" $'it\\'s # no'\n", nil},
		{"quotes over lines", "#!/bin/sh\necho 'a\n# no\n' # yes\necho \"\n# no\n\" # yes\n", []int{4, 7}},
		{"arithmetic", "#!/bin/sh\necho $((16#ff << 2)) $(( (1 + 2) * 3 )) # yes\n# yes\n", []int{2, 3}},
		{"heredoc", "#!/bin/sh\ncat <<EOF # yes\n# no\nEOF\n# yes\n", []int{2, 5}},
		{"quoted heredoc", "#!/bin/sh\ncat <<'E F'\n", nil},
		{"heredoc with tabs", "#!/bin/sh\ncat <<-\"END\" | cat\n\t# no\n\tEND\n# yes\n", []int{5}},
		{"two heredocs", "#!/bin/sh\ncat <<A <<B\n# no\nA\n# no\nB\n# yes\n", []int{7}},
		{"here string", "#!/bin/bash\ncat <<<a\n# yes\n", []int{3}},
		{"command in a string", "#!/bin/sh\necho \"a $(echo b # yes\n) # no\"\n", []int{2}},
		{"nested default", "#!/bin/sh\necho \"${a:-\"b # no\"} # no\" ${a:-'}'} # yes\n", []int{2}},
	}
	checkCases(t, "x.sh", cases)
	checkCases(t, "hook-without-extension", cases)
}

func TestPowerShell(t *testing.T) {
	t.Parallel()

	checkCases(t, "x.ps1", []scanCase{
		{"whole line", "# yes\n$a = 1\n  # yes\n", []int{1, 3}},
		{"directive", "#Requires -Version 5\n#region a\n", []int{1, 2}},
		{"end of line", "$a = 1 # yes\n$a#yes\n$a = 1#yes\nif ($a) { }#yes\n", []int{1, 2, 3, 4}},
		{"block", "<# yes\n# still the same\n#>\n$a = 1 <# yes #> + 2\n", []int{1, 4}},
		{"help", "<#\n.SYNOPSIS\nyes\n#>\nparam()\n", []int{1}},
		{"quotes", "'# no', 'it''s # no', \"# no\", \"a`\" # no\", \"a\"\" # no\"\n", nil},
		{"quotes over lines", "$a = '\n# no\n' # yes\n", []int{3}},
		{"here-string", "$a = @'\n# no\n it's # no\n'@ # yes\n# yes\n", []int{4, 5}},
		{"expandable here-string", "$a = @\"  \n# no \"\"\n\"@\n# yes\n", []int{4}},
		{"empty here-string", "$a = @'\n'@\n# yes\n", []int{3}},
		{"code in a string", "\"a $(b '# no' # yes\n) # no\" # yes\n", []int{1, 2}},
		{"escaped", "echo `# no\n", nil},
		{"braced variable", "${a#no} = 1\n", nil},
	})
}

func TestYAML(t *testing.T) {
	t.Parallel()

	checkCases(t, "x.yml", []scanCase{
		{"whole line", "# yes\na: 1\n  # yes\n", []int{1, 3}},
		{"end of line", "a: 1 # yes\nb: # yes\n  - c # yes\n", []int{1, 2, 3}},
		{"inside a word", "a: b#c\nb: http://x/#c\n", nil},
		{"quotes", "a: \"# no\"\nb: ' # no'\nc: 'it''s # no'\nd: \"a\\\" # no\"\n\"e # no\": 1\n", nil},
		{"after quotes", "a: \"b\" # yes\n- 'c' # yes\n", []int{1, 2}},
		{"apostrophe in plain text", "a: don't # yes\nb: say \"x # yes\n", []int{1, 2}},
		{"comma in plain text", "a: b, \"c # yes\n", []int{1}},
		{"quotes over lines", "a: \"b\n  # no\n  c\" # yes\n", []int{3}},
		{"flow", "a: [b, \"# no\", {c: '# no'}] # yes\nb: [\n  \"# no\", # yes\n]\n", []int{1, 3}},
		{"block scalar", "a: |\n  # no\n\n  b # no\nc: 1 # yes\n", []int{5}},
		{"folded block scalar", "a: >-\n  b\n    # no\n  # no\n# yes\n", []int{5}},
		{"comment after the header", "a: | # yes\n  # no\nb: 1\n", []int{1}},
		{"comment after the block", "a:\n  b: |\n    c\n  # yes\n  d: 1\n", []int{4}},
		{"block scalar in a list", "- run: |\n    # no\n  name: a # yes\n- |\n # no\n- b # yes\n", []int{3, 6}},
		{"empty block scalar", "a: |\nb: 1 # yes\n", []int{2}},
		{"explicit indent", "a: |2-\n    b\n  # no\nc: 1 # yes\n", []int{4}},
		{"tag before the header", "a: !!str |\n  # no\nb: 1 # yes\n", []int{3}},
		{"pipe in plain text", "a: b |\n  # yes\n", []int{2}},
		{"document start", "--- |\n  # no\n", nil},
	})
}

func TestTOML(t *testing.T) {
	t.Parallel()

	checkCases(t, "x.toml", []scanCase{
		{"comments", "# yes\na = 1 # yes\nb = 1#yes\n", []int{1, 2, 3}},
		{"quotes", "a = \"# no \\\" # no\"\nb = '# no \\' # yes\n", []int{2}},
		{"quotes over lines", "a = \"\"\"\n# no \"x\"\n\"\"\"\nb = '''\n# no\n''' # yes\n", []int{6}},
	})
}

func TestScanTreeNamesFileAndLine(t *testing.T) {
	t.Parallel()

	comment := &fstest.MapFile{Data: []byte("a: 1\n# yes\n")}

	findings, err := ScanTree(fstest.MapFS{
		"a.yml": comment, "deep/b.yaml": comment, "README.md": comment, ".git/c.yml": comment, "dist/d.yml": comment,
	})
	if err != nil {
		t.Fatal(err)
	}

	if got, want := fmt.Sprint(findings), "[{a.yml 2 # yes} {deep/b.yaml 2 # yes}]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}

	if _, err := ScanTree(fstest.MapFS{"x.go": {Data: []byte("not go")}}); err == nil {
		t.Error("a Go file that does not parse was accepted")
	}
}
