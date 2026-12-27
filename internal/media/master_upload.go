package media

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path"
	"strings"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/filelease"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/fsutil"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type UploadTicket struct {
	Capability string `json:"capability,omitempty"`
	ID         string `json:"upload_id"`
	MediaID    string `json:"media_id"`
	Path       string `json:"path"`
	Transport  string `json:"transport"`
	MemberID   string `json:"member_id,omitempty"`
	URL        string `json:"upload_url"`
	Site       string `json:"site_type"`
	Label      string `json:"site_label"`
}
type UploadResult struct {
	Path    string `json:"path"`
	MediaID string `json:"media_id"`
}

func (s *Service) StoragePool(ctx context.Context) (map[string]any, error) {
	role, err := s.role(ctx)
	if err != nil {
		return nil, err
	}
	if role != "Master" {
		identity, err := s.IdentityState(ctx)
		if err != nil {
			return nil, err
		}
		destinations := []UploadDestination{}
		if role == "Standalone" && node.ValidIdentifier(identity.ID) {
			destinations = append(destinations, UploadDestination{MemberID: identity.ID, Kind: "Standalone", Site: "primary", Transport: "Local", Address: storageAddress(identity.Endpoint), Writable: true})
		}
		return map[string]any{"members": []store.StorageMember{}, "standalone": true, "upload_destinations": destinations}, nil
	}
	release, err := s.acquire(ctx, false)
	if err != nil {
		return nil, err
	}
	defer release()
	if err = s.ready(); err != nil {
		return nil, err
	}
	members, err := s.pool.Members(ctx)
	if err != nil {
		return nil, err
	}
	total, free, err := fsutil.DiskUsage(s.root)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"standalone": false}
	var allocated, used, reserved, available, offline, largest, physicalTotal, physicalFree int64
	add := func(a, b int64) int64 {
		b = max(0, b)
		if a > math.MaxInt64-b {
			return math.MaxInt64
		}
		return a + b
	}
	for i := range members {
		v := &members[i]
		if v.Kind == "MasterLocal" {
			v.PhysicalFree, v.PhysicalTotal = free, total
		}
		v.CurrentAllocation, v.ProjectUsed = v.Allocation, v.Used
		// Operator observations match the existing four capacity facts. The
		// placement repository retains its independently stricter reservation
		// ceiling; this read view does not grant a write reservation.
		v.Available = 0
		if v.Enabled != 0 && v.Writable != 0 && v.Health == "online" {
			v.Available = min(max(0, v.Allocation-v.Used-v.Reserved), max(0, v.PhysicalFree-store.PhysicalReserve))
		}
		v.OnlineWritable = v.Available
		if v.Enabled != 0 {
			allocated = add(allocated, v.Allocation)
		}
		used = add(used, v.Used)
		reserved = add(reserved, v.Reserved)
		available = add(available, v.Available)
		offline = add(offline, v.OfflineStored)
		physicalTotal = add(physicalTotal, v.PhysicalTotal)
		physicalFree = add(physicalFree, v.PhysicalFree)
		largest = max(largest, v.Available)
	}
	result["allocated_bytes"], result["used_bytes"], result["reserved_bytes"], result["available_bytes"], result["online_writable_bytes"], result["offline_stored_bytes"] = allocated, used, reserved, available, available, offline
	result["physical_total_bytes"], result["physical_free_bytes"], result["current_allocated_bytes"], result["project_used_bytes"] = physicalTotal, physicalFree, allocated, used
	result["physical_capacity_known"] = true
	result["known_physical_total_bytes"], result["known_physical_free_bytes"] = physicalTotal, physicalFree
	auto := store.StorageMember{ID: "auto", Kind: "Auto", Transport: "Automatic", Enabled: 1, Health: "online", Writable: 1, Available: largest, OnlineWritable: largest, Compute: map[string]any{}}
	result["members"] = append([]store.StorageMember{auto}, members...)
	destinations, err := s.uploadDestinations(ctx, members)
	if err != nil {
		return nil, err
	}
	result["upload_destinations"] = destinations
	return result, nil
}

