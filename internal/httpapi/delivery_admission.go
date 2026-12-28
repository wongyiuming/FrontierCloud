package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

const holderHeader = "X-Media-Holder"
const checkGrantPath = "/internal/v1/delivery-admission"
const grantPrefix = "public:v3:delivery:"

type grantCache interface {
	Get(context.Context, string) *redis.StringCmd
	Set(context.Context, string, interface{}, time.Duration) *redis.StatusCmd
}

type grantRecord struct {
	SessionDigest string
	Ingress       string
	Generation    int64
}

func validHolder(value string) bool {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(raw) == 32 && len(value) == 43
}

// Only the browser and the serving owner see the per-request holder.
// Storage asks the Master about its digest, never a user's session cookie.
func grantKey(method, token, holder string) string {
	return digestHex([]byte(method + "\x00" + token + "\x00" + holder))
}

func (p *Public) bindGrant(c *gin.Context, method, token, holder string) bool {
	if token == "" || !validHolder(holder) {
		detail(c, 401, "此请求需要有效的播放授权")
		return false
	}
	ctx := c.Request.Context()
	if p.grants == nil || p.accounts == nil || p.control == nil {
		detail(c, 503, "资源授权暂不可用")
		return false
	}
	name, _ := p.accounts.cookieNames()
	cookie, err := c.Cookie(name)
	if err != nil || cookie == "" {
		detail(c, 401, "请重新登录")
		return false
	}
	ingress, err := p.control.CurrentPublicIngress(ctx)
	attested, peer := network.AuthenticatedIngressFromContext(ctx)
	if !peer {
		id, e := p.control.IdentityState(ctx)
		if e != nil || ingress.NodeID != id.ID {
			detail(c, 503, "入口已更改")
			return false
		}
	} else if ingress.NodeID != attested.NodeID || ingress.Generation != attested.Generation || ingress.PublicOrigin != attested.PublicOrigin {
		detail(c, 503, "入口已更改")
		return false
	}
	if err != nil {
		detail(c, 503, "资源授权暂不可用")
		return false
	}
	b, err := json.Marshal(grantRecord{digestHex([]byte(cookie)), ingress.NodeID, ingress.Generation})
	if err != nil || p.grants.Set(ctx, grantPrefix+grantKey(method, token, holder), b, time.Duration(protocol.TokenSeconds)*time.Second).Err() != nil {
		detail(c, 503, "资源授权暂不可用")
		return false
	}
	return true
}

// The page may hold decoded input only within the current viewing session.
// HTTP responses always remain no-store, including partial and relay reads.
func allowReadAhead(c *gin.Context, playback bool, expires int64) {
	if !playback || c.Request.Method != http.MethodGet {
		return
	}
	seconds := int64(protocol.TokenSeconds)
	if expires != 0 {
		seconds = min(seconds, int64(time.Until(time.Unix(expires, 0))/time.Second))
	}
	if seconds > 0 {
		c.Header("X-Media-Read-Ahead", strconv.FormatInt(seconds, 10))
	}
}

func (p *Public) authorizeRedirect(c *gin.Context, target string) bool {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		detail(c, 503, "资源地址不可用")
		return false
	}
	if len(c.Request.Header.Values(holderHeader)) != 1 {
		detail(c, 401, "请在已登录的浏览器内播放")
		return false
	}
	c.Header("Referrer-Policy", "no-referrer")
	return p.bindGrant(c, c.Request.Method, u.Query().Get("token"), c.GetHeader(holderHeader))
}

func (p *Public) bindUpload(c *gin.Context, token string) (string, bool) {
	var seed [32]byte
	if _, err := rand.Read(seed[:]); err != nil {
		internalError(c, err)
		return "", false
	}
	holder := base64.RawURLEncoding.EncodeToString(seed[:])
	return holder, p.bindGrant(c, http.MethodPut, token, holder)
}

func (p *Public) activeGrant(ctx context.Context, key string) (bool, error) {
	if p.grants == nil || p.accounts == nil || p.control == nil {
		return false, errors.New("admission unavailable")
	}
	data, err := p.grants.Get(ctx, grantPrefix+key).Bytes()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var g grantRecord
	if err = json.Unmarshal(data, &g); err != nil {
		return false, err
	}
	ingress, lease, err := p.control.AcquireCurrentIngress(ctx)
	if lease != nil {
		defer lease.Release()
	}
	if err != nil || lease == nil {
		return false, errors.New("ingress unavailable")
	}
	if ingress.NodeID != g.Ingress || ingress.Generation != g.Generation {
		return false, nil
	}
	valid, err := p.accounts.service.ActiveSessionDigest(ctx, g.SessionDigest)
	if err != nil || !valid {
		return false, err
	}
	if err = lease.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// RegisterDeliveryAdmission is a signed node control request with no grant
// material in its response. Every new read, seek and upload is authorized.
func (p *Public) RegisterDeliveryAdmission(router *gin.Engine, cache grantCache) {
	p.grants = cache
	router.POST(checkGrantPath, func(c *gin.Context) {
		noStore(c)
		if !nodeHTTPS(c, p.settings, p.accounts.resolver) {
			return
		}
		body, ok := nodeBody(c)
		if !ok {
			return
		}
		rel, err := p.control.Authenticate(c.Request.Context(), c.Request.Header, http.MethodPost, checkGrantPath, body, false, false)
		if err != nil || rel.Direction != "downstream" || rel.State != "active" {
			detail(c, 401, "Node authentication required")
			return
		}
		var q struct {
			Proof string `json:"proof"`
		}
		if controlJSON(body, &q) != nil || len(q.Proof) != 64 {
			detail(c, 400, "Invalid proof")
			return
		}
		if _, err = hex.DecodeString(q.Proof); err != nil {
			detail(c, 400, "Invalid proof")
			return
		}
		ok, err = p.activeGrant(c.Request.Context(), q.Proof)
		if err != nil {
			detail(c, 503, "Session service unavailable")
			return
		}
		c.JSON(200, gin.H{"allowed": ok})
	})
}

func holderProof(c *gin.Context, token string) string {
	values := c.Request.Header.Values(holderHeader)
	if len(values) != 1 || !validHolder(values[0]) {
		return ""
	}
	return grantKey(c.Request.Method, token, values[0])
}

func ownerAdmission(c *gin.Context, control *node.Service, relation store.Relationship, token string, kind any) bool {
	noStore(c)
	if kind == protocol.ServiceDelivery && c.Request.URL.RawQuery == "" && !c.Request.URL.ForceQuery {
		return true
	}
	if kind == protocol.BrowserDelivery {
		if key := holderProof(c, token); key != "" {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()
			result, err := control.Call(ctx, relation, checkGrantPath, map[string]any{"proof": key})
			if err != nil {
				detail(c, 503, "Session service unavailable")
				return false
			}
			if result["allowed"] == true {
				return true
			}
		}
	}
	detail(c, 401, "Resource authorization expired")
	return false
}
