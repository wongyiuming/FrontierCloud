package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type KaraokeAccounts struct {
	service  *karaoke.Service
	public   *Public
	admin    *Admin
	resolver *network.Resolver
}

func RegisterKaraokeAccounts(router *gin.Engine, service *karaoke.Service, public *Public, admin *Admin, resolver *network.Resolver) *KaraokeAccounts {
	a := &KaraokeAccounts{service: service, public: public, admin: admin, resolver: resolver}
	service.ConfigureFactors(public.settings.SecretsDirectory)
	public.accounts = a
	g := router.Group("/api/v1/karaoke/account", func(c *gin.Context) {
		noStore(c)
		if public.settings.TLSEnabled && !secureKaraokeTransport(c.Request, resolver) {
			detail(c, 426, "账号访问需要 HTTPS")
			c.Abort()
			return
		}
		if err := service.RequireIdentityAuthority(c.Request.Context()); err != nil {
			karaokeError(c, err)
			c.Abort()
			return
		}
		c.Next()
	})
	g.GET("/flow", a.flow)
	g.GET("/captcha", a.captcha)
	g.GET("/captcha/:challenge", a.captchaImage)
	g.POST("/register", a.credentials(true))
	g.POST("/login", a.credentials(false))
	g.POST("/verify", a.verify)
	g.POST("/cancel", a.cancel)
	g.POST("/recover", a.recover)
	g.POST("/reset", a.reset)
	g.GET("/status", a.status)
	g.POST("/status", a.renew)
	g.GET("/profile", a.profile)
	g.GET("/listening-position", a.listeningPosition)
	g.POST("/listening-position", a.saveListeningPosition)
	g.POST("/logout", a.logout(false))
	g.POST("/logout-all", a.logout(true))
	g.POST("/password", a.sensitive("password"))
	g.POST("/rebind", a.sensitive("rebind"))
	g.POST("/recovery-codes", a.sensitive("recovery-codes"))
	g.DELETE("", a.sensitive("account-delete"))
	if admin != nil {
		policy := router.Group("/api/v1/media/admin/site/registration-policy", admin.transport, admin.authenticate)
		policy.GET("", a.registrationPolicy)
		policy.POST("", a.setRegistrationPolicy)
		users := router.Group("/api/v1/media/admin/users", admin.transport, admin.authenticate)
		users.GET("", a.listUsers)
		users.GET("/:user/audit", a.userAudit)
		users.POST("/:user", a.mutateUser)
	}
	return a
}
func karaokeError(c *gin.Context, err error) {
	var rejected *karaoke.Error
	if errors.As(err, &rejected) {
		if rejected.FlowExpired {
			c.Header("X-Public-Flow-Expired", "1")
		}
		if rejected.Status == 429 {
			c.Header("Retry-After", strconv.Itoa(max(1, rejected.RetryAfter)))
		}
		if rejected.Captcha {
			c.Header("X-Captcha-Required", "1")
		} else if rejected.Status == 401 {
			c.Header("X-Captcha-Required", "0")
		}
		detail(c, rejected.Status, rejected.Detail)
		return
	}
	internalError(c, err)
}
func accountTime(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).UTC().Format(time.RFC3339)
}
func userJSON(v store.KaraokeUser, state store.AuthState) gin.H {
	return gin.H{"user_id": v.ID, "username": v.Username, "status": v.Status, "quota_bytes": v.Quota, "used_bytes": v.Used, "created_at": accountTime(v.CreatedAt), "factor_status": state.Factor, "password_set": v.PasswordHash != "", "password_changed_at": accountTime(state.PasswordChanged), "last_login_at": accountTime(state.LastLogin)}
}
func (a *KaraokeAccounts) info(c *gin.Context) karaoke.RequestInfo {
	return karaoke.RequestInfo{IP: a.resolver.Resolve(c.Request).IP, RequestID: c.GetString("request_id"), TraceID: c.GetString("trace_id")}
}
func (a *KaraokeAccounts) cookieNames() (string, string) {
	prefix := ""
	if a.public.settings.TLSEnabled {
		prefix = "__Host-"
	}
	return prefix + "karaoke_session", prefix + "karaoke_csrf"
}
func (a *KaraokeAccounts) cookies(c *gin.Context, s karaoke.Session, clear bool) {
	name, csrf := a.cookieNames()
	age := karaoke.SessionTTL
	if clear {
		age = -1
	}
	for _, v := range []struct {
		name, value string
		private     bool
	}{{name, s.Token, true}, {csrf, s.CSRF, false}} {
		http.SetCookie(c.Writer, &http.Cookie{Name: v.name, Value: v.value, Path: "/", MaxAge: age, HttpOnly: v.private, Secure: a.public.settings.TLSEnabled, SameSite: http.SameSiteLaxMode})
	}
}
func (a *KaraokeAccounts) sessionCookies(c *gin.Context, mutation bool) (karaoke.Session, bool) {
	name, csrf := a.cookieNames()
	token, _ := c.Cookie(name)
	cookie, _ := c.Cookie(csrf)
	if len(c.Request.CookiesNamed(name)) > 1 || mutation && (len(c.Request.CookiesNamed(csrf)) > 1 || len(c.Request.Header.Values("X-Karaoke-CSRF")) > 1) {
		detail(c, 403, "卡拉OK请求校验失败")
		return karaoke.Session{}, false
	}
	return karaoke.Session{Token: token, CSRF: cookie}, true
}
func (a *KaraokeAccounts) current(c *gin.Context, mutation, optional bool) (*store.KaraokeUser, bool) {
	session, ok := a.sessionCookies(c, mutation)
	if !ok {
		return nil, false
	}
	user, err := a.service.CurrentUser(c.Request.Context(), session.Token, session.CSRF, c.GetHeader("X-Karaoke-CSRF"), mutation, optional)
	if err != nil {
		karaokeError(c, err)
		return nil, false
	}
	if mutation && !a.writeOrigin(c) {
		return nil, false
	}
	if user != nil {
		c.Set("karaoke_user_id", user.ID)
	}
	return user, true
}
func (a *KaraokeAccounts) userAudit(c *gin.Context) {
	noStore(c)
	events, err := a.service.AccountEvents(c.Request.Context(), c.Param("user"))
	if err != nil {
		karaokeError(c, err)
		return
	}
	c.JSON(200, gin.H{"items": events})
}
func (a *KaraokeAccounts) listUsers(c *gin.Context) {
	noStore(c)
	q := strings.TrimSpace(c.Query("q"))
	if utf8.RuneCountInString(q) == 1 {
		detail(c, 400, "用户查询至少输入 2 个字符")
		return
	}
	runes := []rune(q)
	if len(runes) > 64 {
		q = string(runes[:64])
	}
	page, size := 1, 50
	for key, target := range map[string]*int{"page": &page, "page_size": &size} {
		if raw, ok := c.GetQuery(key); ok {
			value, err := strconv.Atoi(raw)
			if err != nil {
				invalid(c, "query", key)
				return
			}
			*target = value
		}
	}
	result, err := a.service.ListUsers(c.Request.Context(), q, c.Query("status"), page, size)
	if err != nil {
		karaokeError(c, err)
		return
	}
	items := []gin.H{}
	for _, v := range result.Items {
		state, err := a.service.Profile(c.Request.Context(), v)
		if err != nil {
			karaokeError(c, err)
			return
		}
		entry := userJSON(v, state)
		entry["recent_failures"] = state.Failures
		entry["locked_until"] = accountTime(state.LockedUntil)
		items = append(items, entry)
	}
	c.JSON(200, gin.H{"items": items,
		"pagination": gin.H{"page": result.Page, "pages": result.Pages, "total": result.Total}})
}
func (a *KaraokeAccounts) mutateUser(c *gin.Context) {
	var body struct {
		Action    string `json:"action"`
		Quota     *int64 `json:"quota_mib"`
		Reason    string
		Verified  bool
		Confirmed bool
	}
	if !smallStrictJSON(c, &body) {
		invalid(c, "body", "payload")
		return
	}
	id, actor := c.Param("user"), session(c).Hash
	info := a.info(c)
	info.Reason = strings.TrimSpace(body.Reason)
	if utf8.RuneCountInString(info.Reason) > 200 {
		invalid(c, "body", "reason")
		return
	}
	switch body.Action {
	case "revoke", "rebind", "unlock", "ban", "unban", "delete", "quota":
	default:
		invalid(c, "body", "action")
		return
	}
	info.OwnershipVerified = body.Verified
	defer func() {
		if c.Writer.Status() >= 400 {
			if err := a.service.RejectedAction(c.Request.Context(), id, body.Action, info, actor); err != nil {
				_ = c.Error(err)
			}
		}
	}()
	if body.Action != "quota" && (!body.Confirmed || info.Reason == "") || body.Action == "rebind" && !body.Verified {
		detail(c, 400, "请核验归属、填写原因并确认操作")
		return
	}
	if body.Action == "revoke" || body.Action == "rebind" || body.Action == "unlock" {
		grant, err := a.service.ManageSecurity(c.Request.Context(), id, body.Action, info, actor)
		if err != nil {
			karaokeError(c, err)
			return
		}
		noStore(c)
		result := gin.H{"status": "ok"}
		if grant != "" {
			result["grant"] = grant
			result["expires_in"] = karaoke.ChallengeTTL
		}
		c.JSON(200, result)
		return
	}
	if body.Quota != nil && (*body.Quota < 1 || *body.Quota > 10*1024*1024) || body.Action == "quota" && body.Quota == nil {
		invalid(c, "body", "quota_mib")
		return
	}

	if body.Action == "delete" {
		found, complete, err := a.service.DeleteUser(c.Request.Context(), id, info, actor, nil)
		if err != nil {
			karaokeError(c, err)
			return
		}
		if !found {
			detail(c, 404, "用户不存在")
			return
		}
		status := "deleting"
		if complete {
			status = "deleted"
		}
		c.JSON(200, gin.H{"status": status})
		return
	}
	quota := int64(0)
	if body.Quota != nil {
		quota = *body.Quota * 1024 * 1024
	}
	if err := a.service.MutateUser(c.Request.Context(), id, body.Action, quota, info, actor); err != nil {
		karaokeError(c, err)
		return
	}
	c.JSON(200, gin.H{"status": "ok"})
}
