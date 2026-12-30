package httpapi

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/karaoke"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func (a *KaraokeAccounts) writeOrigin(c *gin.Context) bool {
	origin := "https://" + c.Request.Host
	if !a.public.settings.TLSEnabled {
		origin = "http://" + c.Request.Host
	}
	if peer, ok := network.AuthenticatedIngressFromContext(c.Request.Context()); ok {
		origin = peer.PublicOrigin
	}
	if !sameOriginPost(c, origin) {
		detail(c, 403, "请求来源不匹配")
		return false
	}
	return true
}
func (a *KaraokeAccounts) flowName() string {
	name, _ := a.cookieNames()
	return strings.TrimSuffix(name, "session") + "flow"
}
func (a *KaraokeAccounts) setFlow(c *gin.Context, token string, age int) {
	if token == "" {
		age = -1
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: a.flowName(), Value: token, Path: "/", MaxAge: age, HttpOnly: true, Secure: a.public.settings.TLSEnabled, SameSite: http.SameSiteLaxMode})
}
func (a *KaraokeAccounts) preSession(c *gin.Context, create, write bool) *karaoke.Flow {
	if write && !a.writeOrigin(c) {
		return nil
	}
	if len(c.Request.CookiesNamed(a.flowName())) > 1 {
		detail(c, 403, "请求校验失败")
		return nil
	}
	token, _ := c.Cookie(a.flowName())
	f, err := a.service.ReadFlow(c.Request.Context(), token)
	if err != nil {
		karaokeError(c, err)
		return nil
	}
	if f == nil && create {
		f, token, err = a.service.StartFlow(c.Request.Context(), a.info(c).IP)
		if err != nil {
			karaokeError(c, err)
			return nil
		}
		a.setFlow(c, token, karaoke.FlowTTL)
		c.Set("started_public_flow", true)
	}
	if f == nil {
		c.Header("X-Public-Flow-Expired", "1")
		detail(c, 401, "会话已过期，请重新登录")
		return nil
	}
	if write && (len(c.Request.Header.Values("X-Karaoke-CSRF")) != 1 || subtle.ConstantTimeCompare([]byte(f.CSRF), []byte(c.GetHeader("X-Karaoke-CSRF"))) != 1) {
		detail(c, 403, "请求校验失败")
		return nil
	}
	return f
}
func (a *KaraokeAccounts) sendFlow(c *gin.Context, f *karaoke.Flow) {
	secret, qr, err := a.service.Enrollment(c.Request.Context(), f)
	if err != nil {
		if karaoke.IsExpired(err) {
			_ = a.service.Cancel(c.Request.Context(), f)
		}
		karaokeError(c, err)
		return
	}
	// A user can submit the password just before the initial flow expires.
	// Match the new challenge deadline without extending it on a refresh.
	if c.Request.Method == http.MethodPost && f.Step != "login" && !c.GetBool("started_public_flow") {
		token, _ := c.Cookie(a.flowName())
		a.setFlow(c, token, max(1, int(f.Expires-time.Now().Unix())))
	}
	result := gin.H{"csrf": f.CSRF, "step": f.Step, "expires_at": accountTime(f.Expires)}
	if secret != "" {
		result["secret"] = secret
		result["qr"] = qr
	}
	c.JSON(200, result)
}
func (a *KaraokeAccounts) checkHolder(c *gin.Context, f *karaoke.Flow) bool {
	if f.Holder == "" {
		return true
	}
	name, _ := a.cookieNames()
	token, _ := c.Cookie(name)
	if karaoke.SessionScope(token) != f.Holder {
		_ = a.service.Cancel(c.Request.Context(), f)
		detail(c, 401, "请重新登录")
		return false
	}
	_, ok := a.current(c, false, false)
	if !ok && c.Writer.Status() == 401 {
		_ = a.service.Cancel(c.Request.Context(), f)
	}
	return ok
}

