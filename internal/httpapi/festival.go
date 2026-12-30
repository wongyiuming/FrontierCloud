package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	festivalStateFile   = ".festival-renderer.json"
	festivalCheckpoint  = ".festival-renderer.sha256"
	maxFestivalAsset    = 8 << 20
	maxFestivalRevision = 1<<53 - 1
	// Foreground off leases last at most 2.5 seconds from request start.
	// Publish preparation for longer, without holding the read lock.
	festivalPreparation = 3500 * time.Millisecond
)

var festivalTypes = map[string]string{
	"portal.js": "text/javascript", "worker.js": "text/javascript", "render.js": "text/javascript",
	"christmas.wasm": "application/wasm", "spring.wasm": "application/wasm",
	"ice.wasm": "application/wasm", "courtyard.wasm": "application/wasm",
	"christmas.webp": "image/webp", "spring.webp": "image/webp",
	"ice.webp": "image/webp", "courtyard.webp": "image/webp", "festival.css": "text/css",
}

type festivalManifest struct {
	Version int               `json:"version"`
	Files   map[string]string `json:"files"`
	Digest  string            `json:"-"`
}
type festivalChoice struct {
	Enabled   bool   `json:"enabled"`
	Revision  int64  `json:"revision"`
	UpdatedAt string `json:"updated_at"`
}
type festivalView struct {
	festivalChoice
	Trusted     bool   `json:"trusted"`
	Preparing   bool   `json:"preparing"`
	Effective   bool   `json:"effective"`
	AssetsReady bool   `json:"assets_ready"`
	Reason      string `json:"reason"`
}

func (v festivalView) state() gin.H {
	body := gin.H{"enabled": nil, "revision": nil, "trusted": v.Trusted, "preparing": v.Preparing, "assets_ready": v.AssetsReady}
	if v.Trusted {
		body["enabled"], body["revision"] = v.Enabled, v.Revision
	}
	return body
}

// The administrative response reports package eligibility, never observed
// device rendering. Unknown authority cannot be represented by false.
func (v festivalView) MarshalJSON() ([]byte, error) {
	body := v.state()
	body["effective"], body["updated_at"], body["reason"] = v.Effective, v.UpdatedAt, v.Reason
	return json.Marshal(body)
}

type festivalConfig struct {
	init      sync.Once
	gate      chan struct{}
	preparing bool
	last      *festivalChoice
	verified  map[string]os.FileInfo
	manifest  festivalManifest
	recheck   time.Time
}

