package httpapi

import (
	"errors"
	"path"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/frontiercloud/internal/karaoke"
	"github.com/wongyiuming/frontiercloud/internal/media"
	"github.com/wongyiuming/frontiercloud/internal/store"
)

var progressWriter = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func positionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, store.ErrAccountConflict):
		detail(c, 401, "登录已失效")
	case errors.Is(err, store.ErrProgressConflict):
		detail(c, 409, "播放进度已更新，请重新确认")
	case errors.Is(err, store.ErrProgressInvalid):
		detail(c, 400, "播放进度无效")
	case errors.Is(err, store.ErrProgressUnavailable):
		detail(c, 404, "曲目不可用")
	case errors.Is(err, media.ErrRecovery):
		detail(c, 503, "曲库暂不可用，请稍后重试")
	default:
		karaokeError(c, err)
	}
}

func (a *KaraokeAccounts) listeningPosition(c *gin.Context) {
	user, ok := a.current(c, false, false)
	if !ok {
		return
	}
	if c.Request.URL.RawQuery != "" {
		positionError(c, store.ErrProgressInvalid)
		return
	}
	ctx := c.Request.Context()
	p, err := a.service.MusicProgress(ctx, *user)
	if err != nil {
		positionError(c, err)
		return
	}
	name, _ := a.cookieNames()
	token, _ := c.Cookie(name)
	out := gin.H{
		"scope": karaoke.SessionScope(token), "prompt_scope": karaoke.MusicPromptScope(user.ID),
		"generation": p.Generation, "revision": p.Revision, "position": nil, "unavailable": false,
	}
	if p.Revision != 0 && p.State != "completed" {
		out["unavailable"] = true
		if p.ResourceID != "" {
			current, err := a.public.media.MusicPositionPath(ctx, p.ResourceID, p.Version)
			if err != nil && !errors.Is(err, store.ErrProgressUnavailable) {
				positionError(c, err)
				return
			}
			if err == nil && current == p.Path {
				out["unavailable"] = false
				out["position"] = gin.H{
					"resource_id": p.ResourceID, "content_version": p.Version,
					"path": path.Dir(current), "title": strings.TrimSuffix(path.Base(current), path.Ext(current)),
					"track_number": p.TrackNumber, "position_ms": p.PositionMS, "duration_ms": p.DurationMS, "state": p.State,
				}
			}
		}
	}
	c.JSON(200, out)
}

func (a *KaraokeAccounts) saveListeningPosition(c *gin.Context) {
	user, ok := a.current(c, true, false)
	if !ok {
		return
	}
	var body struct {
		Scope      string `json:"scope"`
		Writer     string `json:"writer"`
		Generation *int64 `json:"generation"`
		Sequence   int64  `json:"sequence"`
		ResourceID string `json:"resource_id"`
		Version    string `json:"content_version"`
		PositionMS *int64 `json:"position_ms"`
		DurationMS int64  `json:"duration_ms"`
		State      string `json:"state"`
	}
	if c.Request.URL.RawQuery != "" || !smallStrictJSON(c, &body) || body.Scope == "" || body.PositionMS == nil ||
		body.Generation == nil || !progressWriter.MatchString(body.Writer) {
		positionError(c, store.ErrProgressInvalid)
		return
	}
	name, _ := a.cookieNames()
	token, _ := c.Cookie(name)
	if body.Scope != karaoke.SessionScope(token) {
		positionError(c, store.ErrProgressConflict)
		return
	}
	ctx := c.Request.Context()
	current, err := a.public.media.MusicPositionPath(ctx, body.ResourceID, body.Version)
	if err != nil {
		positionError(c, err)
		return
	}
	session := karaoke.Session{Token: token, CSRF: c.GetHeader("X-Karaoke-CSRF")}
	p, err := a.service.SaveMusicProgress(ctx, *user, session, store.MusicProgress{
		Writer: body.Writer, Generation: *body.Generation, Sequence: body.Sequence,
		ResourceID: body.ResourceID, Version: body.Version, Path: current,
		PositionMS: *body.PositionMS, DurationMS: body.DurationMS, State: body.State,
	})
	if err != nil {
		positionError(c, err)
		return
	}
	c.JSON(200, gin.H{"scope": body.Scope, "generation": p.Generation, "revision": p.Revision, "sequence": p.Sequence, "updated_ms": p.UpdatedMS})
}
