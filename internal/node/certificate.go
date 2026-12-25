package node

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/certificate"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func (s *Service) ConfigureNetwork(port int, client certificate.Client, status func() certificate.View, audit store.AdminRepository) {
	s.SetSTUNPort(port)
	s.certificateClient = client
	s.certificateStatus = status
	s.certificateAudit = audit
}

// Zero is an explicit unavailable responder, not an old peer's absent field.
func (s *Service) SetSTUNPort(port int) { s.stunPort.Store(int64(port)) }
func certificateRequestValid(request certificate.Request) bool {
	if request.Enabled {
		return false
	}
	if request.Action == "status" {
		return request.BrowserPublicKey == "" && request.BrowserNonce == ""
	}
	return request.Action == "download" && len(request.BrowserPublicKey) > 0 && len(request.BrowserPublicKey) <= 90 && len(request.BrowserNonce) == 43
}
func viewMap(v certificate.View) (map[string]any, error) {
	raw, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	var result map[string]any
	e = json.Unmarshal(raw, &result)
	return result, e
}
func (s *Service) Certificate(ctx context.Context, id string, request certificate.Request, audit store.NodeAudit) (map[string]any, error) {
	if !certificateRequestValid(request) {
		return nil, store.ErrNodeState
	}
	row, e := s.repo.ReadIdentity(ctx)
	if e != nil {
		return nil, e
	}
	local := row.ID == id && (row.Role == "Master" || row.Role == "Standalone")
	var relation store.Relationship
	if !local {
		relation, e = s.repo.Relationship(ctx, id)
		if e != nil {
			return nil, e
		}
		if row.Role != "Master" || relation.Direction != "downstream" || relation.State != "active" || relation.Protocol != protocol.Version {
			return nil, store.ErrNodeState
		}
	}
	if !s.certificateDispatch.TryLock() {
		return nil, errors.New("certificate request busy; retry after current request")
	}
	defer s.certificateDispatch.Unlock()
	if request.Action == "download" {
		if s.certificateAudit == nil {
			return nil, store.ErrNodeState
		}
		if e = s.certificateAudit.AppendAudit(ctx, store.AdminAudit{SessionHash: audit.Actor, Action: "node_certificate_download", TargetCount: 1, SourceSummary: id, Result: "requested", RequestID: audit.RequestID, TraceID: audit.TraceID}); e != nil {
			return nil, e
		}
	}
	if local {
		if s.certificateStatus == nil {
			return nil, store.ErrNodeState
		}
		if request.Action == "status" {
			return viewMap(s.certificateStatus())
		}
		if s.certificateClient == nil {
			return nil, store.ErrNodeState
		}
		v, e := s.certificateClient.Control(ctx, request)
		if e != nil {
			return nil, e
		}
		return viewMap(v)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	payload := map[string]any{"action": request.Action}
	if request.Action == "download" {
		payload["browser_public_key"] = request.BrowserPublicKey
		payload["browser_nonce"] = request.BrowserNonce
	}
	return s.Call(ctx, relation, "/internal/v1/certificate", payload)
}
func (s *Service) ReceiveCertificate(ctx context.Context, r store.Relationship, request certificate.Request) (certificate.View, error) {
	if !certificateRequestValid(request) {
		return certificate.View{}, store.ErrNodeState
	}
	if e := s.RequireFollower(ctx, r); e != nil {
		return certificate.View{}, e
	}
	if s.certificateStatus == nil {
		return certificate.View{}, errors.New("node certificate status unavailable")
	}
	if request.Action == "status" {
		return s.certificateStatus(), nil
	}
	if s.certificateClient == nil {
		return certificate.View{}, errors.New("certificate controller unavailable")
	}
	return s.certificateClient.Control(ctx, request)
}

// Only established storage hostnames may become browser ICE endpoints. The port
// comes from signed heartbeat facts; unadvertised legacy listeners are omitted.
func (s *Service) STUNURLs(ctx context.Context, master string, port int) ([]string, error) {
	result := []string{"stun:" + net.JoinHostPort(master, strconv.Itoa(port))}
	row, e := s.repo.ReadIdentity(ctx)
	if e != nil {
		return nil, e
	}
	if row.Role != "Master" {
		return result, nil
	}
	relations, e := s.repo.Relationships(ctx, false)
	if e != nil {
		return nil, e
	}
	sort.Slice(relations, func(i, j int) bool { return relations[i].PeerID < relations[j].PeerID })
	seen := map[string]bool{result[0]: true}
	for _, r := range relations {
		value := storageSTUNURL(r)
		if value == "" {
			continue
		}
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result, nil
}

func storageSTUNURL(r store.Relationship) string {
	if r.Direction != "downstream" || r.State != "active" {
		return ""
	}
	origin, err := Endpoint(r.Endpoint)
	if err != nil {
		return ""
	}
	u, _ := url.Parse(origin)
	port, ok := intField(r.Summary, "stun_port")
	if !ok || port <= 0 || port > 65535 {
		return ""
	}
	return "stun:" + net.JoinHostPort(u.Hostname(), strconv.Itoa(int(port)))
}

// ObservationTarget resolves only an advertised URL. Ambiguous ownership
// disables verified probing for that URL while ordinary STUN remains usable.
func (s *Service) ObservationTarget(ctx context.Context, target string) (store.Relationship, error) {
	if target == "" || len(target) > 512 {
		return store.Relationship{}, ErrCapability
	}
	relations, err := s.repo.Relationships(ctx, false)
	if err != nil {
		return store.Relationship{}, err
	}
	var found store.Relationship
	for _, relation := range relations {
		if storageSTUNURL(relation) != target {
			continue
		}
		if found.ID != "" {
			return store.Relationship{}, ErrCapability
		}
		found = relation
	}
	if found.ID == "" {
		return store.Relationship{}, ErrCapability
	}
	return found, nil
}
