package nocomments

import (
	"bytes"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

type Finding struct {
	File string
	Line int
	Text string
}

var (
	allowedGoComment = regexp.MustCompile(`^//(go:build \S.*|go:embed \S.*|nolint:[a-z0-9_]+(,[a-z0-9_]+)*)$`)
	shellShebang     = regexp.MustCompile(`^#!.*\b(ba|da|k|z)?sh\b`)
)

func ScanTree(tree fs.FS) ([]Finding, error) {
	var findings []Finding

	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir() && slices.Contains([]string{".git", "dist"}, entry.Name()):
			return fs.SkipDir
		case !entry.Type().IsRegular():
			return nil
		}

		source, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}

		found, err := Scan(name, source)
		findings = append(findings, found...)

		return err
	})

	return findings, err
}

func Scan(name string, source []byte) ([]Finding, error) {
	source = bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))

	var offsets []int

	switch path.Ext(name) {
	case ".go":
		return scanGo(name, source)
	case ".sh", ".bash":
		offsets = shellComments(string(source))
	case ".ps1", ".psm1", ".psd1":
		offsets = powerShellComments(string(source))
	case ".yml", ".yaml":
		offsets = yamlComments(string(source))
	case ".toml":
		offsets = tomlComments(string(source))
	default:
		if !shellShebang.Match(source) {
			return nil, nil
		}

		offsets = shellComments(string(source))
	}

	return findingsAt(name, string(source), offsets), nil
}

func scanGo(name string, source []byte) ([]Finding, error) {
	files := token.NewFileSet()

	parsed, err := parser.ParseFile(files, name, source, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}

	var findings []Finding

	for _, group := range parsed.Comments {
		for _, comment := range group.List {
			if !allowedGoComment.MatchString(comment.Text) {
				line := files.PositionFor(comment.Pos(), false).Line
				findings = append(findings, Finding{name, line, firstLine(comment.Text)})
			}
		}
	}

	return findings, nil
}

func findingsAt(name, source string, offsets []int) []Finding {
	findings := make([]Finding, 0, len(offsets))

	for _, offset := range offsets {
		findings = append(findings, Finding{
			File: name,
			Line: strings.Count(source[:offset], "\n") + 1,
			Text: firstLine(source[offset:]),
		})
	}

	return findings
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")

	return line
}