// Incoming page and status requests must be able to abandon a blocked read
// without spawning a goroutine per waiter.
func (f *festivalConfig) lock(ctx context.Context) bool {
	f.init.Do(func() { f.gate = make(chan struct{}, 1) })
	select {
	case f.gate <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (f *festivalConfig) unlock() { <-f.gate }

func digestHex(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }

func (p *Public) festivalBytes(name string) ([]byte, error) {
	f, err := p.static.Open("festival/" + name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFestivalAsset+1))
	if err != nil || len(b) == 0 || len(b) > maxFestivalAsset {
		return nil, errors.New("unavailable festival asset")
	}
	return b, nil
}

// A verified package is immutable for the lifetime of its file identities.
// A replacement, truncation or modification invalidates the entire package.
func (p *Public) festivalPackage() (festivalManifest, bool) {
	f := &p.festival
	var zero festivalManifest
	if len(f.verified) > 0 {
		clean := true
		for name, prior := range f.verified {
			info, err := p.static.Stat("festival/" + name)
			if err != nil || !os.SameFile(info, prior) || info.Size() != prior.Size() || !info.ModTime().Equal(prior.ModTime()) || info.Mode() != prior.Mode() {
				clean = false
				break
			}
		}
		if clean && (f.manifest.Digest != "" || time.Now().Before(f.recheck)) {
			return f.manifest, f.manifest.Digest != ""
		}
		f.verified = nil
	}
	files := make(map[string]os.FileInfo)
	for name := range festivalTypes {
		files[name] = nil
	}
	files["manifest.json"] = nil
	for name := range files {
		info, err := p.static.Stat("festival/" + name)
		if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxFestivalAsset {
			return zero, false
		}
		files[name] = info
	}
	// Bound repeated hashing of a damaged bundle while allowing an atomic
	// replacement to take effect on the very next check.
	f.verified, f.manifest, f.recheck = files, zero, time.Now().Add(3*time.Second)
	raw, err := p.festivalBytes("manifest.json")
	var manifest festivalManifest
	if err != nil || json.Unmarshal(raw, &manifest) != nil || manifest.Version != 2 || len(manifest.Files) != len(festivalTypes) {
		return zero, false
	}
	manifest.Digest = digestHex(raw)
	for name := range festivalTypes {
		b, err := p.festivalBytes(name)
		if err != nil || digestHex(b) != manifest.Files[name] {
			return zero, false
		}
	}
	f.manifest = manifest
	return manifest, true
}

var errFestivalState = errors.New("invalid or inconsistent festival configuration")

func festivalRecord(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 1024 {
		return nil, errFestivalState
	}
	return os.ReadFile(path)
}

// The file writer has always produced canonical JSON. Require that format to
// reject omitted fields, duplicate keys, nulls and incompatible new schemas.
func parseFestivalChoice(b []byte) (festivalChoice, error) {
	var v festivalChoice
	if json.Unmarshal(b, &v) != nil || v.Revision < 0 || v.Revision > maxFestivalRevision {
		return festivalChoice{}, errFestivalState
	}
	canonical, _ := json.Marshal(v)
	if !bytes.Equal(bytes.TrimSpace(b), canonical) {
		return festivalChoice{}, errFestivalState
	}
	if v.Revision == 0 {
		if v != (festivalChoice{}) {
			return festivalChoice{}, errFestivalState
		}
	} else if at, err := time.Parse(time.RFC3339Nano, v.UpdatedAt); err != nil || at.IsZero() {
		return festivalChoice{}, errFestivalState
	}
	return v, nil
}

// Only consult the durable audit when opening the configuration for the
// first time. The previous writer logged the revision before a change.
func (p *Public) verifyFestivalHistory(ctx context.Context, v festivalChoice) error {
	summary, err := p.control.LastFestivalChange(ctx)
	if err != nil || summary == "" {
		return err
	}
	var before, after bool
	var revision, expected int64
	if n, err := fmt.Sscanf(summary, "enabled=%t->%t revision=%d expected=%d", &before, &after, &revision, &expected); err != nil || n != 4 || expected != revision {
		return errFestivalState
	}
	if before != after {
		revision++
	}
	if revision > v.Revision || revision == v.Revision && after != v.Enabled {
		return errFestivalState
	}
	return nil
}

// Call only while holding the gate on a verified Master. The checkpoint
// survives deletion of the settings file, including across process restarts.
// A partial two-file publication is unknown until a matched pair is restored.
func (p *Public) festivalChoice(ctx context.Context) (festivalChoice, error) {
	var zero festivalChoice
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	root := p.settings.DataRoot
	raw, err := festivalRecord(filepath.Join(root, festivalStateFile))
	checkpoint, chkErr := festivalRecord(filepath.Join(root, festivalCheckpoint))
	unmarked := errors.Is(chkErr, os.ErrNotExist)
	if chkErr != nil && !unmarked {
		return zero, chkErr
	}
	previous := p.festival.last
	if err != nil && !(errors.Is(err, os.ErrNotExist) && previous == nil && unmarked) {
		return zero, err
	}
	v := zero
	if raw != nil {
		if v, err = parseFestivalChoice(raw); err != nil {
			return zero, err
		}
	}
	if !unmarked && string(checkpoint) != digestHex(raw) {
		return zero, errFestivalState
	}
	if previous != nil {
		if unmarked || v.Revision < previous.Revision || v.Revision == previous.Revision && v != *previous {
			return zero, errFestivalState
		}
	} else {
		if err := p.verifyFestivalHistory(ctx, v); err != nil {
			return zero, err
		}
		if unmarked {
			// Adopt an existing file byte-for-byte, or persist the initial
			// disabled revision once. Never replace an existing choice.
			if raw == nil {
				err = storeFestivalChoice(root, zero)
			} else {
				err = writeFestivalRecord(root, festivalCheckpoint, []byte(digestHex(raw)))
			}
			if err != nil {
				return zero, err
			}
		}
	}
	p.festival.last = &v
	return v, nil
}

func (p *Public) festivalStatus(ctx context.Context, inspect bool) (festivalView, festivalManifest) {
	return p.readFestival(ctx, inspect, false)
}

func (p *Public) readFestival(ctx context.Context, inspect, page bool) (festivalView, festivalManifest) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if p.control == nil || ctx.Err() != nil {
		return festivalView{Reason: "无法确认主站配置"}, festivalManifest{}
	}
	id, err := p.control.IdentityState(ctx)
	if err != nil || id.Role != "Master" {
		return festivalView{Reason: "无法确认主站配置"}, festivalManifest{}
	}
	if !p.festival.lock(ctx) {
		return festivalView{Reason: "主站配置读取超时"}, festivalManifest{}
	}
	defer p.festival.unlock()
	if page {
		return p.festivalSelection(ctx), festivalManifest{}
	}
	return p.festivalView(ctx, inspect)
}

