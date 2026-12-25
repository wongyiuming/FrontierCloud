// Package noderetirement combines read-only Master and authenticated native
// observations. It never turns cached inventory into revocation permission.
package noderetirement

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/resourceinventory"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"math"
	"strings"
	"time"
)

var ErrObservation = errors.New("retirement observation is incomplete or conflicts with identity, sequence or bounds")

const route = "/internal/v1/resource-inventory"
const MaxPages = 100000
const MaxSamples = 8
const MaxCategories = 64

func acceptSessionRenewal(old, renewed resourceinventory.Session, now time.Time) error {
	if !resourceinventory.ValidSessionRenewal(old, renewed, now) {
		return ErrObservation
	}
	return nil
}

type Caller interface {
	Call(context.Context, store.Relationship, string, any) (map[string]any, error)
}
type Service struct {
	Repository store.RetirementRepository
	Nodes      store.NodeRepository
	Client     Caller
}
type Concern struct {
	Code    string   `json:"code"`
	Count   int64    `json:"count"`
	Samples []string `json:"samples"`
}
type VolumeReport struct {
	resourceinventory.Volume
	RetainedEntries   uint64 `json:"retained_entries"`
	Entries           uint64 `json:"entries"`
	LogicalBytes      int64  `json:"logical_bytes"`
	ObservationSHA256 string `json:"observation_sha256"`
}

type Report struct {
	MemberID            string                 `json:"member_id"`
	CheckedAt           int64                  `json:"checked_at"`
	PreflightOnly       bool                   `json:"preflight_only"`
	ObservationComplete bool                   `json:"observation_complete"`
	Master              store.RetirementLedger `json:"master"`
	Peer                store.RetirementLedger `json:"peer"`
	PhysicalEntries     uint64                 `json:"physical_entries"`
	LogicalBytes        int64                  `json:"logical_bytes"`
	ExpectedItems       uint64                 `json:"expected_items"`
	Volumes             []VolumeReport         `json:"volumes"`
	Concerns            []Concern              `json:"concerns"`
}

