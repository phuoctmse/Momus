package compare

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/phuoctmse/momus/internal/engine"
)

type loggingDocker struct{ lines []string }

func (f *loggingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	res.Header().Set("Api-Version", "1.47")

	if !strings.HasSuffix(req.URL.Path, "/logs") {
		return
	}

	tail, err := strconv.Atoi(req.URL.Query().Get("tail"))
	if err != nil {
		http.Error(res, err.Error(), http.StatusBadRequest)

		return
	}

	for _, line := range f.lines[max(0, len(f.lines)-tail):] {
		fmt.Fprintf(res, "\x02\x00\x00\x00\x00\x00\x00%c%s\n", len(line)+1, line)
	}
}

func numberedLines(count int) []string {
	lines := make([]string, count)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}

	return lines
}

func TestLogExcerpt(t *testing.T) {
	docker := &loggingDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: client}

	for _, test := range []struct {
		name  string
		lines []string
		want  string
	}{
		{"nothing", nil, ""},
		{"only empty lines", []string{"", ""}, ""},
		{"longer than before", numberedLines(21), "; last log lines:\n" + strings.Join(numberedLines(21), "\n")},
		{"all that fits", numberedLines(25), "; last log lines:\n" + strings.Join(numberedLines(25), "\n")},
		{
			"too long", numberedLines(40),
			"; last log lines, earlier ones are left out:\n" + strings.Join(numberedLines(40)[15:], "\n"),
		},
	} {
		docker.lines = test.lines

		if got := run.logTail(t.Context(), "id"); got != test.want {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}
