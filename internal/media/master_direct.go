package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strconv"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func (s *Service) masterDirectOpen(ctx context.Context, resourceID, objectID string) (store.GlobalMedia, *Stream, error) {
	var empty store.GlobalMedia
	if err := s.ready(); err != nil {
		return empty, nil, err
	}
	identity, err := s.IdentityState(ctx)
	if err != nil || identity.Role != "Master" || s.pool == nil {
		return empty, nil, ErrUnavailable
	}
	row, err := s.pool.Resource(ctx, resourceID)
	if err != nil {
		return empty, nil, err
	}
	if row.ID != resourceID || row.MemberID != identity.ID || row.ObjectID != objectID || row.RelationshipID != nil || row.State != "active" {
		return empty, nil, os.ErrNotExist
	}
	checked, err := s.ValidateTrack(row.Path)
	if err != nil || checked.Path != row.Path || checked.Kind != row.Kind {
		return empty, nil, ErrPath
	}
	hiddenPaths, err := s.hiddenPaths(ctx, false)
	if err != nil {
		return empty, nil, err
	}
	if hidden(row.Path, hiddenPaths) {
		return empty, nil, os.ErrNotExist
	}
	object, err := s.repository.ObjectByID(ctx, objectID)
	if err != nil {
		return empty, nil, err
	}
	if object == nil || object.ID != objectID || object.Path != row.Path || object.Kind != row.Kind {
		return empty, nil, os.ErrNotExist
	}
	before, err := s.safeInfo(row.Path)
	if err != nil || !before.Mode().IsRegular() || before.Size() != row.Bytes {
		return empty, nil, store.ErrNodeState
	}
	f, err := s.root.Open(row.Path)
	if err != nil {
		return empty, nil, err
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		f.Close()
		return empty, nil, store.ErrNodeState
	}
	return row, &Stream{File: f, Info: after, Path: row.Path, ResourceID: row.ID, OwnerID: row.MemberID, ObjectID: row.ObjectID}, nil
}

func masterDirectRevision(row store.GlobalMedia, stream *Stream) string {
	raw, _ := json.Marshal([]string{row.ID, row.MemberID, row.ObjectID, row.Path, row.Kind, row.ETag, strconv.FormatInt(row.Bytes, 10), strconv.FormatInt(row.UpdatedAt, 10), strconv.FormatInt(stream.Info.ModTime().UnixNano(), 10)})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s *Service) masterDirectDelivery(ctx context.Context, row store.GlobalMedia, policy store.NativeTransportPolicy, publicPlayback bool) (Delivery, error) {
	if s.control == nil || policy.AppliedTransport != "Direct" || policy.State != "applied" {
		return Delivery{}, ErrUnavailable
	}
	release, err := s.acquire(ctx, false)
	if err != nil {
		return Delivery{}, err
	}
	defer release()
	current, stream, err := s.masterDirectOpen(ctx, row.ID, row.ObjectID)
	if err != nil {
		return Delivery{}, err
	}
	defer stream.File.Close()
	if current.Path != row.Path {
		return Delivery{}, ErrUnavailable
	}
	token, err := s.control.IssueMasterDirectCapability(ctx, policy.AppliedOrigin, current.ID, current.ObjectID, masterDirectRevision(current, stream), publicPlayback)
	if err != nil {
		return Delivery{}, ErrUnavailable
	}
	return Delivery{ResourceID: current.ID, OwnerID: current.MemberID, ObjectID: current.ObjectID, Redirect: policy.AppliedOrigin + "/api/v1/media/master-direct/" + current.ID + "?" + url.Values{"token": {token}}.Encode()}, nil
}

func (s *Service) OpenMasterDirect(ctx context.Context, token, resourceOrigin, resourceID string) (*Stream, node.MasterDirectClaim, error) {
	if err := ctx.Err(); err != nil {
		return nil, node.MasterDirectClaim{}, err
	}
	if s.control == nil {
		return nil, node.MasterDirectClaim{}, ErrUnavailable
	}
	claim, err := s.control.VerifyMasterDirectCapability(ctx, token, resourceOrigin, resourceID)
	if err != nil {
		return nil, node.MasterDirectClaim{}, err
	}
	release, err := s.acquire(ctx, false)
	if err != nil {
		return nil, node.MasterDirectClaim{}, err
	}
	defer release()
	row, stream, err := s.masterDirectOpen(ctx, resourceID, claim.ObjectID)
	if err != nil {
		return nil, node.MasterDirectClaim{}, err
	}
	if masterDirectRevision(row, stream) != claim.Revision {
		stream.File.Close()
		return nil, node.MasterDirectClaim{}, errors.New("authorized media revision changed")
	}
	return stream, claim, nil
}