func validToken(value string) bool {
	decoded, e := hex.DecodeString(value)
	return e == nil && len(decoded) == 16 && value == strings.ToLower(value)
}
func decode(value any, target any) error {
	raw, e := json.Marshal(value)
	if e != nil {
		return e
	}
	return json.Unmarshal(raw, target)
}
func (r *Report) concern(code, sample string) error {
	if len(code) == 0 || len(code) > 80 || len(sample) > resourceinventory.MaxPathBytes {
		return ErrObservation
	}
	for i := range r.Concerns {
		if r.Concerns[i].Code == code {
			if r.Concerns[i].Count == math.MaxInt64 {
				return ErrObservation
			}
			r.Concerns[i].Count++
			if len(r.Concerns[i].Samples) < MaxSamples {
				r.Concerns[i].Samples = append(r.Concerns[i].Samples, sample)
			}
			return nil
		}
	}
	if len(r.Concerns) >= MaxCategories {
		return ErrObservation
	}
	r.Concerns = append(r.Concerns, Concern{Code: code, Count: 1, Samples: []string{sample}})
	return nil
}
func ledgerMatches(l store.RetirementLedger, member, relationship, role string) bool {
	now := time.Now().Unix()
	return l.MemberID == member && l.RelationshipID == relationship && l.Role == role && l.CheckedAt >= now-30 && l.CheckedAt <= now+30 && len(l.Blockers) <= 32 && l.DatabaseClear == (len(l.Blockers) == 0) && l.RequiresPhysicalVerification
}
func (s *Service) Check(ctx context.Context, member, relationship string) (report Report, result error) {
	report = Report{MemberID: member, CheckedAt: time.Now().Unix(), PreflightOnly: true, Concerns: []Concern{}}
	if s.Repository == nil || s.Nodes == nil || s.Client == nil {
		return report, ErrObservation
	}
	identity, e := s.Nodes.ReadIdentity(ctx)
	if e != nil {
		return report, e
	}
	rel, e := s.Nodes.Relationship(ctx, relationship)
	if e != nil {
		return report, e
	}
	if identity.Role != "Master" || identity.ID == member || rel.PeerID != member || rel.Direction != "downstream" || rel.State != "active" && rel.State != "retiring" {
		return report, ErrObservation
	}
	report.Master, e = s.Repository.RetirementLedger(ctx, relationship, member)
	if e != nil {
		return report, e
	}
	if !ledgerMatches(report.Master, member, relationship, "Master") {
		return report, ErrObservation
	}
	nonce := make([]byte, 16)
	if _, e = rand.Read(nonce); e != nil {
		return report, e
	}
	sessionID := hex.EncodeToString(nonce)
	request := map[string]any{"action": "open", "member_id": member, "scope": "data", "session_id": sessionID}
	value, e := s.Client.Call(ctx, rel, route, request)
	if e != nil {
		return report, e
	}
	var session resourceinventory.Session
	if e = decode(value, &session); e != nil {
		return report, e
	}
	request["incarnation"] = session.Incarnation
	scope := "data"
	sessionOpen := true
	defer func() {
		if !sessionOpen {
			return
		}
		finish, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		closeRequest := map[string]any{"action": "close", "member_id": member, "scope": scope, "session_id": sessionID, "incarnation": session.Incarnation}
		_, e := s.Client.Call(finish, rel, route, closeRequest)
		if e != nil {
			report.ObservationComplete = false
			result = errors.Join(result, e)
		}
	}()
	if session.ID != sessionID || !validToken(session.Incarnation) || session.Binding != (resourceinventory.Binding{MemberID: member, MasterID: identity.ID, RelationshipID: relationship, Scope: "data"}) || session.CreatedAt < time.Now().Unix()-30 || session.CreatedAt > time.Now().Unix()+30 || session.ExpiresAt <= time.Now().Unix() || session.ExpiresAt > time.Now().Add(resourceinventory.SessionTTL).Unix() {
		return report, ErrObservation
	}
	call := func(action string) (map[string]any, error) {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if time.Now().Unix() >= session.ExpiresAt {
			return nil, ErrObservation
		}
		if action != "close" && session.ExpiresAt-time.Now().Unix() < int64((resourceinventory.SessionTTL-30*time.Second)/time.Second) {
			renewRequest := map[string]any{"action": "renew", "member_id": member, "scope": scope, "session_id": session.ID, "incarnation": session.Incarnation}
			value, e := s.Client.Call(ctx, rel, route, renewRequest)
			if e != nil {
				return nil, e
			}
			var renewed resourceinventory.Session
			if e = decode(value, &renewed); e != nil {
				return nil, e
			}
			if e = acceptSessionRenewal(session, renewed, time.Now()); e != nil {
				return nil, e
			}
			session = renewed
		}
		request["action"] = action
		return s.Client.Call(ctx, rel, route, request)
	}
	request["sequence"] = uint64(0)
	value, e = call("ledger")
	if e != nil {
		return report, e
	}
	if e = decode(value, &report.Peer); e != nil {
		return report, e
	}
	if !ledgerMatches(report.Peer, member, relationship, "Follower") {
		return report, ErrObservation
	}
	request["sequence"] = uint64(0)
	value, e = call("volumes")
	if e != nil {
		return report, e
	}
	var mounts struct {
		Session resourceinventory.Session  `json:"session"`
		Volumes []resourceinventory.Volume `json:"volumes"`
	}
	if e = decode(value, &mounts); e != nil {
		return report, e
	}
	if mounts.Session != session || len(mounts.Volumes) != 3 {
		return report, ErrObservation
	}
	for i, expectedScope := range []string{"data", "media", "recordings"} {
		volume := mounts.Volumes[i]
		now := time.Now().Unix()
		if volume.Scope != expectedScope || volume.TotalBytes < 0 || volume.FreeBytes < 0 || volume.FreeBytes > volume.TotalBytes || volume.ObservedAt < now-30 || volume.ObservedAt > now+30 || volume.WritableVerified || i == 0 && volume.InDataRoot {
			return report, ErrObservation
		}
		report.Volumes = append(report.Volumes, VolumeReport{Volume: volume})
	}
	if e = scanScope(ctx, &report, &report.Volumes[0], &session, scope, request, call); e != nil {
		return report, e
	}
	complete := false
	request["sequence"] = uint64(0)
	for _, resource := range []string{"media", "recording"} {
		request["resource"] = resource
		after := ""
		complete = false
		for pageNumber := 0; pageNumber < MaxPages; pageNumber++ {
			request["after"] = after
			value, e = call("expected")
			if e != nil {
				return report, e
			}
			var page struct {
				Session  resourceinventory.Session    `json:"session"`
				Manifest store.ExpectedPhysicalPage   `json:"manifest"`
				Presence []resourceinventory.Presence `json:"presence"`
			}
			if e = decode(value, &page); e != nil {
				return report, e
			}
			if page.Session != session || page.Manifest.Resource != resource || page.Manifest.After != after || len(page.Manifest.Items) > 16 || len(page.Presence) != len(page.Manifest.Items) {
				return report, ErrObservation
			}
			last := after
			for i, item := range page.Manifest.Items {
				cursor := item.ObjectID
				if cursor <= last || report.ExpectedItems == math.MaxUint64 {
					return report, ErrObservation
				}
				last = cursor
				report.ExpectedItems++
				observed := page.Presence[i]
				switch observed.State {
				case "present", "missing", "unsupported", "invalid_path", "changed", "unverified", "length_mismatch":
				default:
					return report, ErrObservation
				}
				sample := item.Path
				if sample == "" {
					sample = item.ObjectID
				}
				if observed.State != "present" {
					if e = report.concern("expected_"+observed.State, sample); e != nil {
						return report, e
					}
				}
			}
			if page.Manifest.Next != last {
				return report, ErrObservation
			}
			if page.Manifest.Complete {
				complete = true
				break
			}
			if last == after {
				return report, ErrObservation
			}
			after = last
		}
		if !complete {
			return report, ErrObservation
		}
	}
	delete(request, "resource")
	delete(request, "after")
	for i, nativeScope := range []string{"media", "recordings"} {
		request["sequence"] = uint64(0)
		if _, e = call("close"); e != nil {
			return report, e
		}
		sessionOpen = false
		if _, e = rand.Read(nonce); e != nil {
			return report, e
		}
		sessionID = hex.EncodeToString(nonce)
		scope = nativeScope
		request = map[string]any{"action": "open", "member_id": member, "scope": scope, "session_id": sessionID}
		value, e = s.Client.Call(ctx, rel, route, request)
		if e != nil {
			return report, e
		}
		session = resourceinventory.Session{}
		if e = decode(value, &session); e != nil {
			return report, e
		}
		sessionOpen = true
		if session.ID != sessionID || !validToken(session.Incarnation) || session.Binding != (resourceinventory.Binding{MemberID: member, MasterID: identity.ID, RelationshipID: relationship, Scope: scope}) || session.CreatedAt < time.Now().Unix()-30 || session.CreatedAt > time.Now().Unix()+30 || session.ExpiresAt <= time.Now().Unix() || session.ExpiresAt > time.Now().Add(resourceinventory.SessionTTL).Unix() {
			return report, ErrObservation
		}
		request["incarnation"] = session.Incarnation
		if e = scanScope(ctx, &report, &report.Volumes[i+1], &session, scope, request, call); e != nil {
			return report, e
		}
	}
	request["sequence"] = uint64(0)
	value, e = call("ledger")
	if e != nil {
		return report, e
	}
	var finalPeer store.RetirementLedger
	if e = decode(value, &finalPeer); e != nil {
		return report, e
	}
	if !ledgerMatches(finalPeer, member, relationship, "Follower") {
		return report, ErrObservation
	}
	finalMaster, e := s.Repository.RetirementLedger(ctx, relationship, member)
	if e != nil {
		return report, e
	}
	if !ledgerMatches(finalMaster, member, relationship, "Master") {
		return report, ErrObservation
	}
	// Latest ledgers replace the initial diagnostic facts; neither equal counts
	// nor a completed observation substitutes for a frozen final transaction.
	report.Master = finalMaster
	report.Peer = finalPeer
	for _, ledger := range []store.RetirementLedger{report.Master, report.Peer} {
		for _, block := range ledger.Blockers {
			if block.Count <= 0 || len(block.SampleIDs) > 8 || strings.TrimSpace(block.Code) == "" {
				return report, ErrObservation
			}
		}
	}
	report.ObservationComplete = true
	return report, nil
}

