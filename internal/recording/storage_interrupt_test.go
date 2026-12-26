package recording

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
)

type interruptRecordingRead func()

func (stop interruptRecordingRead) Read([]byte) (int, error) {
	stop()
	return 0, io.EOF
}

func assertRecordingReleased(t *testing.T, s *Storage, db *sqlite.Store, user, rel, id string) {
	t.Helper()
	ctx := t.Context()
	if row, e := db.Recordings().Recording(ctx, id); e != nil || row != nil {
		t.Fatal("remaining recording", row, e)
	}
	if u, e := db.Karaoke().UserByID(ctx, user); e != nil || u == nil || u.Used != 0 {
		t.Fatal("user charge", u, e)
	}
	if m, e := db.Pool().Members(ctx); e != nil || len(m) != 1 || m[0].Used != 0 || m[0].Reserved != 0 {
		t.Fatal("member charge", m, e)
	}
	name, e := Path(rel, user, id)
	if e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{name, ".recording-" + id + ".part", ".recording-" + id + ".json", ".recording-" + id + ".deleted"} {
		if _, e := s.root.Lstat(n); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("leftover", n, e)
		}
	}
}

func TestLocalRecordingBlockedUploadReleasesReservation(t *testing.T) {
	for _, phase := range []string{"while-reading", "reopen-before-link", "reopen-after-link", "reopen-after-cancel", "refund-before-commit", "refund-after-commit"} {
		t.Run(phase, func(t *testing.T) {
			s, db, user, rel := storageFixture(t)
			ctx := t.Context()
			id := strings.Repeat("3", 32)
			v := reserve(t, s, db, user.ID, id, 4)
			ban := func() {
				if e := db.Karaoke().MutateUser(ctx, user.ID, "ban", 0, store.KaraokeAudit{}); e != nil {
					t.Fatal(e)
				}
			}
			if phase == "while-reading" || strings.HasPrefix(phase, "refund-") {
				body := io.MultiReader(strings.NewReader("da"), interruptRecordingRead(ban), strings.NewReader("ta"))
				unlock, e := s.Lock(id)
				if e != nil {
					t.Fatal(e)
				}
				upload, cancel := context.WithCancel(ctx)
				defer cancel()
				if phase != "while-reading" {
					s.repo = interruptedRecordingDelete{db.Recordings(), cancel, phase == "refund-after-commit"}
				}
				_, e = s.Upload(upload, rel, v, body, store.NodeAudit{})
				unlock()
				if phase == "while-reading" {
					if !errors.Is(e, store.ErrUserBlocked) {
						t.Fatal("upload not rejected", e)
					}
					if e = s.Ready(ctx); e != nil {
						t.Fatal("unrelated recordings blocked", e)
					}
					assertRecordingReleased(t, s, db, user.ID, rel, id)
				} else if !errors.Is(e, context.Canceled) {
					t.Fatal("refund interruption", e)
				}
			} else {
				data := []byte("data")
				digest := sha256.Sum256(data)
				receipt := store.RecordingReceipt{ID: id, Bytes: v.Bytes, SHA256: hex.EncodeToString(digest[:])}
				stage := ".recording-" + id + ".part"
				if e := s.root.WriteFile(stage, data, 0600); e != nil {
					t.Fatal(e)
				}
				if e := s.writeJournal(journal{Version: 1, Operation: "upload", Recording: v, Relationship: rel, MemberID: rel, UserID: user.ID, Receipt: receipt}); e != nil {
					t.Fatal(e)
				}
				if phase != "reopen-before-link" {
					name, _ := Path(rel, user.ID, id)
					if e := s.makeParents(name); e != nil {
						t.Fatal(e)
					}
					if e := s.root.Link(stage, name); e != nil {
						t.Fatal(e)
					}
				}
				ban()
				if phase == "reopen-after-cancel" {
					if _, e := db.Recordings().StageRecordingDeletion(ctx, user.ID, id, true, store.KaraokeAudit{}); e != nil {
						t.Fatal(e)
					}
				}
			}
			reopened, e := NewContext(ctx, s.root, db.Recordings(), db.Nodes())
			if e != nil {
				t.Fatal("reopen with ban", e)
			}
			if e = reopened.Recover(ctx); e != nil {
				t.Fatal("replay", e)
			}
			assertRecordingReleased(t, reopened, db, user.ID, rel, id)
			if u, e := db.Karaoke().UserByID(ctx, user.ID); e != nil || u.Status != "banned" {
				t.Fatal("ban lost", u, e)
			}
			other := store.KaraokeUser{ID: strings.Repeat("4", 32), Username: "other", NameKey: "other", PasswordHash: "fixture", Quota: 1024 * 1024}
			if e = db.Karaoke().RegisterUser(ctx, other, "192.0.2.10", "20261001", store.KaraokeAudit{}); e != nil {
				t.Fatal(e)
			}
			manager := NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), nil, reopened)
			fresh := reserve(t, reopened, db, other.ID, strings.Repeat("5", 32), 4)
			if _, e = manager.Upload(ctx, other.ID, fresh.ID, strings.NewReader("data"), store.KaraokeAudit{}); e != nil {
				t.Fatal("unrelated upload", e)
			}
			if e = manager.Finalize(ctx, other.ID, fresh.ID, store.KaraokeAudit{}); e != nil {
				t.Fatal("unrelated finalize", e)
			}
		})
	}
}