func (s *Service) BusinessRole(ctx context.Context) (string, error) { return s.role(ctx) }
func (s *Service) requireMaster(ctx context.Context) error {
	role, err := s.role(ctx)
	if err != nil {
		return err
	}
	if role != "Master" || s.pool == nil {
		return store.ErrNodeState
	}
	return nil
}
func (s *Service) ReserveMasterUpload(ctx context.Context, filename, target, relative, site string, size int64, maxName int, a store.AdminAudit) (UploadTicket, error) {
	return s.reserveMasterUpload(ctx, filename, target, relative, site, "", size, maxName, a, "")
}

// ReserveSelectedMasterUpload binds the existing upload lifecycle to one owner.
// The display address is never accepted as a destination or routing authority.
func (s *Service) ReserveSelectedMasterUpload(ctx context.Context, filename, target, relative, memberID string, size int64, maxName int, a store.AdminAudit, digest string) (UploadTicket, error) {
	if !node.ValidIdentifier(memberID) || !ownedObjectID.MatchString(digest) {
		return UploadTicket{}, store.ErrNodeState
	}
	return s.reserveMasterUpload(ctx, filename, target, relative, "", memberID, size, maxName, a, digest)
}

func (s *Service) reserveMasterUpload(ctx context.Context, filename, target, relative, site, memberID string, size int64, maxName int, a store.AdminAudit, digest string) (UploadTicket, error) {
	if err := ctx.Err(); err != nil {
		return UploadTicket{}, err
	}
	if err := s.requireMaster(ctx); err != nil {
		return UploadTicket{}, err
	}
	release, err := s.acquire(ctx, true)
	if err != nil {
		return UploadTicket{}, err
	}
	defer release()
	if err = s.ready(); err != nil {
		return UploadTicket{}, err
	}
	o, err := s.uploadDestination(filename, target, relative, false, maxName, true)
	if err != nil {
		return UploadTicket{}, err
	}
	_, free, err := fsutil.DiskUsage(s.root)
	if err != nil {
		return UploadTicket{}, err
	}
	var v store.UploadReservation
	if memberID != "" {
		repository, ok := s.pool.(store.SelectedUploadRepository)
		if !ok {
			return UploadTicket{}, ErrUnavailable
		}
		var members []store.StorageMember
		members, err = s.pool.Members(ctx)
		if err != nil {
			return UploadTicket{}, err
		}
		for _, member := range members {
			if member.ID == memberID && member.Kind == "Follower" {
				if err := s.control.CheckLegacySelectedUploadRelationship(ctx, member); err != nil {
					return UploadTicket{}, err
				}
			}
		}
		v, err = repository.ReserveSelectedUpload(ctx, o.Path, memberID, size, free, a, digest)
	} else {
		v, err = s.pool.ReserveUpload(ctx, o.Path, site, size, free, a)
	}
	if err != nil {
		return UploadTicket{}, err
	}
	if memberID != "" {
		switch v.Member.Transport {
		case "Local":
			site = "primary"
		case "Direct":
			site = "direct"
		case "Relay":
			site = "relay"
		}
	}
	ticket := UploadTicket{ID: v.ID, MediaID: v.MediaID, Path: v.Path, Transport: v.Member.Transport, MemberID: v.MemberID, URL: "/api/v1/media/admin/upload/session/" + v.ID + "/bytes", Site: site, Label: map[string]string{"primary": "主站", "direct": "直连", "relay": "中继"}[site]}
	if v.Member.Transport == "Direct" {
		if s.control == nil {
			return UploadTicket{}, ErrUnavailable
		}
		token, err := s.control.StorageCapability(ctx, v, "upload")
		if err != nil {
			return UploadTicket{}, err
		}
		origin, err := s.control.StorageOrigin(ctx, v)
		if err != nil {
			return UploadTicket{}, err
		}
		ticket.URL = origin + "/internal/v1/storage/" + v.MediaID
		ticket.Capability = token
	}
	return ticket, nil
}

