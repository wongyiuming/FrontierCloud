package karaoke

import (
	"context"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func (s *Service) RegistrationPolicy(ctx context.Context) (store.RegistrationPolicy, error) {
	if err := s.RequireMaster(ctx); err != nil {
		return store.RegistrationPolicy{}, err
	}
	return s.repo.RegistrationPolicy(ctx)
}

func (s *Service) SetRegistrationPolicy(ctx context.Context, p store.RegistrationPolicy, info RequestInfo, actor string) (store.RegistrationPolicy, error) {
	if err := s.RequireMaster(ctx); err != nil {
		return store.RegistrationPolicy{}, err
	}
	if actor == "" {
		return store.RegistrationPolicy{}, publicError(store.ErrAccountConflict)
	}
	a := audit(info, "admin-registration-policy", "success")
	a.Detail = map[string]any{"actor": hash(actor)[:16]}
	saved, err := s.repo.SetRegistrationPolicy(ctx, p, a)
	return saved, publicError(err)
}