type interruptedRecordingDelete struct {
	store.RecordingRepository
	cancel context.CancelFunc
	commit bool
}

func (r interruptedRecordingDelete) CompleteRecordingDeletion(ctx context.Context, user, id string, a store.KaraokeAudit) error {
	if r.commit {
		if e := r.RecordingRepository.CompleteRecordingDeletion(ctx, user, id, a); e != nil {
			return e
		}
	}
	r.cancel()
	return ctx.Err()
}

func TestInterruptedRecordingDeleteRetainsOriginalJournal(t *testing.T) {
	for _, phase := range []string{"reopen", "retry", "commit-then-retry"} {
		t.Run(phase, func(t *testing.T) {
			s, db, user, rel := storageFixture(t)
			ctx := t.Context()
			id := strings.Repeat("6", 32)
			reserve(t, s, db, user.ID, id, 4)
			m := NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), nil, s)
			if _, e := m.Upload(ctx, user.ID, id, strings.NewReader("data"), store.KaraokeAudit{}); e != nil {
				t.Fatal(e)
			}
			if e := m.Finalize(ctx, user.ID, id, store.KaraokeAudit{}); e != nil {
				t.Fatal(e)
			}
			interrupted, cancel := context.WithCancel(ctx)
			defer cancel()
			s.repo = interruptedRecordingDelete{db.Recordings(), cancel, phase == "commit-then-retry"}
			if e := m.Delete(interrupted, user.ID, id, false, store.KaraokeAudit{}); !errors.Is(e, context.Canceled) {
				t.Fatal("interruption", e)
			}
			if _, e := s.root.Stat(".recording-" + id + ".deleted"); e != nil {
				t.Fatal("missing quarantine", e)
			}
			s.repo = db.Recordings()
			if phase == "retry" {
				if e := m.Delete(ctx, user.ID, id, false, store.KaraokeAudit{}); e != nil {
					t.Fatal("manager retry", e)
				}
				assertRecordingReleased(t, s, db, user.ID, rel, id)
			}
			if phase == "commit-then-retry" {
				// Repeat under the same recording lease as a node cleanup request.
				unlock, e := s.Lock(id)
				if e != nil {
					t.Fatal(e)
				}
				e = s.Delete(ctx, rel, user.ID, id, store.KaraokeAudit{}, store.NodeAudit{})
				unlock()
				if e != nil {
					t.Fatal("retry", e)
				}
				assertRecordingReleased(t, s, db, user.ID, rel, id)
			}
			reopened, e := NewContext(ctx, s.root, db.Recordings(), db.Nodes())
			if e != nil {
				t.Fatal("restart", e)
			}
			if e = reopened.Recover(ctx); e != nil {
				t.Fatal("replay", e)
			}
			assertRecordingReleased(t, reopened, db, user.ID, rel, id)
		})
	}
}

func TestBlockedAccountRecoveryKeepsCommittedRecording(t *testing.T) {
	s, db, user, rel := storageFixture(t)
	ctx := t.Context()
	id := strings.Repeat("7", 32)
	v := reserve(t, s, db, user.ID, id, 4)
	m := NewManager(db.Recordings(), db.Karaoke(), db.Nodes(), db.Pool(), nil, s)
	receipt, err := m.Upload(ctx, user.ID, id, strings.NewReader("keep"), store.KaraokeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Finalize(ctx, user.ID, id, store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	// The upload completed, but its intent was still present at shutdown.
	if err = s.writeJournal(journal{Version: 1, Operation: "upload", Recording: v, Relationship: rel, MemberID: rel, UserID: user.ID, Receipt: receipt}); err != nil {
		t.Fatal(err)
	}
	if err = db.Karaoke().MutateUser(ctx, user.ID, "ban", 0, store.KaraokeAudit{}); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewContext(ctx, s.root, db.Recordings(), db.Nodes())
	if err != nil {
		t.Fatal(err)
	}
	if r, e := reopened.Stat(ctx, rel, user.ID, id); e != nil || r.SHA256 != receipt.SHA256 {
		t.Fatal("committed bytes", r, e)
	}
	if u, e := db.Karaoke().UserByID(ctx, user.ID); e != nil || u.Used != 4 || u.Status != "banned" {
		t.Fatal("committed charge", u, e)
	}
	if row, e := db.Recordings().Recording(ctx, id); e != nil || row == nil || row.State != "ready" {
		t.Fatal("commit lost", row, e)
	}
}
