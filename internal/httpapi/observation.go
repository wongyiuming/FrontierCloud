package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/stun"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/observation"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type MasterProbe struct {
	URL    string
	Probes *stun.Probes
}

func RegisterObservations(router *gin.Engine, a *Admin, service *observation.Service, resolver *network.Resolver, control *node.Service, local *MasterProbe) {
	attemptGate := newSelectedOriginGate(8, 2, 1)
	prepareGate := newSelectedOriginGate(8, 4, 2)
	router.POST("/api/v1/media/network-observation", func(c *gin.Context) {
		var body struct {
			MatchesVerified json.RawMessage `json:"matches_verified"`
			Verification    json.RawMessage `json:"verification_status"`
			NodeID          json.RawMessage `json:"observation_node_id"`
			UDPSource       json.RawMessage `json:"udp_source"`
			Prepare         *struct {
				Target   string `json:"target"`
				User     string `json:"user"`
				Password string `json:"password"`
			} `json:"prepare"`
			Addresses []string `json:"addresses"`
			Failure   string   `json:"failure"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024)
		if !decodeAdmin(c, &body) {
			return
		}
		identity := resolver.Resolve(c.Request)
		if identity.TrustedHeaderMissing {
			detail(c, 400, "Invalid proxy identity")
			return
		}
		if body.MatchesVerified != nil || body.Verification != nil || body.NodeID != nil || body.UDPSource != nil {
			if attemptGate.acquire() {
				defer attemptGate.release()
				if peer, err := netip.ParseAddr(identity.IP); err == nil {
					if err := service.RecordClientEvidenceAttempt(c.Request.Context(), peer); err != nil {
						internalError(c, err)
						return
					}
				}
			}
			detail(c, 400, "Server observation fields are not accepted")
			return
		}
		if len(body.Addresses) > 8 || len(body.Failure) > 32 {
			detail(c, 400, "Invalid WebRTC observation")
			return
		}
		if req := body.Prepare; req != nil {
			noStore(c)
			if control == nil || len(body.Addresses) != 0 || body.Failure != "" || len(req.Target) > 512 || len(req.User) < 4 || len(req.User) > 128 || len(req.Password) < 22 || len(req.Password) > 256 {
				detail(c, 400, "Invalid probe preparation")
				return
			}
			if !prepareGate.acquire() {
				detail(c, 429, "Probe busy")
				return
			}
			defer prepareGate.release()
			ctx := c.Request.Context()
			var nodeID, relationship string
			localTarget := local != nil && local.Probes != nil && req.Target == local.URL
			if localTarget {
				state, err := control.IdentityState(ctx)
				if err == nil && (state.Role == "Master" || state.Role == "Standalone") {
					nodeID = state.ID
				}
			} else {
				rel, err := control.ObservationTarget(ctx, req.Target)
				if err == nil {
					nodeID, relationship = rel.PeerID, rel.ID
				}
			}
			if nodeID == "" {
				detail(c, 409, "Probe unavailable")
				return
			}
			peer, err := netip.ParseAddr(identity.IP)
			if err != nil {
				detail(c, 400, "Invalid peer")
				return
			}
			if err := service.ReserveNodeProbe(ctx, peer, nodeID); err != nil {
				detail(c, 429, "Probe unavailable")
				return
			}
			id, err := service.BeginNodeProbe(peer, nodeID)
			if err != nil {
				detail(c, 429, "Probe unavailable")
				return
			}
			host, _, err := net.SplitHostPort(strings.TrimPrefix(req.Target, "stun:"))
			if err != nil {
				detail(c, 409, "Probe unavailable")
				return
			}
			lookup, cancel := context.WithTimeout(ctx, time.Second)
			ips, err := net.DefaultResolver.LookupNetIP(lookup, "ip4", host)
			cancel()
			if err != nil || len(ips) == 0 {
				detail(c, 409, "Probe unavailable")
				return
			}
			var user, pwd string
			if localTarget {
				user, pwd = stun.NewICECredentials()
				err = local.Probes.Prepare(id, nodeID, user, pwd, req.User, req.Password)
			} else {
				user, pwd, err = control.PrepareObservation(ctx, relationship, nodeID, id, req.User, req.Password)
			}
			if err != nil {
				detail(c, 409, "Probe unavailable")
				return
			}
			c.JSON(200, gin.H{"user": user, "password": pwd, "address": ips[0].Unmap().String()})
			return
		}
		value, err := service.Record(c.Request.Context(), identity.IP, body.Addresses, body.Failure)
		if errors.Is(err, observation.ErrRateLimit) {
			detail(c, 429, err.Error())
			return
		}
		if errors.Is(err, observation.ErrObservation) {
			detail(c, 400, err.Error())
			return
		}
		if err != nil {
			internalError(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, value)
	})
	group := router.Group("/api/v1/media/admin/network", a.transport, a.authenticate)
	group.GET("/observations", func(c *gin.Context) {
		f := store.ObservationFilter{PublicIP: c.Query("public_ip"), WebRTCIP: c.Query("webrtc_ip"), MatchMode: c.DefaultQuery("match_mode", "exact"), View: c.DefaultQuery("view", "pairs"), Page: 1, PageSize: 100}
		if f.View != "pairs" && f.View != "public" && f.View != "webrtc" && f.View != "attempts" || f.View == "attempts" && f.WebRTCIP != "" || f.MatchMode != "exact" && f.MatchMode != "fuzzy" {
			invalid(c, "query", "view")
			return
		}
		if utf8.RuneCountInString(f.PublicIP) > 45 || utf8.RuneCountInString(f.WebRTCIP) > 45 {
			invalid(c, "query", "ip")
			return
		}
		if !securityPage(c, &f.Page, &f.PageSize) {
			return
		}
		result, f, err := service.List(c.Request.Context(), f)
		if errors.Is(err, observation.ErrObservation) {
			detail(c, 400, "IP 查询参数无效")
			return
		}
		if err != nil {
			securityError(c, err)
			return
		}
		// Historical rows are client declarations, even if their old matching
		// counter compared equal to the HTTP source.
		response := gin.H{"pagination": gin.H{"page": f.Page, "page_size": f.PageSize, "pages": max(1, (result.Total+f.PageSize-1)/f.PageSize), "total": result.Total}, "filters": gin.H{"public_ip": optionalFilter(f.PublicIP), "webrtc_ip": optionalFilter(f.WebRTCIP), "match_mode": f.MatchMode}, "view": f.View}
		if f.View == "attempts" {
			response["items"] = result.Attempts
		} else if f.View == "pairs" {
			response["items"] = result.Items
		} else {
			response["groups"] = result.Groups
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(200, response)
	})
}
func optionalFilter(value string) any {
	if value == "" {
		return nil
	}
	return value
}
