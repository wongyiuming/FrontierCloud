package business

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/filelease"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// PreparePublicIngressLease establishes the inode before native inventory pins
// its selected SQLite state. Every acquisition verifies the named inode.
func (r *Repository) PreparePublicIngressLease(ctx context.Context) error {
	release, err := r.ingressLease(ctx, true)
	if err != nil {
		return err
	}
	release()
	return nil
}

// ingressLease orders requests and state changes made by native processes using
// the same SQLite database path.
func (r *Repository) ingressLease(ctx context.Context, exclusive bool) (func(), error) {
	if r.backend != "sqlite" {
		return nil, store.ErrNodeState
	}
	var path string
	if err := r.db.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil || path == "" {
		// Waiting for a pooled connection counts against the caller's deadline.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, store.ErrNodeState
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path) + store.PublicIngressLeaseSuffix
	info, err := root.Lstat(name)
	if err == nil && (!info.Mode().IsRegular() || info.Size() != 0) {
		root.Close()
		return nil, store.ErrNodeState
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		root.Close()
		return nil, err
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		root.Close()
		return nil, err
	}
	opened, err := f.Stat()
	current, statErr := root.Lstat(name)
	if err != nil || statErr != nil || !current.Mode().IsRegular() || current.Size() != 0 || !os.SameFile(opened, current) || info != nil && !os.SameFile(info, opened) {
		f.Close()
		root.Close()
		return nil, store.ErrNodeState
	}
	release, err := filelease.Acquire(ctx, f, exclusive)
	if err != nil {
		root.Close()
		return nil, err
	}
	current, err = root.Lstat(name)
	if err != nil || !current.Mode().IsRegular() || current.Size() != 0 || !os.SameFile(opened, current) {
		release()
		root.Close()
		return nil, store.ErrNodeState
	}
	var once sync.Once
	return func() { once.Do(func() { release(); root.Close() }) }, nil
}

// ingressWrite holds the exclusive gate in the SAME transaction as the
// mutation. It is always acquired before node or relationship row locks.
func (r *Repository) ingressWrite(ctx context.Context, fn func(queryer) error) error {
	if held, ok := ctx.Value(ownerControlContextKey{}).(*ownerControlContext); ok && held.repository == r {
		held.mu.RLock()
		defer held.mu.RUnlock()
		if held.closed {
			return store.ErrNodeState
		}
		if !validOwnerControlLease(held.lease) || held.lease.Check(ctx) != nil {
			return store.ErrNodeState
		}
		original := fn
		fn = func(q queryer) error {
			if err := r.checkOwnerControlMarker(ctx, q, held.lease); err != nil {
				return err
			}
			if err := original(q); err != nil {
				return err
			}
			if held.lease.Check(ctx) != nil {
				return store.ErrNodeState
			}
			return nil
		}
		return r.ingressWriteSQL(ctx, fn)
	}
	r.ownerControlMu.RLock()
	acquire := r.ownerControlAcquire
	r.ownerControlMu.RUnlock()
	if acquire != nil {
		lease, err := acquire(ctx, true)
		if err != nil || !validOwnerControlLease(lease) {
			if validOwnerControlLease(lease) {
				lease.Release()
			}
			return store.ErrNodeState
		}
		defer lease.Release()
		if lease.Check(ctx) != nil {
			return store.ErrNodeState
		}
		original := fn
		fn = func(q queryer) error {
			if err := r.checkOwnerControlMarker(ctx, q, lease); err != nil {
				return err
			}
			if err := original(q); err != nil {
				return err
			}
			if lease.Check(ctx) != nil {
				return store.ErrNodeState
			}
			return nil
		}
	} else {
		original := fn
		fn = func(q queryer) error {
			if err := r.checkOwnerControlMarker(ctx, q, nil); err != nil {
				return err
			}
			return original(q)
		}
	}
	return r.ingressWriteSQL(ctx, fn)
}

