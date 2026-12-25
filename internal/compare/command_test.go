package compare

import (
	"archive/tar"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

type creation struct {
	Image string   `json:"image"`
	Cmd   []string `json:"cmd"`
}

type creationRecorder struct {
	mutex   sync.Mutex
	created []creation
}

func (f *creationRecorder) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	res.Header().Set("Api-Version", "1.44")

	switch {
	case strings.HasSuffix(req.URL.Path, "/containers/create"):
		var body creation
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			http.Error(res, err.Error(), http.StatusBadRequest)

			return
		}

		f.mutex.Lock()
		f.created = append(f.created, body)
		f.mutex.Unlock()

		fmt.Fprint(res, `{"Id":"1"}`)
	case strings.HasSuffix(req.URL.Path, "/changes"):
		fmt.Fprint(res, `[]`)
	case strings.HasSuffix(req.URL.Path, "/archive"):
		if err := tar.NewWriter(res).WriteHeader(&tar.Header{Name: "value", Typeflag: tar.TypeReg}); err != nil {
			http.Error(res, err.Error(), http.StatusInternalServerError)
		}
	default:
		fmt.Fprint(res, `{"State":{"Running":true}}`)
	}
}

func TestCommandReachesEveryContainer(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	fake := &creationRecorder{}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: fake, ReadHeaderTimeout: time.Minute}}
	server.Start()
	t.Cleanup(server.Close)
	t.Setenv("DOCKER_HOST", "unix://"+socket)

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	command := []string{"serve", "s3cr3t"}
	options := Options{Old: "old", New: "new", Volumes: []string{"/data"}, Command: command, Timeout: time.Minute}

	if _, err = Run(t.Context(), docker, options, t.Logf); err != nil {
		t.Fatal(err)
	}

	runs := map[string]int{}

	for _, container := range fake.created {
		runs[container.Image]++

		if !slices.Equal(container.Cmd, command) {
			t.Errorf("%s ran %q, want %q", container.Image, container.Cmd, command)
		}
	}

	if runs["old"] != 2 || runs["new"] != 3 {
		t.Errorf("containers = %v, want 2 old and 3 new", runs)
	}
}