func (p *Public) festivalSelection(ctx context.Context) festivalView {
	choice, err := p.festivalChoice(ctx)
	if err != nil || ctx.Err() != nil {
		return festivalView{Reason: "配置读取失败，请检查主站数据卷"}
	}
	return festivalView{festivalChoice: choice, Trusted: true, Preparing: p.festival.preparing}
}

func (p *Public) festivalView(ctx context.Context, inspect bool) (festivalView, festivalManifest) {
	v := p.festivalSelection(ctx)
	if !v.Trusted {
		return v, festivalManifest{}
	}
	var manifest festivalManifest
	if inspect || v.Enabled {
		manifest, v.AssetsReady = p.festivalPackage()
	}
	switch {
	case ctx.Err() != nil:
		return festivalView{Reason: "主站配置读取超时"}, festivalManifest{}
	case !v.AssetsReady && (v.Enabled || inspect):
		v.Reason = "节日资源缺失或校验失败，请重新构建同版本资源"
	default:
		v.Effective = v.Enabled && v.AssetsReady
	}
	return v, manifest
}

func (p *Public) festivalAsset(c *gin.Context, name string) {
	noStore(c)
	file := strings.TrimPrefix(name, "festival/")
	kind, ok := festivalTypes[file]
	if file == "manifest.json" {
		kind, ok = "application/json", true
	}
	if !ok {
		c.Status(404)
		return
	}
	v, m := p.festivalStatus(c.Request.Context(), false)
	if !v.Effective {
		c.Status(404)
		return
	}
	hash := m.Files[file]
	if file == "manifest.json" {
		hash = m.Digest
	}
	if c.Request.URL.RawQuery != "v="+hash[:16] {
		c.Status(404)
		return
	}
	b, err := p.festivalBytes(file)
	if err != nil || digestHex(b) != hash {
		if p.festival.lock(c.Request.Context()) {
			p.festival.verified = nil
			p.festival.unlock()
		}
		c.Status(503)
		return
	}
	if file == "worker.js" {
		c.Header("Content-Security-Policy", "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'")
	}
	c.Writer.Header().Del("Pragma")
	c.Writer.Header().Del("Expires")
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Data(http.StatusOK, kind, b)
}

func storeFestivalChoice(root string, v festivalChoice) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := writeFestivalRecord(root, festivalStateFile, b); err != nil {
		return err
	}
	return writeFestivalRecord(root, festivalCheckpoint, []byte(digestHex(b)))
}

