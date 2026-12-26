package compare

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/phuoctmse/momus/internal/engine"
)

func TestListeningPorts(t *testing.T) {
	t.Parallel()

	const table = `  sl  local_address rem_address   st tx_queue
   0: 00000000:1F90 00000000:0000 0A 00000000
   1: 0100007F:0050 00000000:0000 0A 00000000
   2: 0100007F:1F90 0100007F:9C40 01 00000000
  sl  local_address                         remote_address                        st tx_queue
   0: 00000000000000000000000000000000:1F90 00000000000000000000000000000000:0000 0A 00000000
   1: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 0A 00000000
`

	if got, want := listeningPorts(table), []string{"443", "8080"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUnreadablePortsSkipThePortsCheck(t *testing.T) {
	t.Setenv("DOCKER_HOST", fakeDocker(t, http.StatusOK, ""))

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	var facts Facts

	run := &runner{docker: docker, logf: t.Logf}
	if err = run.readPorts(t.Context(), "id", subject{architecture: "riscv64"}, &facts); err != nil {
		t.Fatalf("the run stopped: %v", err)
	}

	if got := judgePorts(facts, Facts{}); got.Status != Skip || !strings.Contains(got.Detail, "riscv64") {
		t.Errorf("got %+v, want a skip that names the architecture", got)
	}
}
