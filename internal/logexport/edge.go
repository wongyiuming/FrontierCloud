package logexport

import (
	"errors"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/filelease"
)

// ListenEdge accepts best-effort datagrams on the private Web/Nginx volume.
// The caller supplies the same nonblocking queue used by Handler.
func ListenEdge(path string, emit func(Event)) (func(), error) {
	if emit == nil {
		return nil, errors.New("missing edge log emitter")
	}
	// net/http can release the HTTP directory lease before the log reader
	// stops. Keep our own lock inode across restarts and process crashes.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	release, err := filelease.Try(lock, true)
	if err != nil {
		return nil, err
	}
	conn, err := bindEdge(path)
	if err != nil {
		release()
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Reject oversized packets even when Read silently truncates one.
		var packet [129]byte
		for {
			n, err := conn.Read(packet[:])
			if err != nil {
				return
			}
			if n < len(packet) {
				if event, ok := edgeEvent(string(packet[:n])); ok {
					emit(event)
				}
			}
		}
	}()
	return sync.OnceFunc(func() {
		conn.Close()
		<-done
		os.Remove(path)
		release()
	}), nil
}

func bindEdge(path string) (*net.UnixConn, error) {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("unexpected file at edge log socket path")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0660); err != nil {
		conn.Close()
		os.Remove(path)
		return nil, err
	}
	return conn, nil
}

// Discard the syslog header. Only the four fields in the dedicated access
// format can enter the queue. Never accept arbitrary paths from the socket.
func edgeEvent(line string) (Event, bool) {
	_, message, ok := strings.Cut(line, " fcedge: ")
	if !ok {
		return Event{}, false
	}
	fields := strings.SplitN(message, " ", 5)
	if len(fields) != 4 {
		return Event{}, false
	}
	switch fields[1] {
	case "/api/v1/media/stream", "/api/v1/karaoke/recordings", "/api/v1/media/music/category",
		"/api/v1/media/admin/*", "/api/v1/media/*", "/api/v1/karaoke/*",
		"/internal/v1/media/*", "/internal/v1/storage/*",
		"/internal/v1/*", "/static/*", "/health", "/metrics", "/other":
	default:
		return Event{}, false
	}
	status, err := strconv.Atoi(fields[2])
	if err != nil || len(fields[2]) != 3 || status < 100 || status > 599 {
		return Event{}, false
	}
	// Nginx request_time is seconds with exactly three decimal places.
	seconds, fraction, _ := strings.Cut(fields[3], ".")
	millis, err := strconv.ParseUint(seconds+fraction, 10, 53)
	if err != nil || seconds == "" || len(fraction) != 3 || millis > uint64((1<<63-1)/time.Millisecond) {
		return Event{}, false
	}
	event := Event{Time: time.Now(), Level: slog.LevelInfo, Component: "nginx",
		Message: "request_completed", Route: strings.Clone(fields[1]), Status: status, DurationMS: float64(millis)}
	event.read(slog.String("method", fields[0]))
	return event, event.Method == fields[0]
}
