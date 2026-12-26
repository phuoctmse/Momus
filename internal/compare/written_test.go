package compare

import (
	"testing"

	"github.com/phuoctmse/momus/internal/engine"
)

func TestTallyLeavesOutTheMountsBelow(t *testing.T) {
	t.Parallel()

	mounts := []engine.ContainerMount{
		{Type: "volume", Destination: "/data"},
		{Type: "volume", Destination: "/data/deep"},
		{Type: "volume", Destination: "/database"},
	}

	for _, test := range []struct {
		place, source string
		files         []engine.File
		want          Tally
	}{
		{"/data", "/data/.", []engine.File{{Name: "./a", Bytes: 1}, {Name: "./deep/b", Bytes: 2}}, Tally{1, 1}},
		{"/data/", "/data//.", []engine.File{{Name: "./a", Bytes: 1}, {Name: "./deep/b", Bytes: 2}}, Tally{1, 1}},
		{"/data", "/data/.", []engine.File{{Name: "./deeper/c", Bytes: 4}}, Tally{1, 4}},
		{"/data/deep", "/data/deep/.", []engine.File{{Name: "./b", Bytes: 2}}, Tally{1, 2}},
		{"/data", "/data", []engine.File{{Name: "data/a", Bytes: 1}, {Name: "data/deep/b", Bytes: 2}}, Tally{1, 1}},
		{"/etc/one", "/etc/one", []engine.File{{Name: "one", Bytes: 3}}, Tally{1, 3}},
	} {
		found := withoutMounts(test.files, test.source, mountsBelow(test.place, mounts))
		if got := tallyBelow(test.place, found, mounts); got != test.want {
			t.Errorf("%s: tally of %v = %+v, want %+v", test.source, test.files, got, test.want)
		}
	}
}
