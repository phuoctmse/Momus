package engine

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"
)

func frame(stream byte, length uint32, text string) []byte {
	header := binary.BigEndian.AppendUint32([]byte{stream, 0, 0, 0}, length)

	return append(header, text...)
}

func TestStreamsAreKeptApartAndTogether(t *testing.T) {
	t.Parallel()

	got, err := readStreams(bytes.NewReader(bytes.Join(
		[][]byte{frame(2, 8, "careful\n"), frame(1, 1, "4"), frame(2, 6, "again\n"), frame(1, 2, "2\n")}, nil)))

	want := streams{all: "careful\n4again\n2\n", stdout: "42\n", stderr: "careful\nagain\n"}
	if err != nil || got != want {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestStreamsStopAtTheLimitTogether(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", outputLimit)

	got, err := readStreams(bytes.NewReader(slices.Concat(
		frame(1, outputLimit+7, long+"dropped"), frame(2, 11, "dropped too"))))
	if err != nil || got != (streams{all: long, stdout: long}) {
		t.Errorf("kept %d, %d and %d bytes, %v", len(got.all), len(got.stdout), len(got.stderr), err)
	}
}