// A fixed, private OS lease serializes upload, finalize and cancel for one
// session across workers. Never unlink it: that would create two lock inodes.
func (s *Service) uploadSessionLease(id string) (func(), error) {
	if !operationID.MatchString(id) {
		return nil, ErrPath
	}
	return s.privateLease(".session-" + id + ".lease")
}
func (s *Service) privateLease(name string) (func(), error) {
	if info, err := s.root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return nil, ErrPath
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	f, err := s.root.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	release, err := filelease.Try(f, true)
	if errors.Is(err, filelease.ErrBusy) {
		return nil, store.ErrNodeState
	}
	return release, err
}
func (s *Service) masterUpload(ctx context.Context, id string) (store.UploadReservation, error) {
	if err := s.requireMaster(ctx); err != nil {
		return store.UploadReservation{}, err
	}
	if err := s.Ready(ctx); err != nil {
		return store.UploadReservation{}, err
	}
	return s.pool.Upload(ctx, id)
}
func completedResult(v store.UploadReservation) UploadResult {
	return UploadResult{Path: v.Path, MediaID: v.MediaID}
}
func checkReceipt(v store.UploadReservation, value map[string]any) (StorageReceipt, error) {
	id, _ := value["object_id"].(string)
	digest, _ := value["sha256"].(string)
	etag, _ := value["etag"].(string)
	number, ok := value["size_bytes"].(json.Number)
	size, err := number.Int64()
	if !ok || err != nil || size != v.ExpectedBytes || id != v.MediaID || !ownedObjectID.MatchString(digest) || (v.ExpectedSHA256 != "" && digest != v.ExpectedSHA256) || etag != `"`+digest+`"` {
		return StorageReceipt{}, store.ErrNodeState
	}
	return StorageReceipt{ObjectID: id, Bytes: size, SHA256: digest, ETag: etag}, nil
}
func (s *Service) UploadMasterBytes(ctx context.Context, id string, reader io.Reader, a store.AdminAudit) (UploadResult, error) {
	return s.UploadMasterBody(ctx, id, reader, -1, a)
}

