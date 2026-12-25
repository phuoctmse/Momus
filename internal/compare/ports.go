package compare

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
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

func listeningPorts(pid int, containerID string) ([]string, bool) {
	cgroup, err := readProcessFile(pid, "cgroup")
	if err != nil || !strings.Contains(cgroup, containerID) {
		return nil, false
	}

	ports := map[string]bool{}

	for _, table := range []string{"tcp", "tcp6"} {
		sockets, err := readProcessFile(pid, "net/"+table)
		if err != nil {
			continue
		}

		for _, line := range strings.Split(sockets, "\n")[1:] {
			if port, ok := reachablePort(line); ok {
				ports[port] = true
			}
		}
	}

	return slices.Sorted(maps.Keys(ports)), true
}

func readProcessFile(pid int, name string) (string, error) {
	content, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, name))

	return string(content), err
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