// checkOwnerControlMarker executes inside the same transaction as the writer.
// A configured fence with no durable marker is a partial initialization, not
// permission to write. An unconfigured process cannot mutate a marked node.
func (r *Repository) checkOwnerControlMarker(ctx context.Context, q queryer, lease store.OwnerControlLease) error {
	var tag string
	query := "SELECT fence_tag FROM owner_control_fence WHERE singleton=1"
	err := q.QueryRowContext(ctx, query).Scan(&tag)
	if errors.Is(err, sql.ErrNoRows) {
		if lease == nil {
			return nil
		}
		return store.ErrNodeState
	}
	if err != nil || !validOwnerControlLease(lease) {
		return store.ErrNodeState
	}
	if r.verifyOwnerFenceEngine(ctx, q) != nil {
		return store.ErrNodeState
	}
	current, err := lease.Binding(ctx)
	if err != nil || len(tag) != 64 || current != tag {
		return store.ErrNodeState
	}
	return nil
}

func (r *Repository) verifyOwnerFenceEngine(ctx context.Context, q queryer) error {
	if r.backend != "sqlite" {
		return store.ErrNodeState
	}
	return nil
}

func (r *Repository) ingressWriteSQL(ctx context.Context, fn func(queryer) error) error {
	release, err := r.ingressLease(ctx, true)
	if err != nil {
		return err
	}
	defer release()
	return r.write(ctx, fn)
}

type ownerControlContextKey struct{}
type ownerControlContext struct {
	repository *Repository
	lease      store.OwnerControlLease
	mu         sync.RWMutex
	closed     bool
}

// borrowedOwnerControlLease cannot release the caller's exclusive fence. The
// parent token invalidates all borrows before that fence is released.
type borrowedOwnerControlLease struct {
	parent *ownerControlContext
	done   bool // protected by parent.mu
}

func (b *borrowedOwnerControlLease) Check(ctx context.Context) error {
	if b == nil || b.parent == nil || ctx == nil {
		return store.ErrNodeState
	}
	b.parent.mu.RLock()
	defer b.parent.mu.RUnlock()
	if b.parent.closed || b.done || !validOwnerControlLease(b.parent.lease) {
		return store.ErrNodeState
	}
	if b.parent.lease.Check(ctx) != nil || b.parent.repository.checkOwnerControlMarker(ctx, b.parent.repository.db, b.parent.lease) != nil || b.parent.lease.Check(ctx) != nil {
		return store.ErrNodeState
	}
	return nil
}

func (b *borrowedOwnerControlLease) Binding(ctx context.Context) (string, error) {
	if b == nil || b.parent == nil || ctx == nil {
		return "", store.ErrNodeState
	}
	b.parent.mu.RLock()
	defer b.parent.mu.RUnlock()
	if b.parent.closed || b.done || !validOwnerControlLease(b.parent.lease) {
		return "", store.ErrNodeState
	}
	if b.parent.lease.Check(ctx) != nil || b.parent.repository.checkOwnerControlMarker(ctx, b.parent.repository.db, b.parent.lease) != nil {
		return "", store.ErrNodeState
	}
	value, err := b.parent.lease.Binding(ctx)
	if err != nil || b.parent.lease.Check(ctx) != nil {
		return "", store.ErrNodeState
	}
	return value, nil
}

func (b *borrowedOwnerControlLease) Release() {
	if b != nil && b.parent != nil {
		b.parent.mu.Lock()
		b.done = true
		b.parent.mu.Unlock()
	}
}

func validOwnerControlLease(lease store.OwnerControlLease) bool {
	if lease == nil {
		return false
	}
	v := reflect.ValueOf(lease)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return !v.IsNil()
	default:
		return true
	}
}

