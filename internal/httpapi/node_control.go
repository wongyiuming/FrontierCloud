package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/observation"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/stun"
	"io"
	"net/http"
	"net/netip"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/security"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func nodeHTTPS(c *gin.Context, settings config.Config, resolver *network.Resolver) bool {
	noStore(c)
	c.Header("Cache-Control", "no-store")
	identity := resolver.Resolve(c.Request)
	secure := c.Request.TLS != nil || (identity.FromTrustedProxy && len(c.Request.Header.Values("X-Forwarded-Proto")) == 1 && c.GetHeader("X-Forwarded-Proto") == "https")
	if !settings.TLSEnabled || !secure {
		detail(c, 403, "节点控制面仅允许已启用 TLS 的 HTTPS")
		return false
	}
	return true
}
func nodeBody(c *gin.Context) ([]byte, bool) {
	controller := http.NewResponseController(c.Writer)
	_ = controller.SetReadDeadline(time.Now().Add(10 * time.Second))
	defer controller.SetReadDeadline(time.Time{})
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, node.MaxControlBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			detail(c, 413, "Control message too large")
		} else {
			detail(c, 400, "Invalid control message")
		}
		return nil, false
	}
	return body, true
}
func controlJSON(body []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var tail any
	if err := decoder.Decode(&tail); err != io.EOF {
		return errors.New("trailing control JSON")
	}
	return nil
}

