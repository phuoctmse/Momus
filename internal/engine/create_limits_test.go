package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type recordingDocker struct {
	inspected string
	sent      map[string]any
}

func (f *recordingDocker) RoundTrip(req *http.Request) (*http.Response, error) {
	answer := f.inspected

	if req.Method == http.MethodPost {
		answer = `{"Id":"abc"}`

		var body struct {
			HostConfig map[string]any `json:"HostConfig"`
		}

		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}

		f.sent = body.HostConfig
	}

	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(answer))}, nil
}

func TestCreateSendsTheLimits(t *testing.T) {
	t.Parallel()

	const limit = 64 << 20

	for _, test := range []struct {
		name string
		spec Spec
		want map[string]any
	}{
		{
			"no limits are Docker's defaults",
			Spec{},
			map[string]any{"ReadonlyRootfs": false, "CapDrop": nil, "Memory": 0.0, "MemorySwap": 0.0},
		},
		{
			"every limit, and no swap on top of the memory",
			Spec{ReadOnly: true, CapDrop: []string{"ALL"}, Memory: limit},
			map[string]any{
				"ReadonlyRootfs": true, "CapDrop": []any{"ALL"}, "Memory": float64(limit), "MemorySwap": float64(limit),
			},
		},
	} {
		docker := &recordingDocker{inspected: `{"HostConfig":{"Memory":67108864}}`}

		id, err := (&Client{http: &http.Client{Transport: docker}}).Create(t.Context(), test.spec)
		if err != nil || id != "abc" {
			t.Errorf("%s: id %q, err %v", test.name, id, err)
		}

		for key, want := range test.want {
			if got := docker.sent[key]; !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %s = %v, want %v", test.name, key, got, want)
			}
		}
	}
}

func TestCreateRefusesADroppedMemoryLimit(t *testing.T) {
	t.Parallel()

	docker := &recordingDocker{inspected: `{"HostConfig":{"Memory":0}}`}

	_, err := (&Client{http: &http.Client{Transport: docker}}).Create(t.Context(), Spec{Memory: 64 << 20})
	if err == nil || !strings.Contains(err.Error(), "memory limit") {
		t.Errorf("err = %v", err)
	}
}