func writeFestivalRecord(root, name string, b []byte) error {
	f, err := os.CreateTemp(root, ".festival-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(root, name)); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	d, e := os.Open(root)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

func (a *Admin) registerFestivalAdmin(g *gin.RouterGroup) {
	g.GET("/festival-renderer", func(c *gin.Context) {
		noStore(c)
		v, _ := a.public.festivalStatus(c.Request.Context(), true)
		c.JSON(200, v)
	})
	g.POST("/festival-renderer", func(c *gin.Context) {
		noStore(c)
		var in struct {
			Enabled  *bool  `json:"enabled"`
			Revision *int64 `json:"revision"`
		}
		if !smallStrictJSON(c, &in) || in.Enabled == nil || in.Revision == nil || *in.Revision < 0 || *in.Revision > maxFestivalRevision {
			detail(c, 400, "请提供开关值和当前修订号")
			return
		}
		p := a.public
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second+festivalPreparation)
		defer cancel()
		if p.control == nil {
			detail(c, 403, "仅主站可更改设置")
			return
		}
		id, err := p.control.IdentityState(ctx)
		if err != nil || id.Role != "Master" {
			detail(c, 403, "仅主站可更改设置")
			return
		}
		if !p.festival.lock(ctx) {
			detail(c, 503, "主站配置读取超时")
			return
		}
		defer p.festival.unlock()
		old, readErr := p.festivalChoice(ctx)
		summary := fmt.Sprintf("enabled=%t->%t revision=%d expected=%d", old.Enabled, *in.Enabled, old.Revision, *in.Revision)
		audit := func(result string) error {
			auditCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer stop()
			return a.auth.Audit(auditCtx, session(c).Hash, "festival_renderer_change", summary, result, "", 1, a.info(c))
		}
		if err := audit("pending"); err != nil {
			internalError(c, err)
			return
		}
		reject := func(status int, msg string) {
			if err := audit("failed"); err != nil {
				internalError(c, err)
				return
			}
			detail(c, status, msg)
		}
		if readErr != nil {
			reject(503, "无法读取配置，请检查主站数据卷")
			return
		}
		if p.festival.preparing || old.Revision != *in.Revision {
			reject(409, "站点配置已变更，请刷新")
			return
		}
		if old.Enabled != *in.Enabled {
			if old.Revision == maxFestivalRevision {
				reject(409, "修订号已达上限，请联系运维")
				return
			}
			if *in.Enabled {
				pack, ok := p.festivalPackage()
				if !ok {
					reject(409, "请先构建并验证两个主题的完整资源")
					return
				}
				p.festival.preparing = true
				p.festival.unlock()
				select {
				case <-ctx.Done():
				case <-time.After(festivalPreparation):
				}
				currentID, identityErr := p.control.IdentityState(ctx)
				// Release the preparation flag even on disconnect.
				p.festival.lock(context.WithoutCancel(ctx))
				p.festival.preparing = false
				if identityErr != nil || currentID.Role != "Master" || currentID.ID != id.ID || ctx.Err() != nil {
					reject(503, "无法确认主站权限，请重新读取设置")
					return
				}
				actor := session(c)
				if _, err := a.auth.Authenticate(ctx, actor.Cookie, actor.CSRF, c.GetHeader("X-CSRF-Token"), c.Request.Method, "passive"); err != nil {
					if err := audit("failed"); err != nil {
						internalError(c, err)
						return
					}
					authError(c, err)
					return
				}
				current, err := p.festivalChoice(ctx)
				if err != nil || current != old {
					reject(409, "站点配置已变更，请刷新")
					return
				}
				if ready, ok := p.festivalPackage(); !ok || ready.Digest != pack.Digest {
					reject(409, "节日资源已变更，请重新验证")
					return
				}
			}
			next := festivalChoice{*in.Enabled, old.Revision + 1, time.Now().UTC().Format(time.RFC3339Nano)}
			if ctx.Err() != nil {
				reject(503, "请求超时，请重新读取设置")
				return
			}
			err = storeFestivalChoice(p.settings.DataRoot, next)
			current, readErr := p.festivalChoice(ctx)
			if readErr != nil || current != next || err != nil {
				reject(503, "保存结果未确认，请重新读取设置")
				return
			}
		}
		v, _ := p.festivalView(ctx, true)
		if err := audit("success"); err != nil {
			internalError(c, err)
			return
		}
		c.JSON(200, v)
	})
}