func scanScope(ctx context.Context, report *Report, volume *VolumeReport, session *resourceinventory.Session, scope string, request map[string]any, call func(string) (map[string]any, error)) error {
	digest := sha256.New()
	complete := false
	for sequence := uint64(0); sequence < MaxPages; sequence++ {
		request["sequence"] = sequence
		value, e := call("page")
		if e != nil {
			return e
		}
		var page struct {
			resourceinventory.SessionPage
			Facts []store.PhysicalInventoryFact `json:"facts"`
		}
		if e = decode(value, &page); e != nil {
			return e
		}
		if page.Session != *session || page.Page.Sequence != sequence || len(page.Page.Entries) > resourceinventory.PageEntries || len(page.Facts) != len(page.Page.Entries) {
			return ErrObservation
		}
		for i, entry := range page.Page.Entries {
			if entry.LogicalBytes < 0 || entry.LogicalBytes > math.MaxInt64-volume.LogicalBytes || volume.Entries == math.MaxUint64 {
				return ErrObservation
			}
			volume.Entries++
			volume.LogicalBytes += entry.LogicalBytes
			if entry.LogicalBytes > math.MaxInt64-report.LogicalBytes || report.PhysicalEntries == math.MaxUint64 {
				return ErrObservation
			}
			report.PhysicalEntries++
			report.LogicalBytes += entry.LogicalBytes
			encoded, e := json.Marshal(entry)
			if e != nil {
				return e
			}
			digest.Write(encoded)
			digest.Write([]byte{'\n'})
			fact := page.Facts[i]
			if fact.Category == "retained_native_state" {
				if fact.Blocking || volume.RetainedEntries == math.MaxUint64 {
					return ErrObservation
				}
				volume.RetainedEntries++
			}
			if fact.Blocking {
				if e = report.concern("physical_"+fact.Category, scope+"/"+entry.Path); e != nil {
					return e
				}
			}
		}
		if page.Page.EntryCount != volume.Entries || page.Page.LogicalBytes != volume.LogicalBytes || page.Page.ObservationSHA256 != hex.EncodeToString(digest.Sum(nil)) {
			return ErrObservation
		}
		if page.Page.Complete {
			complete = true
			break
		}
		if len(page.Page.Entries) == 0 {
			return ErrObservation
		}
	}
	if !complete {
		return ErrObservation
	}
	volume.ObservationSHA256 = hex.EncodeToString(digest.Sum(nil))
	return nil
}
