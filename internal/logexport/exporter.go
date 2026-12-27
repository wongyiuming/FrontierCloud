package logexport

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/logsafe"
)

const batchSize = 64

// One worker per Web process. Neither request handlers nor the private
// Nginx listener ever wait for an outbound connection.
type Exporter struct {
	endpoint, role, instance string
	headers                  http.Header
	client                   *http.Client
	local                    *slog.Logger
	queue                    chan Event
	queueFull                atomic.Uint64
	stop, done               chan struct{}
	cancel                   context.CancelFunc
	closeOnce                sync.Once

	// Only the delivery worker touches these counters.
	rejected    uint64
	lastFailure string
}

func Start(endpoint, dir, inline, role, instance string, local *slog.Logger) (*Exporter, error) {
	if endpoint == "" {
		return nil, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") {
		return nil, errors.New("invalid OTLP HTTPS endpoint")
	}
	h, err := headers(dir, inline)
	if err != nil {
		return nil, errors.New("invalid OTLP credentials")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		MaxIdleConns: 1, IdleConnTimeout: 60 * time.Second, MaxResponseHeaderBytes: 16 << 10, DisableCompression: true}
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Exporter{endpoint: endpoint, role: role, instance: instance, headers: h, client: client, local: local,
		queue: make(chan Event, 256), stop: make(chan struct{}), done: make(chan struct{}), cancel: cancel}
	go e.run(ctx)
	return e, nil
}

func (e *Exporter) Emit(event Event) {
	select {
	case e.queue <- event:
	default:
		e.queueFull.Add(1)
	}
}

func (e *Exporter) Close(cause error) {
	e.closeOnce.Do(func() {
		// main logs the error locally after serve returns. Queue only its
		// safe classification before the worker drains its last batch.
		if cause != nil && e.local.Enabled(context.Background(), slog.LevelError) {
			e.Emit(Event{Time: time.Now(), Component: "web", Level: slog.LevelError,
				Message: "FrontierCloud stopped", ErrorType: logsafe.ErrorType(cause)})
		}
		close(e.stop)
		timer := time.AfterFunc(2*time.Second, e.cancel)
		<-e.done
		timer.Stop()
		e.cancel()
	})
}

func (e *Exporter) run(ctx context.Context) {
	defer close(e.done)
	defer e.client.CloseIdleConnections()
	nextReport := time.Time{}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	batch := make([]Event, 0, batchSize)
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.stop:
			// Bound shutdown even if another logger still has the handler.
			for n := len(e.queue); n > 0 && ctx.Err() == nil; n-- {
				batch = append(batch, <-e.queue)
				if len(batch) == batchSize {
					e.flush(ctx, batch, false)
					batch = batch[:0]
				}
			}
			if len(batch) > 0 {
				e.flush(ctx, batch, false)
			}
			return
		case item := <-e.queue:
			batch = append(batch, item)
			if len(batch) < batchSize {
				continue
			}
		case <-tick.C:
		}
		if len(batch) > 0 {
			e.flush(ctx, batch, true)
			batch = batch[:0]
		}
		if (e.queueFull.Load() > 0 || e.rejected > 0) && time.Now().After(nextReport) {
			e.reportDrops()
			nextReport = time.Now().Add(time.Minute)
		}
	}
}

// Never send collector errors back to that collector. Keep only the final
// failed delivery category and aggregate counts, even during long outages.
func (e *Exporter) reportDrops() {
	overflow := e.queueFull.Swap(0)
	e.local.Warn("OTLP log records dropped", "count", overflow+e.rejected, "queue_full", overflow, "last_delivery_failure", e.lastFailure)
	e.rejected, e.lastFailure = 0, ""
}

func (e *Exporter) flush(ctx context.Context, batch []Event, retry bool) {
	data, err := marshalBatch(batch, e.role, e.instance)
	if err != nil {
		e.rejected += uint64(len(batch))
		e.lastFailure = "encoding"
		return
	}
	rejected, again, reason := e.post(ctx, data, len(batch))
	if retry && again {
		select {
		case <-time.After(time.Second):
			rejected, _, reason = e.post(ctx, data, len(batch))
		case <-ctx.Done():
		case <-e.stop:
		}
	}
	if rejected > 0 {
		e.rejected += uint64(rejected)
		e.lastFailure = reason
	}
}

// Only a transport failure or an OTLP retryable status can replay a batch.
// A partial success has already committed records and must never be replayed.
func (e *Exporter) post(ctx context.Context, data []byte, size int) (int, bool, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(data))
	if err != nil {
		return size, false, "request"
	}
	req.Header = e.headers.Clone()
	req.Header.Set("Content-Type", "application/x-protobuf")
	res, err := e.client.Do(req)
	if err != nil {
		return size, true, "transport"
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 429, 502, 503, 504:
		return size, true, "http_" + strconv.Itoa(res.StatusCode)
	case http.StatusOK:
		const limit = 64 << 10
		response, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if err != nil || len(response) > limit {
			return size, false, "invalid_response"
		}
		n, err := partialRejected(response)
		if err != nil || n > int64(size) {
			return size, false, "invalid_response"
		}
		if n > 0 {
			return int(n), false, "partial_success"
		}
		return 0, false, ""
	default:
		return size, false, "http_" + strconv.Itoa(res.StatusCode)
	}
}
