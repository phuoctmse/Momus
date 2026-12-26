package engine

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
)

const (
	unixScheme = "unix://"
	pipeScheme = "npipe://"
	pipePrefix = `\\.\pipe\`
)

type dialFunc func(ctx context.Context, address string) (net.Conn, error)

type endpoint struct {
	address string
	dial    dialFunc
}

func dockerEndpoint() (endpoint, error) {
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = defaultHost
	}

	return parseHost(host)
}

func parseHost(host string) (endpoint, error) {
	if socket, ok := strings.CutPrefix(host, unixScheme); ok {
		return endpoint{socket, dialUnix}, nil
	}

	pipe, ok := strings.CutPrefix(host, pipeScheme)
	if !ok {
		return endpoint{}, fmt.Errorf("DOCKER_HOST=%s: only unix:// and, on Windows, npipe:// are supported", host)
	}

	pipe = strings.ReplaceAll(pipe, "/", `\`)

	name, ok := strings.CutPrefix(pipe, pipePrefix)
	if !ok || name == "" || strings.Contains(name, `\`) {
		return endpoint{}, fmt.Errorf("DOCKER_HOST=%s: want a pipe on this machine, as in npipe:////./pipe/NAME", host)
	}

	return endpoint{pipe, dialPipe}, nil
}

func dialUnix(ctx context.Context, socket string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", socket)
}
