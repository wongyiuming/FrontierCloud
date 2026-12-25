package node

import (
	"context"
	"errors"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"io"
	"regexp"
)

var storageRenameID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (s *Service) ReadGlobalMedia(ctx context.Context, v store.GlobalMedia) (io.ReadCloser, error) {
	if v.RelationshipID == nil {
		return nil, store.ErrNodeState
	}
	token, err := s.MediaCapability(ctx, *v.RelationshipID, v.MemberID, v.ObjectID, v.ID, "archive-download", "", false)
	if err != nil {
		return nil, err
	}
	rel, err := s.repo.Relationship(ctx, *v.RelationshipID)
	if err != nil {
		return nil, err
	}
	client, ok := s.transport.(MediaReadClient)
	if !ok {
		return nil, store.ErrNodeState
	}
	return client.MediaRead(ctx, rel.Endpoint, v.ObjectID, v.ID, v.MemberID, token, v.Bytes)
}

// ReadGlobalMediaRange reads only a bounded authenticated metadata range. It
// uses the same capability and native owner identities as ordinary delivery.
func (s *Service) ReadGlobalMediaRange(ctx context.Context, v store.GlobalMedia, start, end int64) ([]byte, error) {
	if v.RelationshipID == nil {
		return nil, store.ErrNodeState
	}
	token, err := s.MediaCapability(ctx, *v.RelationshipID, v.MemberID, v.ObjectID, v.ID, "archive-download", "", false)
	if err != nil {
		return nil, err
	}
	rel, err := s.repo.Relationship(ctx, *v.RelationshipID)
	if err != nil {
		return nil, err
	}
	client, ok := s.transport.(MediaRangeReadClient)
	if !ok {
		return nil, store.ErrNodeState
	}
	return client.MediaReadRange(ctx, rel.Endpoint, v.ObjectID, v.ID, v.MemberID, token, v.Bytes, start, end)
}

func (s *Service) RenameStorage(ctx context.Context, relationship, old, target, operation string) error {
	if !storageRenameID.MatchString(relationship) || !storageRenameID.MatchString(operation) || !store.ValidDirectoryRename(old, target) {
		return store.ErrNodeState
	}
	row, err := s.repo.ReadIdentity(ctx)
	if err != nil {
		return err
	}
	if row.Role != "Master" {
		return store.ErrNodeState
	}
	relation, err := s.repo.Relationship(ctx, relationship)
	if err != nil {
		return err
	}
	if relation.State != "active" || relation.Direction != "downstream" || relation.Protocol != 2 {
		return store.ErrNodeState
	}
	value, err := s.Call(ctx, relation, "/internal/v1/storage-control/directory-rename", map[string]any{"old_path": old, "new_path": target, "operation_id": operation})
	if err != nil {
		return err
	}
	if textField(value, "status") != "renamed" || textField(value, "old_path") != old || textField(value, "new_path") != target {
		return store.ErrNodeState
	}
	return nil
}

func (s *Service) storageRelation(ctx context.Context, v store.UploadReservation) (store.Relationship, error) {
	if v.Member.RelationshipID == nil {
		return store.Relationship{}, ErrCapability
	}
	r, err := s.repo.Relationship(ctx, *v.Member.RelationshipID)
	if err != nil {
		return r, err
	}
	if r.State != "active" || r.Direction != "downstream" || r.PeerID != v.MemberID {
		return r, ErrCapability
	}
	return r, nil
}
func (s *Service) UploadStorage(ctx context.Context, v store.UploadReservation, reader io.Reader) (map[string]any, error) {
	token, err := s.StorageCapability(ctx, v, "upload")
	if err != nil {
		return nil, err
	}
	r, err := s.storageRelation(ctx, v)
	if err != nil {
		return nil, err
	}
	client, ok := s.transport.(StorageClient)
	if !ok {
		return nil, store.ErrNodeState
	}
	return client.StorageUpload(ctx, r.Endpoint, v.MediaID, token, reader, v.ExpectedBytes)
}
func (s *Service) StatStorage(ctx context.Context, v store.UploadReservation) (map[string]any, error) {
	// Capability creation also verifies the current Master identity and protocol.
	// Stat is also used for existing catalog placements (rename/delete checks),
	// which have no upload generation. The generated token is not transmitted.
	if _, err := s.StorageCapability(ctx, v, "delete"); err != nil {
		return nil, err
	}
	r, err := s.storageRelation(ctx, v)
	if err != nil {
		return nil, err
	}
	return s.Call(ctx, r, "/internal/v1/storage/"+v.MediaID+"/stat", map[string]any{"path": v.Path})
}
func (s *Service) DeleteStorage(ctx context.Context, v store.UploadReservation) error {
	token, err := s.StorageCapability(ctx, v, "delete")
	if err != nil {
		return err
	}
	r, err := s.storageRelation(ctx, v)
	if err != nil {
		return err
	}
	result, err := s.Call(ctx, r, "/internal/v1/storage/"+v.MediaID+"/delete?token="+token, map[string]any{})
	if err != nil {
		return err
	}
	if textField(result, "status") != "deleted" {
		return store.ErrNodeState
	}
	return nil
}

// AbortAbsentStorage is deliberately not DeleteStorage: a completed upload
// appearing between stat and this request must remain intact. No fallback to
// the old destructive endpoint is safe when an older storage lacks this API.
func (s *Service) AbortAbsentStorage(ctx context.Context, v store.UploadReservation) error {
	if !storageRenameID.MatchString(v.ID) {
		return store.ErrNodeState
	}
	if _, err := s.StorageCapability(ctx, v, "upload"); err != nil {
		return err
	}
	r, err := s.storageRelation(ctx, v)
	if err != nil {
		return err
	}
	result, err := s.Call(ctx, r, "/internal/v1/storage-control/upload-absence", map[string]any{"upload_id": v.ID, "object_id": v.MediaID, "path": v.Path})
	if err != nil {
		if errors.Is(err, ErrRemoteConflict) {
			return store.ErrNodeState
		}
		return err
	}
	if textField(result, "status") != "absent" || textField(result, "upload_id") != v.ID || textField(result, "object_id") != v.MediaID || textField(result, "path") != v.Path || textField(result, "fence") != "durable-generation-v1" {
		return store.ErrNodeState
	}
	return nil
}

func (s *Service) StorageOrigin(ctx context.Context, v store.UploadReservation) (string, error) {
	r, err := s.storageRelation(ctx, v)
	return r.Endpoint, err
}
