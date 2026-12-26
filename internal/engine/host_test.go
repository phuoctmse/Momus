package engine

import (
	"strings"
	"testing"
)

func TestParseHostFindsTheAddress(t *testing.T) {
	t.Parallel()

	for host, want := range map[string]string{
		"unix:///var/run/docker.sock":               "/var/run/docker.sock",
		"npipe:////./pipe/docker_engine":            `\\.\pipe\docker_engine`,
		"npipe:////./pipe/dockerDesktopLinuxEngine": `\\.\pipe\dockerDesktopLinuxEngine`,
		`npipe://\\.\pipe\docker_engine`:            `\\.\pipe\docker_engine`,
	} {
		found, err := parseHost(host)
		if err != nil || found.address != want {
			t.Errorf("%s: got %q, %v; want %q", host, found.address, err, want)
		}
	}
}

func TestParseHostRefusesOtherHosts(t *testing.T) {
	t.Parallel()

	const (
		unsupported = "only unix:// and, on Windows, npipe:// are supported"
		notLocal    = "want a pipe on this machine, as in npipe:////./pipe/NAME"
	)

	for host, want := range map[string]string{
		"tcp://127.0.0.1:2375":                    unsupported,
		"ssh://user@server":                       unsupported,
		"/var/run/docker.sock":                    unsupported,
		"npipe:////server/pipe/docker_engine":     notLocal,
		"npipe:////./pipe/../UNC/server/pipe/any": notLocal,
		"npipe:////./pipe/":                       notLocal,
		"npipe:////./C:/file":                     notLocal,
		"npipe://./pipe/docker_engine":            notLocal,
		"npipe://docker_engine":                   notLocal,
		"npipe://":                                notLocal,
	} {
		_, err := parseHost(host)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "DOCKER_HOST="+host) {
			t.Errorf("%s: got error %v, want %q", host, err, want)
		}
	}
}

func TestDefaultHostIsValid(t *testing.T) {
	t.Parallel()

	if _, err := parseHost(defaultHost); err != nil {
		t.Error(err)
	}
}
