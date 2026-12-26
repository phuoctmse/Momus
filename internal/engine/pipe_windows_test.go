package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"
)

const (
	pipeDuplex          = 0x3
	pipeTypeMessage     = 0x4
	pipeMaxInstances    = 255
	pipeBufferSize      = 4096
	tokenQuery          = 0x8
	currentThread       = ^uintptr(1)
	errPipeConnected    = syscall.Errno(535)
	errAnonymousToken   = syscall.Errno(1347)
	mustFinishWithin    = 10 * time.Second
	largerThanAnyBuffer = 1 << 20
)

func newPipeName() string { return "momus-test-" + rand.Text() }

func windowsProc(library, name string) *syscall.LazyProc {
	return syscall.NewLazyDLL(library).NewProc(name)
}

type serverPipe struct {
	net.Conn

	handle uintptr
}

func servePipe(name string) (serverPipe, error) {
	path, err := syscall.UTF16PtrFromString(pipePrefix + name)
	if err != nil {
		return serverPipe{}, err
	}

	handle, _, err := windowsProc("kernel32.dll", "CreateNamedPipeW").Call(
		uintptr(unsafe.Pointer(path)), pipeDuplex|syscall.FILE_FLAG_OVERLAPPED, pipeTypeMessage,
		pipeMaxInstances, pipeBufferSize, pipeBufferSize, 0, 0)
	if syscall.Handle(handle) == syscall.InvalidHandle {
		return serverPipe{}, err
	}

	return serverPipe{pipeConn{os.NewFile(handle, pipePrefix+name)}, handle}, nil
}

func (p serverPipe) Read(buffer []byte) (int, error) {
	count, err := p.Conn.Read(buffer)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		err = os.ErrDeadlineExceeded
	}

	return count, err
}

func (p serverPipe) waitForClient() error {
	var (
		overlapped syscall.Overlapped
		count      uint32
	)

	connected, _, err := windowsProc("kernel32.dll", "ConnectNamedPipe").Call(
		p.handle, uintptr(unsafe.Pointer(&overlapped)))
	if connected == 0 && errors.Is(err, syscall.ERROR_IO_PENDING) {
		connected, _, err = windowsProc("kernel32.dll", "GetOverlappedResult").Call(
			p.handle, uintptr(unsafe.Pointer(&overlapped)), uintptr(unsafe.Pointer(&count)), 1)
	}

	if connected != 0 || errors.Is(err, errPipeConnected) {
		return nil
	}

	return err
}

type pipeListener struct {
	name   string
	next   serverPipe
	closed atomic.Bool
}

func (l *pipeListener) Accept() (net.Conn, error) {
	conn := l.next

	err := conn.waitForClient()
	if err != nil || l.closed.Load() {
		return nil, errors.Join(net.ErrClosed, err, conn.Close())
	}

	l.next, err = servePipe(l.name)

	return conn, err
}

func (l *pipeListener) Close() error {
	if l.closed.Swap(true) {
		return nil
	}

	last, err := openPipe(pipePrefix + l.name)
	if err != nil {
		return err
	}

	return last.Close()
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr(pipePrefix + l.name) }

func closeAfter(t *testing.T, closer io.Closer) {
	t.Helper()
	t.Cleanup(func() { closer.Close() })
}

func dockerOverPipe(t *testing.T, routes map[string]http.HandlerFunc) string {
	t.Helper()

	name := newPipeName()

	first, err := servePipe(name)
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(answer http.ResponseWriter, _ *http.Request) {
		answer.Header().Set("Api-Version", "1.50")
	})

	for pattern, handler := range routes {
		mux.HandleFunc(pattern, handler)
	}

	server := &http.Server{Handler: mux, ReadHeaderTimeout: mustFinishWithin}
	stopped := make(chan error, 1)

	go func() { stopped <- server.Serve(&pipeListener{name: name, next: first}) }()

	t.Cleanup(func() {
		if reason := waitFor(t, stopped, "the pipe server"); !errors.Is(reason, http.ErrServerClosed) {
			t.Errorf("the pipe server stopped: %v", reason)
		}
	})
	closeAfter(t, server)

	return "npipe:////./pipe/" + name
}

