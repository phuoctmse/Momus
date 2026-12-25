package engine

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
	"time"
)

const (
	defaultHost = "npipe:////./pipe/docker_engine"

	errPipeBusy        = syscall.Errno(231)
	pipeBusyTimeout    = 10 * time.Second
	pipeRetryInterval  = 10 * time.Millisecond
	securityQOSPresent = 0x00100000
	securityAnonymous  = 0
	pipeAccess         = syscall.GENERIC_READ | syscall.GENERIC_WRITE
	pipeFlags          = syscall.FILE_FLAG_OVERLAPPED | securityQOSPresent | securityAnonymous
)

type pipeAddr string

func (pipeAddr) Network() string { return "pipe" }

func (a pipeAddr) String() string { return string(a) }

type pipeConn struct{ *os.File }

func (c pipeConn) LocalAddr() net.Addr { return pipeAddr(c.Name()) }

func (c pipeConn) RemoteAddr() net.Addr { return pipeAddr(c.Name()) }

func dialPipe(ctx context.Context, path string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, pipeBusyTimeout)
	defer cancel()

	for {
		pipe, err := openPipe(path)
		if err == nil {
			return pipeConn{pipe}, nil
		}

		if !errors.Is(err, errPipeBusy) {
			return nil, err
		}

		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(pipeRetryInterval):
		}
	}
}

func openPipe(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}

	handle, err := syscall.CreateFile(name, pipeAccess, 0, nil, syscall.OPEN_EXISTING, pipeFlags, 0)
	if err != nil {
		return nil, err
	}

	return os.NewFile(uintptr(handle), path), nil
}
