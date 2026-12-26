package compare

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

type dyingDocker struct {
	dies    string
	mutex   sync.Mutex
	created map[string]int
	dead    bool
}

func (f *dyingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	res.Header().Set("Api-Version", "1.47")

	id := path.Base(path.Dir(req.URL.Path))

	switch path.Base(req.URL.Path) {
	case "create":
		var body creation
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			http.Error(res, err.Error(), http.StatusBadRequest)

			return
		}

		f.created[body.Image]++
		fmt.Fprintf(res, `{"Id":"%s-%d"}`, body.Image, f.created[body.Image])
	case "exec", "top":
		if id == f.dies {
			f.dead = true

			http.Error(res, `{"message":"container `+id+` is not running"}`, http.StatusConflict)

			return
		}

		fmt.Fprint(res, `{"Id":"command","Processes":[["1","0"]]}`)
	case "json":
		fmt.Fprintf(res, `{"State":{"Running":%t,"ExitCode":3}}`, id != f.dies || !f.dead)
	case "changes":
		fmt.Fprint(res, `[]`)
	case "archive":
		if err := tar.NewWriter(res).WriteHeader(&tar.Header{Name: "value", Typeflag: tar.TypeReg}); err != nil {
			http.Error(res, err.Error(), http.StatusInternalServerError)
		}
	case "logs", "start":
	default:
		fmt.Fprint(res, `{}`)
	}
}

func TestExitAfterReady(t *testing.T) {
	const exited = "became ready, then exited with code 3"

	docker := &dyingDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	read := []string{"get"}

	for _, test := range []struct {
		dies   string
		read   []string
		check  string
		want   Status
		detail string
	}{
		{"none", read, checkStart, OK, "both start"},
		{"new-1", read, checkStart, Break, "the new image " + exited},
		{"new-1", nil, checkStart, Break, "the new image " + exited},
		{"new-2", read, checkRecreate, Break, "after recreating the container, the new image " + exited},
		{"new-3", read, checkOldData, Break, "on data written by the old image, the new image " + exited},
		{"old-2", read, checkRecreate, Skip, "the old image does not restart on its own data either"},
	} {
		docker.dies, docker.dead, docker.created = test.dies, false, map[string]int{}

		options := Options{Old: "old", New: "new", Volumes: []string{"/data"}, Read: test.read, Timeout: time.Minute}

		report, err := Run(t.Context(), client, options, t.Logf)
		if err != nil {
			t.Errorf("%s dies: %v", test.dies, err)

			continue
		}

		expectCheck(t, report.Checks, test.check, judgeCase{
			name: test.dies + " dies", want: test.want, detail: test.detail,
		})
	}
}

func TestOldExitAfterReady(t *testing.T) {
	docker := &dyingDocker{dies: "old-1", created: map[string]int{}}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	options := Options{Old: "old", New: "new", Volumes: []string{"/data"}, Read: []string{"get"}, Timeout: time.Minute}

	_, err = Run(t.Context(), client, options, t.Logf)
	if _, ok := errors.AsType[*BaselineError](err); !ok || !strings.Contains(err.Error(), "exited with code 3") {
		t.Errorf("err = %v, want a baseline error with the exit code", err)
	}
}
