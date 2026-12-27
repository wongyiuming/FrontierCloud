package certmanager

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/certificate"
)

const (
	renewRequest = "renew\n"
	renewTimeout = 4 * time.Minute
)

// RenewalResult keeps the operator request outcome separate from the current
// certificate. A failed renewal can leave a valid previous generation online.
type RenewalResult struct {
	Result  string `json:"result"`
	RetryAt int64  `json:"retry_at,omitempty"`
	certificate.View
}

// RequestRenewal is only available to the local container operator. There is
// no caller-supplied identity, issuer, path, or command on this channel.
func RequestRenewal() (RenewalResult, error) {
	return requestRenewal(filepath.Join(PrivateDirectory, "renew.sock"))
}

func requestRenewal(socket string) (RenewalResult, error) {
	unavailable := RenewalResult{Result: "controller_unavailable"}
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return unavailable, errors.New("certificate renewal socket unavailable")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(renewTimeout + 5*time.Second))
	if _, err = io.WriteString(conn, renewRequest); err != nil {
		return unavailable, errors.New("certificate renewal request failed")
	}
	if err = conn.(*net.UnixConn).CloseWrite(); err != nil {
		return unavailable, errors.New("certificate renewal request incomplete")
	}
	var result RenewalResult
	if json.NewDecoder(io.LimitReader(conn, 8192)).Decode(&result) != nil {
		return RenewalResult{Result: "outcome_unknown"}, errors.New("check certificate-status before retrying")
	}
	if result.Result != "verified" {
		return result, errors.New("certificate renewal not verified")
	}
	return result, nil
}

// Never queue a second forced issuance behind an in-flight request. The
// operator can disconnect without aborting the controller's publication.
func (m *Manager) startRenewalSocket() func() {
	listener, err := listenControl(filepath.Join(m.opt.private, "renew.sock"), 0600)
	if err != nil {
		slog.Warn("operator TLS renewal unavailable", "code", "renew_socket")
		return func() {}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		listener.Close()
		return func() {}
	}
	m.wg.Go(func() {
		var busy sync.Mutex
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			request, err := io.ReadAll(io.LimitReader(conn, int64(len(renewRequest)+1)))
			if err != nil || string(request) != renewRequest {
				conn.Close()
				continue
			}
			reply := func(result RenewalResult) {
				defer conn.Close()
				_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
				_ = json.NewEncoder(conn).Encode(result)
			}
			if !busy.TryLock() {
				reply(RenewalResult{Result: "busy", View: m.Status()})
				continue
			}
			m.wg.Go(func() {
				result := m.renewNow()
				busy.Unlock()
				reply(result)
			})
		}
	})
	return func() { listener.Close() }
}

func (m *Manager) renewNow() (result RenewalResult) {
	start := time.Now()
	defer func() {
		if result.Result != "verified" {
			result.View = m.Status()
		}
		m.mu.Lock()
		result.RetryAt = m.journal.RetryAt
		m.mu.Unlock()
		level := slog.LevelInfo
		if result.Result != "verified" && result.Result != "busy" && result.Result != "retry_later" {
			level = slog.LevelWarn
		}
		slog.Log(m.ctx, level, "operator TLS renewal finished", "profile", m.opt.profile, "result", result.Result,
			"state", result.State, "code", result.LastError, "elapsed_ms", time.Since(start).Milliseconds())
	}()
	m.mu.Lock()
	busy := m.attempt != nil && !m.attempt.finished
	retry := m.journal.RetryAt
	before := m.view.Fingerprint
	m.mu.Unlock()
	if busy {
		return RenewalResult{Result: "busy"}
	}
	if retry > start.Unix() {
		return RenewalResult{Result: "retry_later"}
	}
	slog.Info("operator TLS renewal started", "profile", m.opt.profile)
	ctx, cancel := context.WithTimeout(m.ctx, renewTimeout)
	defer cancel()
	if err := m.cfg.RenewCertSync(ctx, m.opt.host, true); err != nil {
		return RenewalResult{Result: "issuance_failed"}
	}
	// RenewCertSync writes storage only. Update CertMagic's one-entry cache
	// so automatic maintenance uses the replacement's lifetime and ARI.
	cert, err := m.cfg.CacheManagedCertificate(ctx, m.opt.host)
	if err != nil {
		return RenewalResult{Result: "cache_unavailable"}
	}
	target := fingerprint(&cert.Certificate)
	// The ordinary observer is the only publisher. Its independent handshake
	// must prove that the edge actually serves this specific new certificate.
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		v := m.Status()
		if v.State == Active && v.HTTPSReady && v.ServingMatches && v.Fingerprint == target && target != before {
			return RenewalResult{Result: "verified", View: v}
		}
		select {
		case <-ctx.Done():
			return RenewalResult{Result: "serving_unverified"}
		case <-tick.C:
		}
	}
}
