package httpapi

import (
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

const festivalStateFile = ".festival-renderer.json"
const maxFestivalAsset = 8 << 20

var festivalTypes = map[string]string{
	"portal.js": "text/javascript", "worker.js": "text/javascript", "render.js": "text/javascript",
	"christmas.wasm": "application/wasm", "spring.wasm": "application/wasm",
	"christmas.webp": "image/webp", "spring.webp": "image/webp", "festival.css": "text/css",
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
	Effective   bool   `json:"effective"`
	AssetsReady bool   `json:"assets_ready"`
	Reason      string `json:"reason"`
}
type festivalConfig struct {
	mu       sync.Mutex
	verified map[string]os.FileInfo
	manifest festivalManifest
}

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
		if clean {
			return f.manifest, true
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
	raw, err := p.festivalBytes("manifest.json")
	var manifest festivalManifest
	if err != nil || json.Unmarshal(raw, &manifest) != nil || manifest.Version != 1 || len(manifest.Files) != len(festivalTypes) {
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
	f.verified = files
	return manifest, true
}

func (p *Public) festivalChoice() (festivalChoice, error) {
	var choice festivalChoice
	b, err := os.ReadFile(filepath.Join(p.settings.DataRoot, festivalStateFile))
	if errors.Is(err, os.ErrNotExist) {
		return choice, nil
	}
	if err != nil {
		return choice, err
	}
	var validated struct {
		Enabled   *bool     `json:"enabled"`
		Revision  int64     `json:"revision"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	if controlJSON(b, &validated) != nil || validated.Enabled == nil || validated.Revision < 1 || validated.UpdatedAt.IsZero() {
		return choice, errors.New("invalid festival configuration")
	}
	return festivalChoice{*validated.Enabled, validated.Revision, validated.UpdatedAt.UTC().Format(time.RFC3339Nano)}, nil
}

func (p *Public) festivalStatus(ctx context.Context, inspect bool) (festivalView, festivalManifest) {
	if p.control == nil {
		return festivalView{Reason: "无法确认主站配置"}, festivalManifest{}
	}
	id, err := p.control.IdentityState(ctx)
	if err != nil || id.Role != "Master" {
		return festivalView{Reason: "无法确认主站配置"}, festivalManifest{}
	}
	p.festival.mu.Lock()
	defer p.festival.mu.Unlock()
	return p.festivalView(inspect)
}
func (p *Public) festivalView(inspect bool) (festivalView, festivalManifest) {
	choice, err := p.festivalChoice()
	v := festivalView{festivalChoice: choice}
	var manifest festivalManifest
	if inspect || v.Enabled {
		manifest, v.AssetsReady = p.festivalPackage()
	}
	switch {
	case err != nil:
		v.Reason = "配置读取失败，请检查主站数据卷"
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
	if err = os.Rename(f.Name(), filepath.Join(root, festivalStateFile)); err != nil {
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
		v, _ := a.public.festivalStatus(c.Request.Context(), true)
		c.JSON(200, v)
	})
	g.POST("/festival-renderer", func(c *gin.Context) {
		var in struct {
			Enabled  *bool  `json:"enabled"`
			Revision *int64 `json:"revision"`
		}
		if !smallStrictJSON(c, &in) || in.Enabled == nil || in.Revision == nil || *in.Revision < 0 {
			detail(c, 400, "请提供开关值和当前修订号")
			return
		}
		p := a.public
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		id, err := p.control.IdentityState(ctx)
		if err != nil || id.Role != "Master" {
			detail(c, 403, "仅主站可更改设置")
			return
		}
		p.festival.mu.Lock()
		defer p.festival.mu.Unlock()
		old, readErr := p.festivalChoice()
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
		if old.Revision != *in.Revision {
			reject(409, "站点配置已变更，请刷新")
			return
		}
		if old.Enabled != *in.Enabled {
			if *in.Enabled {
				if _, ok := p.festivalPackage(); !ok {
					reject(409, "请先构建并验证两个主题的完整资源")
					return
				}
			}
			next := festivalChoice{*in.Enabled, old.Revision + 1, time.Now().UTC().Format(time.RFC3339Nano)}
			if ctx.Err() != nil {
				reject(503, "请求超时，请重新读取设置")
				return
			}
			err = storeFestivalChoice(p.settings.DataRoot, next)
			current, readErr := p.festivalChoice()
			if readErr != nil || current != next || err != nil {
				reject(503, "保存结果未确认，请重新读取设置")
				return
			}
		}
		v, _ := p.festivalView(true)
		if err := audit("success"); err != nil {
			internalError(c, err)
			return
		}
		c.JSON(200, v)
	})
}
