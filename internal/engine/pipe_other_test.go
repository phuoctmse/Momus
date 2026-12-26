//go:build !windows

package engine

import (
	"strings"
	"testing"
)

func TestPipeIsRefusedOutsideWindows(t *testing.T) {
	t.Setenv("DOCKER_HOST", "npipe:////./pipe/docker_engine")

	_, err := New(t.Context())
	if err == nil || !strings.Contains(err.Error(), "npipe:// works only on Windows") {
		t.Errorf("got error %v", err)
	}
}