func (a *KaraokeAccounts) flow(c *gin.Context) {
	if f := a.preSession(c, true, false); f != nil && a.checkHolder(c, f) {
		a.sendFlow(c, f)
	}
}
func (a *KaraokeAccounts) captcha(c *gin.Context) {
	f := a.preSession(c, false, false)
	if f == nil {
		return
	}
	id, err := a.service.Captcha(c.Request.Context(), f, c.Query("purpose"), a.info(c).IP)
	if err != nil {
		karaokeError(c, err)
		return
	}
	uri := "/api/v1/karaoke/account/captcha/" + id
	c.JSON(200, gin.H{"challenge": id, "image_url": uri, "audio_url": uri + "?audio=1"})
}
func (a *KaraokeAccounts) captchaImage(c *gin.Context) {
	f := a.preSession(c, false, false)
	if f == nil {
		return
	}
	data, mime, err := a.service.CaptchaImage(c.Request.Context(), f, c.Param("challenge"), a.info(c).IP, c.Query("audio") == "1")
	if err != nil {
		karaokeError(c, err)
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(200, mime, data)
}

func (a *KaraokeAccounts) credentials(register bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		f := a.preSession(c, false, true)
		if f == nil {
			return
		}
		if f.Step != "login" {
			detail(c, 409, "请完成或取消当前验证")
			return
		}
		var body struct {
			Username, Password, Challenge, Captcha string
			Confirm                                string   `json:"confirm_password"`
			Addresses                              []string `json:"webrtc_addresses"`
		}
		if !smallStrictJSON(c, &body) || utf8.RuneCountInString(body.Username) < 1 || utf8.RuneCountInString(body.Username) > 64 || utf8.RuneCountInString(body.Password) < 1 || utf8.RuneCountInString(body.Password) > 128 || len(body.Challenge) > 32 || len(body.Captcha) > 12 || len(body.Addresses) > 8 {
			invalid(c, "body", "credentials")
			return
		}
		var err error
		var session karaoke.Session
		if register {
			err = a.service.Register(c.Request.Context(), f, body.Username, body.Password, body.Confirm, body.Challenge, body.Captcha, a.info(c))
		} else {
			session, err = a.service.Login(c.Request.Context(), f, body.Username, body.Password, body.Challenge, body.Captcha, a.info(c))
		}
		if err != nil {
			karaokeError(c, err)
			return
		}
		if session.Token != "" {
			a.cookies(c, session, false)
			c.JSON(200, gin.H{"step": "complete", "scope": karaoke.SessionScope(session.Token)})
			return
		}
		a.sendFlow(c, f)
	}
}

func (a *KaraokeAccounts) verify(c *gin.Context) {
	f := a.preSession(c, false, true)
	if f == nil || !a.checkHolder(c, f) {
		return
	}
	var body struct{ Code string }
	if !smallStrictJSON(c, &body) {
		invalid(c, "body", "code")
		return
	}
	result, err := a.service.Verify(c.Request.Context(), f, body.Code, a.info(c))
	if err != nil {
		karaokeError(c, err)
		return
	}
	a.cookies(c, result.Session, result.Relogin)
	out := gin.H{"step": "complete"}
	if result.Relogin {
		out["step"] = "login"
	}
	if result.Codes != nil {
		if !result.Relogin {
			out["scope"] = karaoke.SessionScope(result.Session.Token)
		}
		out["recovery_codes"] = result.Codes
	}
	c.JSON(200, out)
}
func (a *KaraokeAccounts) cancel(c *gin.Context) {
	f := a.preSession(c, false, true)
	if f == nil {
		return
	}
	if err := a.service.Cancel(c.Request.Context(), f); err != nil {
		karaokeError(c, err)
		return
	}
	c.JSON(200, gin.H{"step": "login"})
}
func (a *KaraokeAccounts) recover(c *gin.Context) {
	f := a.preSession(c, false, true)
	if f == nil {
		return
	}
	var body struct {
		Username, Mode, Password, Code, Challenge, Captcha string
		Recovery                                           string `json:"recovery_code"`
	}
	if !smallStrictJSON(c, &body) {
		invalid(c, "body", "payload")
		return
	}
	if err := a.service.Recover(c.Request.Context(), f, body.Mode, body.Username, body.Password, body.Code, body.Recovery, body.Challenge, body.Captcha, a.info(c)); err != nil {
		karaokeError(c, err)
		return
	}
	a.sendFlow(c, f)
}
func (a *KaraokeAccounts) reset(c *gin.Context) {
	f := a.preSession(c, false, true)
	if f == nil {
		return
	}
	var body struct {
		Password string `json:"new_password"`
		Confirm  string `json:"confirm_password"`
	}
	if !smallStrictJSON(c, &body) {
		invalid(c, "body", "payload")
		return
	}
	if err := a.service.Reset(c.Request.Context(), f, body.Password, body.Confirm, a.info(c)); err != nil {
		karaokeError(c, err)
		return
	}
	c.JSON(200, gin.H{"step": "login", "relogin_required": true})
}

