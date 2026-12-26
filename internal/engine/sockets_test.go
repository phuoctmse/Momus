package engine

import (
	"archive/tar"
	"bytes"
	"debug/elf"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const socketTable = "  sl  local_address rem_address   st\n   0: 00000000:1F90 00000000:0000 0A\n"

type readerDocker struct {
	exitCode string
	output   string
	calls    []string
	created  map[string]any
	copied   tar.Header
	program  []byte
}

func (f *readerDocker) answer(t *testing.T, req *http.Request) string {
	t.Helper()

	call := req.Method + " " + path.Base(req.URL.Path)
	f.calls = append(f.calls, call)

	switch call {
	case "POST create":
		if err := json.NewDecoder(req.Body).Decode(&f.created); err != nil {
			t.Error(err)
		}

		return `{"Id":"reader"}`
	case "PUT archive":
		archive := tar.NewReader(req.Body)

		header, err := archive.Next()
		if err != nil {
			t.Fatal(err)
		}

		f.copied = *header

		if f.program, err = io.ReadAll(archive); err != nil {
			t.Error(err)
		}
	case "POST wait":
		return `{"StatusCode":` + f.exitCode + `}`
	case "GET logs":
		length := uint32(len(f.output) & 0xffffff)

		return string(frame(1, length, f.output))
	}

	return ""
}

func (f *readerDocker) read(t *testing.T, architecture string) (string, error) {
	t.Helper()

	client := &Client{Owner: "someone", http: &http.Client{Transport: fakeDocker(
		func(req *http.Request) string { return f.answer(t, req) },
	)}}

	return client.Sockets(t.Context(), SocketQuery{
		Name: "name", Image: "image", Architecture: architecture, Container: "target",
	})
}

func TestSocketsRunsAProgramNextToTheContainer(t *testing.T) {
	t.Parallel()

	docker := &readerDocker{exitCode: "0", output: socketTable}

	got, err := docker.read(t, "amd64")
	if err != nil || got != socketTable {
		t.Errorf("got %q, %v", got, err)
	}

	if want := []string{"POST create", "PUT archive", "POST start", "POST wait", "GET logs"}; !slices.Equal(
		docker.calls, want) {
		t.Errorf("calls = %q, want %q", docker.calls, want)
	}

	if !bytes.HasPrefix(docker.program, []byte(elf.ELFMAG)) || docker.copied.Mode != 0o755 {
		t.Errorf("copied %+v that starts with %q", docker.copied, docker.program[:min(4, len(docker.program))])
	}
}

func TestSocketReaderCanDoNothingElse(t *testing.T) {
	t.Parallel()

	docker := &readerDocker{exitCode: "0", output: socketTable}
	if _, err := docker.read(t, "arm64"); err != nil {
		t.Fatal(err)
	}

	want := map[string]any{
		"Image": "image", "Entrypoint": []any{"/momus-sockets"}, "User": "65534:65534", "WorkingDir": "/",
		"Labels":      map[string]any{Label: "someone"},
		"Healthcheck": map[string]any{"Test": []any{"NONE"}},
		"HostConfig": map[string]any{
			"NetworkMode": "container:target", "CapDrop": []any{"ALL"}, "SecurityOpt": []any{"no-new-privileges"},
			"LogConfig": map[string]any{"Type": "json-file"},
		},
	}
	if !reflect.DeepEqual(docker.created, want) {
		t.Errorf("created %v, want %v", docker.created, want)
	}
}

func TestSocketsRefusesWhatItCannotTrust(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ architecture, exitCode, output, want string }{
		{"riscv64", "0", socketTable, "momus has no program for riscv64 images"},
		{"", "0", socketTable, "momus has no program for unknown images"},
		{"../amd64.s", "0", socketTable, "momus has no program for ../amd64.s images"},
		{"amd64", "1", socketTable, "exit code 1"},
		{"amd64", "0", "", "printed no table"},
		{"amd64", "0", socketTable + strings.Repeat("x", outputLimit), "too many sockets"},
	} {
		docker := &readerDocker{exitCode: test.exitCode, output: test.output}

		got, err := docker.read(t, test.architecture)
		if err == nil || !strings.Contains(err.Error(), test.want) || got != "" {
			t.Errorf("%+.60v: got %q, %v", test, got, err)
		}
	}
}

func TestSocketReadersAreSmallPrograms(t *testing.T) {
	t.Parallel()

	for architecture, machine := range map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64} {
		content, err := socketReaders.ReadFile("sockets/" + architecture)
		if err != nil {
			t.Fatal(err)
		}

		program, err := elf.NewFile(bytes.NewReader(content))
		if err != nil {
			t.Fatalf("%s: %v", architecture, err)
		}

		if program.Machine != machine || len(program.Progs) != 1 || program.Progs[0].Flags != elf.PF_R|elf.PF_X {
			t.Errorf("%s: %v with %+v", architecture, program.Machine, program.Progs)
		}
	}
}
