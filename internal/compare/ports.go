package compare

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/phuoctmse/momus/internal/engine"
)

const (
	socketStateListen  = "0A"
	socketStateField   = 3
	ipv4HexLen         = 8
	ipv6Loopback       = "00000000000000000000000001000000"
	ipv4InIPv6Prefix   = "0000000000000000FFFF0000"
	loopbackSuffix     = "7F"
	firstEphemeralPort = 32768
)

func (r *runner) readPorts(ctx context.Context, id string, side subject, facts *Facts) error {
	name := "momus-" + r.runID + "-" + side.side + "-ports"
	defer r.removeContainer(ctx, name)

	sockets, err := r.docker.Sockets(ctx, engine.SocketQuery{
		Name: name, Image: side.image, Architecture: side.architecture, Container: id,
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}

	if err != nil {
		facts.PortsError = "momus could not read the open ports: " + said(Probe{Output: err.Error()})

		return nil
	}

	facts.Ports = listeningPorts(sockets)

	return nil
}

func listeningPorts(sockets string) []string {
	ports := map[string]bool{}

	for line := range strings.Lines(sockets) {
		if port, ok := reachablePort(line); ok {
			ports[port] = true
		}
	}

	return slices.Sorted(maps.Keys(ports))
}

func reachablePort(socketLine string) (string, bool) {
	fields := strings.Fields(socketLine)
	if len(fields) <= socketStateField || fields[socketStateField] != socketStateListen {
		return "", false
	}

	address, hexPort, ok := strings.Cut(fields[1], ":")
	if !ok || isLoopback(address) {
		return "", false
	}

	port, err := strconv.ParseUint(hexPort, 16, 16)
	if err != nil || port >= firstEphemeralPort {
		return "", false
	}

	return strconv.FormatUint(port, 10), true
}

func isLoopback(address string) bool {
	isIPv4 := len(address) == ipv4HexLen || strings.HasPrefix(address, ipv4InIPv6Prefix)

	return address == ipv6Loopback || (isIPv4 && strings.HasSuffix(address, loopbackSuffix))
}
