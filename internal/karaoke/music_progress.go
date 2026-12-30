package karaoke

import (
	"context"
	"crypto/sha256"
	"sync"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// One Web process owns writes. Stripe the locks so a delayed request can
// neither recreate a per-session lock after logout nor grow an unbounded map.
func (s *Service) sessionWriteLock(token string) *sync.Mutex {
	return &s.sessionWrites[sha256.Sum256([]byte(token))[0]]
}

func (s *Service) MusicProgress(ctx context.Context, user store.KaraokeUser) (store.MusicProgress, error) {
	repo, ok := s.repo.(store.MusicProgressRepository)
	if !ok {
		return store.MusicProgress{}, unavailable()
	}
	return repo.MusicProgress(ctx, user)
}

// SaveMusicProgress rechecks the individual Redis session after the request
// body and media checks. Logout of this session serializes with the commit.
// The SQLite transaction independently guards account-wide revocation.
func (s *Service) SaveMusicProgress(ctx context.Context, user store.KaraokeUser, session Session, p store.MusicProgress) (store.MusicProgress, error) {
	var empty store.MusicProgress
	repo, ok := s.repo.(store.MusicProgressRepository)
	if !ok || s.cache == nil {
		return empty, unavailable()
	}
	lock := s.sessionWriteLock(session.Token)
	lock.Lock()
	defer lock.Unlock()
	active, err := s.cache.UseSession(ctx, SessionPrefix+hash(session.Token), user.ID, session.CSRF, CredentialFingerprint(user.PasswordHash, user.SessionEpoch), user.SessionProof, false)
	if err != nil {
		return empty, unavailable()
	}
	if !active {
		return empty, &Error{Status: 401, Detail: "登录已失效"}
	}
	p.Writer = hash("music-progress:" + session.Token + ":" + p.Writer)
	return repo.SaveMusicProgress(ctx, user, p)
}
