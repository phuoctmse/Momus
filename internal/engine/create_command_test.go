package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (answer roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return answer(req) }

func TestCreateSendsTheCommandOnlyWhenThereIsOne(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		command []string
		want    string
	}{
		{nil, ""},
		{[]string{}, ""},
		{[]string{"serve", "a b"}, `["serve","a b"]`},
	} {
		var body map[string]json.RawMessage

		client := &Client{apiVersion: "1.44", http: &http.Client{Transport: roundTrip(
			func(req *http.Request) (*http.Response, error) {
				err := json.NewDecoder(req.Body).Decode(&body)
				answer := io.NopCloser(strings.NewReader(`{"Id":"1"}`))

				return &http.Response{StatusCode: http.StatusCreated, Body: answer}, err
			},
		)}}

		id, err := client.Create(t.Context(), Spec{Image: "image", Command: test.command})
		if err != nil || id != "1" {
			t.Fatalf("id %q, err %v", id, err)
		}

		if sent, present := body["Cmd"]; string(sent) != test.want || present != (test.want != "") {
			t.Errorf("command %q: sent Cmd %s (present: %t), want %q", test.command, sent, present, test.want)
		}
	}
}