// RegisterNodeControl separates small bounded control bodies from resource
// data-plane handlers. Authentication signs the exact raw body and query path.
func RegisterNodeControl(router *gin.Engine, settings config.Config, resolver *network.Resolver, service *node.Service, observations *observation.Service, probes *stun.Probes, policy *security.Service) {
	// Paired storage nodes may be untrusted. Keep this optional proof endpoint
	// from monopolizing the Master even if a relationship credential is abused.
	selectedProofGate := newSelectedOriginGate(8, 8, 2)
	receiptGate := newSelectedOriginGate(8, 8, 2)
	router.POST("/internal/v1/pair", func(c *gin.Context) {
		if !nodeHTTPS(c, settings, resolver) {
			return
		}
		body, ok := nodeBody(c)
		if !ok {
			return
		}
		var value struct {
			Package    node.Envelope `json:"package"`
			Master     node.Envelope `json:"master"`
			ID         string        `json:"relationship_id"`
			Credential string        `json:"credential"`
		}
		if controlJSON(body, &value) != nil {
			detail(c, 409, "配对被拒绝：包无效、身份不匹配、已使用或已过期")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		if err := service.ConsumePair(ctx, value.Package, value.Master, value.ID, value.Credential); err != nil {
			detail(c, 409, "配对被拒绝：包无效、身份不匹配、已使用或已过期")
			return
		}
		c.JSON(200, gin.H{"state": "pending", "protocol": protocol.Version})
	})
	routes := []string{"confirm", "revoke", "heartbeat", "selected-admin-origin"}
	observationSlots := make(chan struct{}, 2)
	sampleGate := newSelectedOriginGate(2, 1, 1)
	policyGate := newSelectedOriginGate(4, 4, 2)
	if policy != nil {
		routes = append(routes, "host-ip-policy", "host-port-observation")
	}
	if observations != nil {
		routes = append(routes, "observation-receipt")
	}
	if probes != nil {
		routes = append(routes, "observation-prepare")
	}
	for _, route := range routes {
		router.POST("/internal/v1/"+route, func(c *gin.Context) {
			if !nodeHTTPS(c, settings, resolver) {
				return
			}
			if route == "observation-receipt" || route == "observation-prepare" {
				if !receiptGate.acquire() {
					detail(c, 429, "Observation receiver busy")
					return
				}
				defer receiptGate.release()
			}
			if route == "host-port-observation" {
				select {
                case observationSlots <- struct{}{}:
                    defer func(){<-observationSlots}()
                default:
					detail(c, 429, "Host observation receiver busy")
					return
				}
				c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512)
			}
			if route == "host-ip-policy" {
				if !policyGate.acquire() {
					detail(c, 429, "Policy receiver busy")
					return
				}
				defer policyGate.release()
			}
			if route == "selected-admin-origin" {
				if !selectedProofGate.acquire() {
					detail(c, 429, "Origin proof busy")
					return
				}
				defer selectedProofGate.release()
			}
			body, ok := nodeBody(c)
			if !ok {
				return
			}
			ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
			defer cancel()
			path := c.Request.URL.EscapedPath()
			if c.Request.URL.RawQuery != "" {
				path += "?" + c.Request.URL.RawQuery
			}
			relation, err := service.Authenticate(ctx, c.Request.Header, c.Request.Method, path, body, route == "confirm" || route == "revoke", route == "revoke")
			if err != nil {
				if errors.Is(err, node.ErrAuthentication) {
					detail(c, 401, "Invalid relationship authentication")
				} else {
					internalError(c, err)
				}
				return
			}
			var value map[string]any
			if len(body) == 0 {
				value = map[string]any{}
			} else if controlJSON(body, &value) != nil || value == nil {
				detail(c, 400, "Invalid control message")
				return
			}
			switch route {
			case "host-port-observation":
				if relation.State != "active" || relation.Direction != "downstream" {
					detail(c, 403, "Active downstream relationship required")
					return
				}
				raw, _ := value["source"].(string)
				address, parseErr := netip.ParseAddr(raw)
				number, _ := value["port"].(json.Number)
				port, portErr := number.Int64()
				transport,_:=value["protocol"].(string)
                if len(value) != 3 || (transport!="tcp" && transport!="udp") || parseErr != nil || address.Zone() != "" || address.Unmap().IsUnspecified() || address.Unmap().IsMulticast() || address.Unmap().IsLoopback() || portErr != nil || port <= 0 || port > 65535 {
					detail(c, 400, "Invalid port observation")
					return
				}
				if transport=="udp" {
                    if !sampleGate.acquire(){detail(c,429,"UDP observation receiver busy");return}; defer sampleGate.release()
                    err=policy.RecordUDPObservation(ctx,address,uint16(port),relation.PeerID)} else {_,err=policy.InvalidPort(ctx,address.String(),uint16(port),store.AdminAudit{SourceSummary:"host-monitor:"+relation.PeerID})}
                if err != nil {
					internalError(c, err)
					return
				}
				c.JSON(http.StatusOK, gin.H{"recorded": true})
				return
			case "host-ip-policy":
				challenge, ok := value["challenge"].(string)
				known, conditional := value["known_sha256"].(string)
				if !ok || !node.ValidIdentifier(challenge) || len(value) != 1 && !(len(value) == 2 && conditional && len(known) == 64) {
					detail(c, 400, "Invalid policy challenge")
					return
				}
				if relation.State != "active" || relation.Direction != "downstream" {
					detail(c, 403, "Active downstream relationship required")
					return
				}
				snapshot, generation, err := policy.PublishedHostPolicy(ctx)
				if err != nil {
					detail(c, 503, "IP policy unavailable")
					return
				}
				proof, err := service.SignHostPolicy(ctx, relation, challenge, snapshot, known, generation)
				if err != nil {
					detail(c, 403, "IP policy unavailable")
					return
				}
				c.JSON(http.StatusOK, proof)
				return
			case "observation-prepare":
				if relation.Direction != "upstream" || relation.State != "active" {
					detail(c, 403, "Active upstream relationship required")
					return
				}
				id, _ := value["probe_id"].(string)
				nodeUser, _ := value["node_user"].(string)
				nodePassword, _ := value["node_password"].(string)
				browserUser, _ := value["browser_user"].(string)
				browserPassword, _ := value["browser_password"].(string)
				if len(value) != 5 || probes.Prepare(id, relation.ID, nodeUser, nodePassword, browserUser, browserPassword) != nil {
					detail(c, 409, "Observation unavailable")
					return
				}
				c.JSON(http.StatusOK, gin.H{"state": "prepared"})
				return
			case "observation-receipt":
				if relation.Direction != "downstream" || relation.State != "active" {
					detail(c, 403, "Active downstream relationship required")
					return
				}
				id, idOK := value["probe_id"].(string)
				endpoint, sourceOK := value["udp_source"].(string)
				stamp, timeOK := value["observed_at"].(string)
				source, parseSource := netip.ParseAddrPort(endpoint)
				at, parseTime := time.Parse(time.RFC3339Nano, stamp)
				if len(value) != 3 || !idOK || len(id) != 64 || !sourceOK || !timeOK || parseSource != nil || parseTime != nil {
					detail(c, 400, "Invalid observation receipt")
					return
				}
				err = observations.CompleteNodeProbe(ctx, id, relation.PeerID, source, at)
				if errors.Is(err, observation.ErrObservation) || errors.Is(err, store.ErrPolicy) {
					detail(c, 409, "Observation session rejected")
					return
				}
				if err != nil {
					internalError(c, err)
					return
				}
				c.JSON(http.StatusOK, gin.H{"state": "recorded"})
				return
			case "selected-admin-origin":
				challenge, ok := value["challenge"].(string)
				if !ok || len(value) != 1 || !node.ValidIdentifier(challenge) {
					detail(c, 400, "Invalid control message")
					return
				}
				signed, e := service.SignSelectedAdminOrigin(ctx, relation, challenge)
				if e != nil {
					detail(c, 403, "Origin proof unavailable")
					return
				}
				c.JSON(200, signed)
				return
			case "confirm":
				err = service.Confirm(ctx, relation)
			case "revoke":
				err = service.ReceiveRevocation(ctx, relation)
			case "heartbeat":
				var result map[string]any
				result, err = service.ReceiveHeartbeat(ctx, relation, value)
				if err != nil {
					if errors.Is(err, store.ErrNodeState) {
						detail(c, 409, "Node state conflict")
					} else {
						detail(c, 400, "Invalid heartbeat configuration")
					}
					return
				}
				c.JSON(200, result)
				return
			}
			if err != nil {
				if errors.Is(err, store.ErrNodeState) {
					detail(c, 409, "Node state conflict")
				} else {
					internalError(c, err)
				}
				return
			}
			state := "active"
			if route == "revoke" {
				state = "revoked"
			}
			c.JSON(200, gin.H{"state": state, "protocol": protocol.Version})
		})
	}
}
