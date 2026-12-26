package compare

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

type dockerWithoutCommand struct{ missingIn string }

func (f *dockerWithoutCommand) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	const notFound = `{"message":"exec: \"ping\": executable file not found in $PATH"}`

	res.Header().Set("Api-Version", "1.47")

	id := path.Base(path.Dir(req.URL.Path))

	switch path.Base(req.URL.Path) {
	case "create":
		id = "old"
		if strings.Contains(req.URL.Query().Get("name"), "-new-") {
			id = "new"
		}
	case "start":
		if strings.Contains(req.URL.Path, "/exec/"+f.missingIn+"/") {
			http.Error(res, notFound, http.StatusBadRequest)
		}

		return
	case "changes":
		fmt.Fprint(res, `[]`)

		return
	case "archive":
		http.Error(res, `{"message":"no such path"}`, http.StatusNotFound)

		return
	case "logs":
		return
	default:
	}

	answer := engine.Container{
		ID: id, State: engine.ContainerState{Running: true}, Config: engine.ContainerConfig{Image: id},
	}
	if err := json.NewEncoder(res).Encode(answer); err != nil {
		http.Error(res, err.Error(), http.StatusInternalServerError)
	}
}

func TestMissingReadyCommandStopsTheRun(t *testing.T) {
	docker := &dockerWithoutCommand{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	for _, image := range []string{"old", "new"} {
		docker.missingIn = image
		options := Options{Old: "old", New: "new", Ready: []string{"ping"}, Timeout: time.Minute}

		report, err := Run(t.Context(), client, options, t.Logf)
		if err == nil {
			t.Errorf("missing in %s: no error, but %+v", image, report.Checks)

			continue
		}

		if _, ok := errors.AsType[*BaselineError](err); ok {
			t.Errorf("missing in %s: the image is blamed: %v", image, err)
		}

		if want := "the -ready command is not in " + image + ";"; !strings.Contains(err.Error(), want) {
			t.Errorf("missing in %s: err = %v, want %q", image, err, want)
		}
	}
}

func imageWithVolumes(paths ...string) engine.Image {
	volumes := map[string]struct{}{}
	for _, volume := range paths {
		volumes[volume] = struct{}{}
	}

	return engine.Image{Config: engine.ImageConfig{Volumes: volumes}}
}

func TestChooseVolumes(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name               string
		given              []string
		oldImage, newImage engine.Image
		want               []string
		says               string
	}{
		{"given", []string{"/given"}, imageWithVolumes("/old"), imageWithVolumes("/new"), []string{"/given"}, ""},
		{"from the old image", nil, imageWithVolumes("/b", "/a"), imageWithVolumes("/new"), []string{"/a", "/b"}, ""},
		{"from the new image", nil, imageWithVolumes(), imageWithVolumes("/new"), []string{"/new"}, "/new"},
		{"none", nil, imageWithVolumes(), imageWithVolumes(), nil, ""},
	} {
		var said string

		run := &runner{
			options: Options{Volumes: test.given},
			logf:    func(format string, args ...any) { said += fmt.Sprintf(format, args...) },
		}

		if err := run.chooseVolumes(test.oldImage, test.newImage); err != nil {
			t.Errorf("%s: %v", test.name, err)
		}

		if !slices.Equal(run.options.Volumes, test.want) {
			t.Errorf("%s: volumes = %q, want %q", test.name, run.options.Volumes, test.want)
		}

		if (said == "") != (test.says == "") || !strings.Contains(said, test.says) {
			t.Errorf("%s: progress = %q, want it to mention %q", test.name, said, test.says)
		}
	}
}

func TestReadNeedsAVolume(t *testing.T) {
	t.Parallel()

	run := &runner{options: Options{Read: []string{"get"}}, logf: t.Logf}

	err := run.chooseVolumes(imageWithVolumes(), imageWithVolumes())
	if err == nil || !strings.Contains(err.Error(), "name one with -v") {
		t.Errorf("err = %v, want advice to use -v", err)
	}
}