func (s *Service) UploadMasterBody(ctx context.Context, id string, reader io.Reader, size int64, a store.AdminAudit) (UploadResult, error) {
	if err := ctx.Err(); err != nil {
		return UploadResult{}, err
	}
	release, err := s.uploadSessionLease(id)
	if err != nil {
		return UploadResult{}, err
	}
	defer release()
	v, err := s.masterUpload(ctx, id)
	if err != nil {
		return UploadResult{}, err
	}
	if size >= 0 && (size != v.ExpectedBytes || !ownedObjectID.MatchString(v.ExpectedSHA256)) {
		return UploadResult{}, store.ErrNodeState
	}
	if v.State == "complete" {
		return completedResult(v), nil
	}
	if v.State != "reserved" || v.ExpiresAt <= time.Now().Unix() {
		return UploadResult{}, store.ErrNodeState
	}
	if v.Member.Kind != "MasterLocal" {
		if v.ExpectedSHA256 != "" && v.Member.Transport != "Relay" {
			// A Direct ticket cannot be silently used as a Relay reservation.
			return UploadResult{}, store.ErrNodeState
		}
		if s.control == nil {
			return UploadResult{}, ErrUnavailable
		}
		value, err := s.control.UploadStorage(ctx, v, &contextReader{ctx, reader})
		if err != nil {
			return UploadResult{}, err
		}
		receipt, err := checkReceipt(v, value)
		if err != nil {
			return UploadResult{}, err
		}
		if _, err = s.pool.FinalizeUpload(ctx, v.ID, receipt.ObjectID, receipt.Bytes, receipt.ETag, a); err != nil {
			return UploadResult{}, err
		}
		return completedResult(v), nil
	}
	stage, err := s.Stage(ctx, reader, v.ExpectedBytes)
	if err != nil {
		return UploadResult{}, err
	}
	defer stage.Close()
	if stage.Bytes != v.ExpectedBytes {
		return UploadResult{}, io.ErrUnexpectedEOF
	}
	if v.ExpectedSHA256 != "" && stage.Digest != v.ExpectedSHA256 {
		return UploadResult{}, ErrChecksum
	}
	if !signature(strings.ToLower(path.Ext(v.Path)), stage.Head) {
		return UploadResult{}, ErrSignature
	}
	// The potentially large body has been staged before taking the node-local
	// owner fence. The short publication keeps owner before volume/SQL so an
	// admitted reader cannot invert the lock order.
	publish := func(held context.Context) error {
		volumeRelease, e := s.acquire(held, true)
		if e != nil {
			return e
		}
		defer volumeRelease()
		if e = s.ready(); e != nil {
			return e
		}
		if _, e = s.safeInfo(v.Path); e == nil {
			return os.ErrExist
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		journal := uploadJournal{Format: "frontiercloud-master-upload", Version: 1, ID: stage.id, UploadSessionID: v.ID, Object: store.MediaObject{ID: v.MediaID, Path: v.Path, Kind: v.Kind}, Bytes: stage.Bytes, SHA256: stage.Digest, Audit: a}
		stage.retain = true
		if e = s.writeUploadJournal(held, journal); e == nil {
			e = s.finishUpload(held, journal)
		}
		if e != nil {
			s.markRecovery()
			return errors.Join(ErrRecovery, e)
		}
		return nil
	}
	coordinator, ok := s.nodes.(store.OwnerControlCoordinator)
	if !ok {
		coordinator, ok = s.repository.(store.OwnerControlCoordinator)
	}
	if ok {
		err = coordinator.WithOwnerControlExclusive(ctx, publish)
	} else {
		err = publish(ctx)
	}
	if err != nil {
		return UploadResult{}, err
	}
	return completedResult(v), nil
}
func (s *Service) FinalizeMasterUpload(ctx context.Context, id string, a store.AdminAudit) (UploadResult, error) {
	if err := ctx.Err(); err != nil {
		return UploadResult{}, err
	}
	release, err := s.uploadSessionLease(id)
	if err != nil {
		return UploadResult{}, err
	}
	defer release()
	v, err := s.masterUpload(ctx, id)
	if err != nil {
		return UploadResult{}, err
	}
	if v.State == "complete" {
		return completedResult(v), nil
	}
	if v.Member.Kind == "MasterLocal" || s.control == nil || v.State != "reserved" || v.ExpiresAt <= time.Now().Unix() {
		return UploadResult{}, store.ErrNodeState
	}
	value, err := s.control.StatStorage(ctx, v)
	if err != nil {
		return UploadResult{}, err
	}
	receipt, err := checkReceipt(v, value)
	if err != nil {
		return UploadResult{}, err
	}
	if _, err = s.pool.FinalizeUpload(ctx, id, receipt.ObjectID, receipt.Bytes, receipt.ETag, a); err != nil {
		return UploadResult{}, err
	}
	return completedResult(v), nil
}
func (s *Service) CancelMasterUpload(ctx context.Context, id string, a store.AdminAudit) error {
	_, err := s.CancelOrResolveMasterUpload(ctx, id, a)
	return err
}

// CancelOrResolveMasterUpload reports the original result if the owner's
// response or the Master's finalize response was lost after publication.
func (s *Service) CancelOrResolveMasterUpload(ctx context.Context, id string, a store.AdminAudit) (*UploadResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release, err := s.uploadSessionLease(id)
	if err != nil {
		return nil, err
	}
	defer release()
	v, err := s.masterUpload(ctx, id)
	// Releasing a reservation removes the session in the same transaction
	// as the refund. Its absence is a settled no-op only for cancellation.
	if errors.Is(err, store.ErrUploadSessionMissing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if v.State == "complete" {
		completed := completedResult(v)
		return &completed, nil
	}
	return nil, s.releaseMasterReservation(ctx, v, a)
}

func (s *Service) releaseMasterReservation(ctx context.Context, v store.UploadReservation, a store.AdminAudit) error {
	if v.State != "reserved" {
		return store.ErrNodeState
	}
	if v.Member.Kind == "MasterLocal" {
		volumeRelease, err := s.acquire(ctx, true)
		if err != nil {
			return err
		}
		defer volumeRelease()
		if err = s.ready(); err != nil {
			return err
		}
		// A committed object or unknown file is never deleted by cancellation.
		object, err := s.repository.ObjectByID(ctx, v.MediaID)
		if err != nil {
			return err
		}
		if object != nil {
			return store.ErrNodeState
		}
		if _, err = s.safeInfo(v.Path); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				return os.ErrExist
			}
			return err
		}
		if err = s.syncDirectory("."); err != nil {
			return err
		}
	} else {
		if s.control == nil {
			return ErrUnavailable
		}
		if err := s.control.AbortAbsentStorage(ctx, v); err != nil {
			return err
		}
	}
	return s.pool.ReleaseCleanedUpload(ctx, v.ID, a)
}