func connect(t *testing.T) *Client {
	t.Helper()

	client, err := New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(client.http.CloseIdleConnections)

	return client
}

type pipeEnds struct{ server, client net.Conn }

func connectedPipe(t *testing.T) pipeEnds {
	t.Helper()

	name := newPipeName()

	server, err := servePipe(name)
	if err != nil {
		t.Fatal(err)
	}

	closeAfter(t, server)

	client, err := dialPipe(t.Context(), pipePrefix+name)
	if err != nil {
		t.Fatal(err)
	}

	closeAfter(t, client)

	if err = server.waitForClient(); err != nil {
		t.Fatal(err)
	}

	return pipeEnds{server, client}
}

func waitFor(t *testing.T, results <-chan error, what string) error {
	t.Helper()

	select {
	case err := <-results:
		return err
	case <-time.After(mustFinishWithin):
		t.Fatalf("%s did not finish", what)

		return nil
	}
}

func TestExecOverAPipe(t *testing.T) {
	const output = "all is well"

	frame := make([]byte, frameHeaderSize, frameHeaderSize+len(output))
	frame[0] = 1
	binary.BigEndian.PutUint32(frame[frameLengthStart:], uint32(len(output)))
	frame = append(frame, output...)

	for name, finish := range map[string]func(net.Conn) error{
		"server closes": net.Conn.Close,
		"server half-closes with an empty message": func(conn net.Conn) error {
			if _, err := conn.Write(nil); err != nil {
				return err
			}

			_, err := io.Copy(io.Discard, conn)

			return errors.Join(err, conn.Close())
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DOCKER_HOST", dockerOverPipe(t, map[string]http.HandlerFunc{
				"POST /v1.50/containers/box/exec": func(answer http.ResponseWriter, _ *http.Request) {
					fmt.Fprint(answer, `{"Id":"command"}`)
				},
				"POST /v1.50/exec/command/start": func(answer http.ResponseWriter, _ *http.Request) {
					conn, _, err := http.NewResponseController(answer).Hijack()
					if err != nil {
						t.Error(err)

						return
					}

					head := "HTTP/1.1 200 OK\r\nContent-Type: application/vnd.docker.raw-stream\r\n\r\n"
					_, writeErr := conn.Write(append([]byte(head), frame...))

					if err = errors.Join(writeErr, finish(conn)); err != nil {
						t.Error(err)
					}
				},
				"GET /v1.50/exec/command/json": func(answer http.ResponseWriter, _ *http.Request) {
					fmt.Fprint(answer, `{"ExitCode":3}`)
				},
			}))

			result, err := connect(t).Exec(t.Context(), "box", []string{"check"})
			if want := (ExecResult{Code: 3, Output: output, Stdout: output}); err != nil || result != want {
				t.Errorf("got %+v, %v; want %+v", result, err, want)
			}
		})
	}
}