// heldOwnerWrite is for operations whose caller already holds the
// media-volume lock. It never tries to acquire owner control in reverse order.
// A marked or configured store requires this repository's live exclusive
// context; marker verification and the mutation share one SQL transaction.
func (r *Repository) heldOwnerWrite(ctx context.Context, fn func(queryer) error) error {
	if ctx == nil || fn == nil {
		return store.ErrNodeState
	}
	if held, present := ctx.Value(ownerControlContextKey{}).(*ownerControlContext); present {
		if held == nil || held.repository != r {
			return store.ErrNodeState
		}
		held.mu.RLock()
		defer held.mu.RUnlock()
		if held.closed || !validOwnerControlLease(held.lease) || held.lease.Check(ctx) != nil {
			return store.ErrNodeState
		}
		return r.write(ctx, func(q queryer) error {
			if r.checkOwnerControlMarker(ctx, q, held.lease) != nil {
				return store.ErrNodeState
			}
			if err := fn(q); err != nil {
				return err
			}
			if held.lease.Check(ctx) != nil {
				return store.ErrNodeState
			}
			return nil
		})
	}
	r.ownerControlMu.RLock()
	configured := r.ownerControlAcquire != nil
	r.ownerControlMu.RUnlock()
	if configured {
		return store.ErrNodeState
	}
	return r.write(ctx, func(q queryer) error {
		if r.checkOwnerControlMarker(ctx, q, nil) != nil {
			return store.ErrNodeState
		}
		return fn(q)
	})
}

// WithOwnerControlExclusive holds the same node-local lock as ingressWrite
// before a caller takes a media-volume lock. The context token is private to
// this repository and is checked on each use, including after release.
func (r *Repository) WithOwnerControlExclusive(ctx context.Context, fn func(context.Context) error) error {
	if ctx == nil || fn == nil {
		return store.ErrNodeState
	}
	if held, ok := ctx.Value(ownerControlContextKey{}).(*ownerControlContext); ok && held.repository == r {
		held.mu.RLock()
		closed := held.closed
		held.mu.RUnlock()
		if closed {
			return store.ErrNodeState
		}
		if !validOwnerControlLease(held.lease) || held.lease.Check(ctx) != nil {
			return store.ErrNodeState
		}
		if err := r.checkOwnerControlMarker(ctx, r.db, held.lease); err != nil {
			return err
		}
		return fn(ctx)
	}
	r.ownerControlMu.RLock()
	acquire := r.ownerControlAcquire
	r.ownerControlMu.RUnlock()
	if acquire == nil {
		if err := r.checkOwnerControlMarker(ctx, r.db, nil); err != nil {
			return err
		}
		return fn(ctx)
	}
	lease, err := acquire(ctx, true)
	if err != nil || !validOwnerControlLease(lease) {
		if validOwnerControlLease(lease) {
			lease.Release()
		}
		return store.ErrNodeState
	}
	defer lease.Release()
	if lease.Check(ctx) != nil {
		return store.ErrNodeState
	}
	if err := r.checkOwnerControlMarker(ctx, r.db, lease); err != nil {
		return err
	}
	held := &ownerControlContext{repository: r, lease: lease}
	defer func() {
		held.mu.Lock()
		held.closed = true
		held.mu.Unlock()
	}()
	derived := context.WithValue(ctx, ownerControlContextKey{}, held)
	if err := fn(derived); err != nil {
		return err
	}
	if lease.Check(derived) != nil {
		return store.ErrNodeState
	}
	return nil
}

// ConfigureOwnerControlFence is startup-only, before serving requests or
// starting any writer. No production startup installs it until all processes
// and recovery paths enforce the same local fence and DATA_ROOT ownership.
func (r *Repository) ConfigureOwnerControlFence(acquire func(context.Context, bool) (store.OwnerControlLease, error)) error {
	if acquire == nil {
		return store.ErrNodeState
	}
	r.ownerControlMu.Lock()
	defer r.ownerControlMu.Unlock()
	if r.ownerControlAcquire != nil {
		return store.ErrNodeState
	}
	r.ownerControlAcquire = acquire
	return nil
}

