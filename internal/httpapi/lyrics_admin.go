package httpapi

import (
	"encoding/json"
	"strconv"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

func (a *Admin) lyricCatalog(c *gin.Context) {
	if !a.plainMediaAccess(c) {
		return
	}
	c.Header("Cache-Control", "private, no-store")
	track, lyric := c.DefaultQuery("track_path", "music"), c.DefaultQuery("lyric_path", "lyrics")
	tq, lq := c.Query("track_q"), c.Query("lyric_q")
	for name, value := range map[string]string{"track_path": track, "lyric_path": lyric, "track_q": tq, "lyric_q": lq} {
		maximum := 1024
		if name == "track_q" || name == "lyric_q" {
			maximum = 100
		}
		if utf8.RuneCountInString(value) > maximum {
			invalid(c, "query", name)
			return
		}
	}
	trackOffset, trackErr := strconv.Atoi(c.DefaultQuery("track_cursor", "0"))
	lyricOffset, lyricErr := strconv.Atoi(c.DefaultQuery("lyric_cursor", "0"))
	if trackErr != nil || lyricErr != nil || trackOffset < 0 || lyricOffset < 0 {
		invalid(c, "query", "cursor")
		return
	}
	result, err := a.public.media.LyricCatalogPage(c.Request.Context(), track, lyric, tq, lq, trackOffset, lyricOffset, c.Query("lyric_usage"))
	if err != nil {
		mediaAdminError(c, err)
		return
	}
	c.JSON(200, result)
}
func (a *Admin) lyricRelations(c *gin.Context) {
	if !a.plainMediaAccess(c) {
		return
	}
	var body struct {
		Kind     string   `json:"origin_kind"`
		Path     string   `json:"origin_path"`
		Linked   []string `json:"linked_paths"`
		Unlinked []string `json:"unlinked_paths"`
	}
	if !decodeAdmin(c, &body) {
		return
	}
	if body.Linked == nil || len(body.Linked)+len(body.Unlinked) > a.settings.AdminMaxBatchFiles {
		detail(c, 400, "关联目标无效")
		return
	}
	count, err := a.public.media.EditLyrics(c.Request.Context(), body.Kind, body.Path, body.Linked, body.Unlinked, a.mutationAudit(c, "lyric_relations", body.Linked))
	if err != nil {
		mediaAdminError(c, err)
		return
	}
	c.JSON(200, gin.H{"status": "ok", "relations": count})
}

func (a *Admin) lyricAuto(c *gin.Context) {
	if !a.plainMediaAccess(c) {
		return
	}
	var body struct {
		Manual     json.RawMessage `json:"manual"`
		TrackScope string          `json:"track_path"`
		LyricScope string          `json:"lyric_path"`
	}
	if !decodeAdmin(c, &body) {
		return
	}
	if string(body.Manual) != "true" {
		detail(c, 400, "一键歌词关联只能由管理员手动确认触发")
		return
	}
	audit := a.mutationAudit(c, "lyric_auto_relate", nil)
	result, err := a.public.media.AutoLyricsIn(c.Request.Context(), body.TrackScope, body.LyricScope, audit)
	if err != nil {
		mediaAdminError(c, err)
		return
	}
	c.JSON(200, gin.H{"status": "ok", "linked": result.Linked, "preserved": result.Preserved, "ambiguous": result.Ambiguous, "unmatched": result.Unmatched})
}
