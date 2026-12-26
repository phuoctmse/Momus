package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type fakeDocker func(*http.Request) string

func (f fakeDocker) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(f(req)))}, nil
}

func TestEverythingCreatedCarriesTheOwner(t *testing.T) {
	t.Parallel()

	var labels []string

	client := &Client{Owner: "someone", http: &http.Client{Transport: fakeDocker(func(req *http.Request) string {
		var body struct {
			Labels map[string]string `json:"Labels"`
		}

		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}

		labels = append(labels, body.Labels[Label])

		return "{}"
	})}}

	if err := client.CreateVolume(t.Context(), "volume"); err != nil {
		t.Fatal(err)
	}

	if _, err := client.Create(t.Context(), Spec{Name: "container"}); err != nil {
		t.Fatal(err)
	}

	if want := []string{client.Owner, client.Owner}; !slices.Equal(labels, want) {
		t.Errorf("label values = %q, want %q", labels, want)
	}
}

func TestCleanFindsEveryOwner(t *testing.T) {
	t.Parallel()

	var filters []string

	client := &Client{Owner: "someone", http: &http.Client{Transport: fakeDocker(func(req *http.Request) string {
		filters = append(filters, req.URL.Query().Get("filters"))

		if strings.HasSuffix(req.URL.Path, "/containers/json") {
			return "[]"
		}

		return "{}"
	})}}

	if _, err := client.Clean(t.Context()); err != nil {
		t.Fatal(err)
	}

	anyOwner := `{"label":["` + Label + `"]}`
	if want := []string{anyOwner, anyOwner}; !slices.Equal(filters, want) {
		t.Errorf("filters = %q, want %q", filters, want)
	}
}
