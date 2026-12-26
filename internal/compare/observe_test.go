package compare

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

func serveAsDocker(t *testing.T, handler http.Handler) string {
	t.Helper()

	socket := filepath.Join(t.TempDir(), "s")

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	config := &http.Server{Handler: handler, ReadHeaderTimeout: time.Minute}
	server := &httptest.Server{Listener: listener, Config: config}
	server.Start()
	t.Cleanup(server.Close)

	return "unix://" + socket
}

func fakeDocker(t *testing.T, topStatus int, message string) string {
	t.Helper()

	return serveAsDocker(t, http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			response.Header().Set("Api-Version", "1.47")

			if strings.HasSuffix(request.URL.Path, "/top") {
				response.WriteHeader(topStatus)

				if message != "" {
					fmt.Fprintf(response, `{"message":%q}`, message)
				}
			}
		}))
}

func TestUnreadableUIDSkipsUser(t *testing.T) {
	const reason = "ps: bad -o argument 'uid', supported arguments: user,group,comm,args,pid"

	t.Setenv("DOCKER_HOST", fakeDocker(t, http.StatusInternalServerError, reason))
	expectUserSkipped(t, reason)
}

func TestUIDErrorWithoutReason(t *testing.T) {
	t.Setenv("DOCKER_HOST", fakeDocker(t, http.StatusInternalServerError, ""))
	expectUserSkipped(t, "no output")
}

func expectUserSkipped(t *testing.T, reason string) {
	t.Helper()

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	var unknown Facts

	run := &runner{docker: docker}
	if err = run.runProbes(t.Context(), "id", &unknown); err != nil {
		t.Fatalf("the run stopped: %v", err)
	}

	known := Facts{UIDs: []string{"999"}}
	for _, pair := range [][2]Facts{{unknown, known}, {known, unknown}, {unknown, unknown}} {
		got := judgeUser(pair[0], pair[1])
		if got.Status != Skip || !strings.Contains(got.Detail, reason) {
			t.Errorf("got %+v, want a skip that says %q", got, reason)
		}
	}
}

func TestStoppedContainerFails(t *testing.T) {
	t.Setenv("DOCKER_HOST", fakeDocker(t, http.StatusConflict, "container id is not running"))

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: docker}
	if err = run.runProbes(t.Context(), "id", &Facts{}); err == nil {
		t.Error("a container that stopped too early was not reported")
	}
}
