package media

import (
	"context"
	"sync"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// Hold the same shared filesystem lease as ordinary media reads through
// selection or admission. Recheck journal and recovery state before commit.
type ingressReadLease struct {
	mu      sync.Mutex
	service *Service
	release func()
}

func (s *Service) AcquireIngressRead(ctx context.Context) (node.IngressPrerequisiteLease, error) {
	if ctx == nil || s == nil || s.root == nil || s.repository == nil {
		return nil, store.ErrNodeState
	}
	release, err := s.acquire(ctx, false)
	if err != nil {
		return nil, err
	}
	lease := &ingressReadLease{service: s, release: release}
	if err := lease.Check(ctx); err != nil {
		lease.Release()
		return nil, err
	}
	return lease, nil
}

func (l *ingressReadLease) Check(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ctx == nil || ctx.Err() != nil || l.release == nil {
		return store.ErrNodeState
	}
	return l.service.ready()
}

func (l *ingressReadLease) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.release != nil {
		l.release()
		l.release = nil
	}
}