// InitializeOwnerControlMarker is an explicit offline-only operation. The
// caller must already hold the native maintenance fence with all writers
// stopped. It never creates the local lock or repairs a mismatched marker.
func (r *Repository) InitializeOwnerControlMarker(ctx context.Context) error {
	if ctx == nil {
		return store.ErrNodeState
	}
	r.ownerControlMu.RLock()
	acquire := r.ownerControlAcquire
	r.ownerControlMu.RUnlock()
	if acquire == nil {
		return store.ErrNodeState
	}
	lease, err := acquire(ctx, true)
	if err != nil || !validOwnerControlLease(lease) {
		if validOwnerControlLease(lease) {
			lease.Release()
		}
		return store.ErrNodeState
	}
	defer lease.Release()
	tag, err := lease.Binding(ctx)
	if err != nil || len(tag) != 64 {
		return store.ErrNodeState
	}
	return r.ingressWriteSQL(ctx, func(q queryer) error {
		var existing string
		err := q.QueryRowContext(ctx, "SELECT fence_tag FROM owner_control_fence WHERE singleton=1").Scan(&existing)
		if engineErr := r.verifyOwnerFenceEngine(ctx, q); engineErr != nil {
			return engineErr
		}
		if errors.Is(err, sql.ErrNoRows) {
			if _, err = q.ExecContext(ctx, "INSERT INTO owner_control_fence(singleton,fence_tag) VALUES(1,?)", tag); err != nil {
				return err
			}
		} else if err != nil || existing != tag {
			return store.ErrNodeState
		}
		current, err := lease.Binding(ctx)
		if err != nil || current != tag {
			return store.ErrNodeState
		}
		return nil
	})
}

// AcquireOwnerControlShared is available to the owner handler only after the
// caller has installed the local fence. The returned OS lease survives SQL
// connection loss; marker verification is not protection from raw SQL writers.
func (r *Repository) AcquireOwnerControlShared(ctx context.Context) (store.OwnerControlLease, error) {
	if ctx == nil {
		return nil, store.ErrNodeState
	}
	if held, ok := ctx.Value(ownerControlContextKey{}).(*ownerControlContext); ok {
		if held == nil || held.repository != r {
			return nil, store.ErrNodeState
		}
		borrow := &borrowedOwnerControlLease{parent: held}
		held.mu.RLock()
		if held.closed || !validOwnerControlLease(held.lease) {
			held.mu.RUnlock()
			return nil, store.ErrNodeState
		}
		tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err == nil {
			err = r.checkOwnerControlMarker(ctx, tx, held.lease)
			if err == nil {
				err = held.lease.Check(ctx)
			}
			if err == nil {
				err = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
		}
		held.mu.RUnlock()
		if err != nil || borrow.Check(ctx) != nil {
			borrow.Release()
			return nil, store.ErrNodeState
		}
		return borrow, nil
	}
	r.ownerControlMu.RLock()
	acquire := r.ownerControlAcquire
	r.ownerControlMu.RUnlock()
	if acquire == nil {
		return nil, store.ErrNodeState
	}
	lease, err := acquire(ctx, false)
	if err != nil || !validOwnerControlLease(lease) {
		if validOwnerControlLease(lease) {
			lease.Release()
		}
		return nil, store.ErrNodeState
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err == nil {
		err = r.checkOwnerControlMarker(ctx, tx, lease)
		if err == nil {
			err = lease.Check(ctx)
		}
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err != nil {
		lease.Release()
		return nil, store.ErrNodeState
	}
	return lease, nil
}

// A local file lease cannot be silently released by a database disconnect.
// Admission linearizes while the process still holds its shared OS lock.
type sqliteIngressReadLease struct {
	mu      sync.Mutex
	done    bool
	release func()
}

func (l *sqliteIngressReadLease) Commit() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done {
		return store.ErrNodeState
	}
	l.done = true
	l.release()
	return nil
}

func (l *sqliteIngressReadLease) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.done {
		l.done = true
		l.release()
	}
}