func TestCancelEndsARequestOverAPipe(t *testing.T) {
	arrived, left := make(chan error, 1), make(chan error, 1)

	t.Setenv("DOCKER_HOST", dockerOverPipe(t, map[string]http.HandlerFunc{
		"/v1.50/containers/box/json": func(_ http.ResponseWriter, request *http.Request) {
			arrived <- request.Context().Err()

			<-request.Context().Done()

			left <- request.Context().Err()
		},
	}))

	client := connect(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	failed := make(chan error, 1)

	go func() {
		_, err := client.Inspect(ctx, "box")
		failed <- err
	}()

	if err := waitFor(t, arrived, "sending the request"); err != nil {
		t.Error(err)
	}

	cancel()

	if err := waitFor(t, failed, "the cancelled request"); !errors.Is(err, context.Canceled) {
		t.Errorf("got error %v, want %v", err, context.Canceled)
	}

	if err := waitFor(t, left, "closing the connection"); !errors.Is(err, context.Canceled) {
		t.Errorf("the server saw %v, want %v", err, context.Canceled)
	}
}

func TestPipeReadsWhileItWrites(t *testing.T) {
	t.Parallel()

	pipe := connectedPipe(t)
	sent := bytes.Repeat([]byte("momus"), largerThanAnyBuffer)
	results := make(chan error, 2)

	go func() {
		_, err := io.CopyN(pipe.server, pipe.server, int64(len(sent)))
		results <- err
	}()

	received := make([]byte, len(sent))

	go func() {
		_, err := io.ReadFull(pipe.client, received)
		results <- err
	}()

	written := make(chan error, 1)

	go func() {
		_, err := pipe.client.Write(sent)
		written <- err
	}()

	err := errors.Join(
		waitFor(t, written, "writing"), waitFor(t, results, "one side"), waitFor(t, results, "the other side"))
	if err != nil || !bytes.Equal(received, sent) {
		t.Errorf("the echo differs, or failed: %v", err)
	}
}

func TestPendingPipeReadEnds(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		interrupt func(pipe pipeEnds) error
		want      error
	}{
		"close":        {func(pipe pipeEnds) error { return pipe.client.Close() }, os.ErrClosed},
		"server close": {func(pipe pipeEnds) error { return pipe.server.Close() }, io.EOF},
		"deadline": {func(pipe pipeEnds) error {
			return pipe.client.SetReadDeadline(time.Now())
		}, os.ErrDeadlineExceeded},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			pipe := connectedPipe(t)
			ended := make(chan error, 1)

			go func() {
				_, err := pipe.client.Read(make([]byte, 1))
				ended <- err
			}()

			time.Sleep(50 * time.Millisecond)

			if err := test.interrupt(pipe); err != nil {
				t.Fatal(err)
			}

			if err := waitFor(t, ended, "the read"); !errors.Is(err, test.want) {
				t.Errorf("got error %v, want %v", err, test.want)
			}
		})
	}
}

func TestBusyPipeGivesUp(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		path, begin := connectedPipe(t).client.RemoteAddr().String(), time.Now()

		if _, err := dialPipe(t.Context(), path); !errors.Is(err, errPipeBusy) {
			t.Errorf("got error %v, want %v", err, errPipeBusy)
		}

		if waited := time.Since(begin); waited != pipeBusyTimeout {
			t.Errorf("gave up after %s, want %s", waited, pipeBusyTimeout)
		}

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		begin = time.Now()

		if _, err := dialPipe(ctx, path); err == nil || time.Since(begin) != time.Second {
			t.Errorf("got error %v after %s, want one when the context ends", err, time.Since(begin))
		}
	})
}

func TestBusyPipeIsTriedAgain(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		path := connectedPipe(t).client.RemoteAddr().String()

		time.AfterFunc(time.Second, func() {
			pipe, err := servePipe(strings.TrimPrefix(path, pipePrefix))
			if err != nil {
				t.Error(err)

				return
			}

			closeAfter(t, pipe)
		})

		conn, err := dialPipe(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}

		closeAfter(t, conn)
	})
}

func TestMissingPipe(t *testing.T) {
	name := newPipeName()
	t.Setenv("DOCKER_HOST", "npipe:////./pipe/"+name)

	_, err := New(t.Context())
	if !errors.Is(err, os.ErrNotExist) || !strings.HasPrefix(err.Error(), "cannot reach Docker at "+pipePrefix+name) {
		t.Errorf("got error %v", err)
	}
}

func TestPipeServerCannotActAsTheUser(t *testing.T) {
	t.Parallel()

	name := newPipeName()

	server, err := servePipe(name)
	if err != nil {
		t.Fatal(err)
	}

	closeAfter(t, server)

	client, err := dialPipe(t.Context(), pipePrefix+name)
	if err != nil {
		t.Fatal(err)
	}

	closeAfter(t, client)

	if _, err = client.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}

	if _, err = server.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}

	runtime.LockOSThread()

	defer runtime.UnlockOSThread()

	if done, _, err := windowsProc("advapi32.dll", "ImpersonateNamedPipeClient").Call(server.handle); done == 0 {
		t.Fatal(err)
	}

	var token syscall.Token

	_, _, openErr := windowsProc("advapi32.dll", "OpenThreadToken").Call(
		currentThread, tokenQuery, 1, uintptr(unsafe.Pointer(&token)))

	if done, _, err := windowsProc("advapi32.dll", "RevertToSelf").Call(); done == 0 {
		t.Fatal(err)
	}

	if !errors.Is(openErr, errAnonymousToken) {
		t.Errorf("a pipe server could use the user's identity: %v, token %d", openErr, token)
	}
}
