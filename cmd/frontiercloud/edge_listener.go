package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/filelease"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
)

const builtinEdgeAddress = "unix:" + network.BuiltinEdgeSocket

func listenHTTP(address string) (net.Listener, error) {
	if address != builtinEdgeAddress {
		return net.Listen("tcp", address)
	}
	return listenEdgeSocket(network.BuiltinEdgeSocket)
}

type edgeListener struct {
	net.Listener
	release func()
}

func (l *edgeListener) Close() error {
	err := l.Listener.Close()
	l.release()
	return err
}

// The socket volume survives an unclean container exit. Only its exclusive
// writer may unlink a stale socket. A concurrent startup must leave the live
// listener intact, even when both processes share the same Unix credentials.
func listenEdgeSocket(path string) (net.Listener, error) {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	release, err := filelease.Try(dir, true)
	if err != nil {
		return nil, fmt.Errorf("lock edge socket directory: %w", err)
	}
	if info, statErr := os.Lstat(path); statErr == nil {
		if info.Mode()&os.ModeSocket == 0 {
			release()
			return nil, errors.New("unexpected file at the edge socket path")
		}
		err = os.Remove(path)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		err = statErr
	}
	if err != nil {
		release()
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		release()
		return nil, err
	}
	if err = os.Chmod(path, 0660); err != nil {
		listener.Close()
		release()
		return nil, err
	}
	return &edgeListener{Listener: listener, release: release}, nil
}

func edgeHealthResponse(client *http.Client, path string) (*http.Response, error) {
	client.Transport = &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}
	request, err := http.NewRequest(http.MethodGet, "http://localhost/health/ready", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("X-Real-IP", "127.0.0.1")
	return client.Do(request)
}