func (a *KaraokeAccounts) status(c *gin.Context) { a.identity(c, true) }

// A status poll is read-only. Only activity with a valid write proof moves
// the Redis deadline and reissues the existing pair of persistent cookies.
func (a *KaraokeAccounts) renew(c *gin.Context) {
	session, ok := a.sessionCookies(c, true)
	if !ok || !a.writeOrigin(c) {
		return
	}
	user, err := a.service.RenewSession(c.Request.Context(), session, c.GetHeader("X-Karaoke-CSRF"))
	if err != nil {
		karaokeError(c, err)
		return
	}
	c.Set("karaoke_user_id", user.ID)
	a.cookies(c, session, false)
	c.JSON(http.StatusOK, gin.H{"available": true, "authenticated": true, "scope": karaoke.SessionScope(session.Token)})
}

func (a *KaraokeAccounts) profile(c *gin.Context) {
	if c.Request.URL.RawQuery != "" {
		invalid(c, "query", "profile")
		return
	}
	a.identity(c, false)
}
func (a *KaraokeAccounts) identity(c *gin.Context, optional bool) {
	u, ok := a.current(c, false, optional)
	if !ok {
		return
	}
	out := gin.H{"available": true, "authenticated": u != nil}
	if u != nil {
		name, _ := a.cookieNames()
		token, _ := c.Cookie(name)
		out["scope"] = karaoke.SessionScope(token)
		if !optional {
			state, err := a.service.Profile(c.Request.Context(), *u)
			if err != nil {
				karaokeError(c, err)
				return
			}
			out["user"] = userJSON(*u, state)
			// Recording capacity is a display hint. An unavailable pool must
			// not block account access or the lightweight session check.
			out["storage_available"] = false
			if pool, err := a.public.media.StoragePool(c.Request.Context()); err == nil {
				members, _ := pool["members"].([]store.StorageMember)
				for _, m := range members {
					if m.ID != "auto" && m.Enabled != 0 && m.Writable != 0 && m.Health == "online" {
						out["storage_available"] = true
						break
					}
				}
			}
		}
	}
	c.JSON(200, out)
}

func (a *KaraokeAccounts) logout(all bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		u, ok := a.current(c, true, false)
		if !ok {
			return
		}
		var err error
		name, _ := a.cookieNames()
		token, _ := c.Cookie(name)
		if all {
			err = a.service.LogoutAll(c.Request.Context(), *u, a.info(c))
		} else {
			err = a.service.Logout(c.Request.Context(), *u, token, a.info(c))
		}
		if err != nil {
			karaokeError(c, err)
			return
		}
		a.cookies(c, karaoke.Session{}, true)
		c.JSON(200, gin.H{"status": "ok"})
	}
}

func (a *KaraokeAccounts) sensitive(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		u, ok := a.current(c, true, false)
		if !ok {
			return
		}
		var body struct {
			Current string `json:"current_password"`
			Code    string
			New     string `json:"new_password"`
			Confirm string `json:"confirm_password"`
		}
		if !smallStrictJSON(c, &body) {
			invalid(c, "body", "payload")
			return
		}
		var f *karaoke.Flow
		if action == "rebind" {
			f = a.preSession(c, true, false)
			if f == nil {
				return
			}
		}
		info := a.info(c)
		if action == "rebind" {
			name, _ := a.cookieNames()
			token, _ := c.Cookie(name)
			info.SessionScope = karaoke.SessionScope(token)
		}
		codes, err := a.service.Sensitive(c.Request.Context(), *u, action, body.Current, body.Code, body.New, body.Confirm, f, info)
		if err != nil {
			karaokeError(c, err)
			return
		}
		switch action {
		case "rebind":
			a.sendFlow(c, f)
		case "recovery-codes":
			c.JSON(200, gin.H{"recovery_codes": codes})
		case "password":
			a.cookies(c, karaoke.Session{}, true)
			c.JSON(200, gin.H{"status": "ok", "step": "login", "relogin_required": true})
		case "account-delete":
			_, complete, err := a.service.DeleteUser(c.Request.Context(), u.ID, a.info(c), "", u)
			if err != nil {
				karaokeError(c, err)
				return
			}
			a.cookies(c, karaoke.Session{}, true)
			status := "deleting"
			if complete {
				status = "deleted"
			}
			c.JSON(200, gin.H{"status": status})
		}
	}
}
