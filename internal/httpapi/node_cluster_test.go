package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/frontiercloud/internal/observation"
	"github.com/wongyiuming/frontiercloud/internal/security"
	"github.com/wongyiuming/frontiercloud/internal/stun"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/frontiercloud/internal/config"
	"github.com/wongyiuming/frontiercloud/internal/deployment"
	"github.com/wongyiuming/frontiercloud/internal/media"
	"github.com/wongyiuming/frontiercloud/internal/network"
	"github.com/wongyiuming/frontiercloud/internal/node"
	"github.com/wongyiuming/frontiercloud/internal/protocol"
	"github.com/wongyiuming/frontiercloud/internal/recording"
	"github.com/wongyiuming/frontiercloud/internal/store"
	storeSQLite "github.com/wongyiuming/frontiercloud/internal/store/sqlite"
)

// HTTP routing, raw body HMAC and UseNumber decoding are real. The node
// transport socket/private CA/hostname checks have separate real TLS tests.
type clusterHTTP struct {
	routers          map[string]*gin.Engine
	mediaReadHook    func(string)
	controlHook      func(string, http.Header, []byte)
	dropControlReply func(string) bool
	observePolicy    func([]byte)
}

func (t *clusterHTTP) MediaReadRange(ctx context.Context, origin, objectID, resourceID, owner, token string, size, start, end int64) ([]byte, error) {
	router := t.routers[origin]
	if router == nil {
		return nil, errors.New("offline")
	}
	r := httptest.NewRequest("GET", origin+"/internal/v1/media/"+objectID, nil).WithContext(ctx)
	r.Header.Set("X-Media-Capability", token)
	r.Header.Set("Accept-Encoding", "identity")
	r.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	if t.mediaReadHook != nil {
		t.mediaReadHook(r.Header.Get("Range"))
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 206 || w.Header().Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", start, end, size) || w.Header().Get("X-Media-Object-ID") != objectID || w.Header().Get("X-Media-Resource-ID") != resourceID || w.Header().Get("X-Media-Owner-ID") != owner || int64(w.Body.Len()) != end-start+1 {
		return nil, errors.New("metadata range mismatch")
	}
	return w.Body.Bytes(), nil
}

func (t *clusterHTTP) MediaRead(ctx context.Context, origin, objectID, resourceID, owner, token string, size int64) (io.ReadCloser, error) {
	router := t.routers[origin]
	if router == nil {
		return nil, errors.New("offline")
	}
	r := httptest.NewRequest("GET", origin+"/internal/v1/media/"+objectID, nil).WithContext(ctx)
	r.Header.Set("X-Media-Capability", token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("X-Media-Object-ID") != objectID || w.Header().Get("X-Media-Resource-ID") != resourceID || w.Header().Get("X-Media-Owner-ID") != owner || int64(w.Body.Len()) != size {
		return nil, errors.New("media placement mismatch")
	}
	return io.NopCloser(bytes.NewReader(w.Body.Bytes())), nil
}

func (t *clusterHTTP) RecordingUpload(ctx context.Context, origin, id, token, ct string, reader io.Reader, size int64) (map[string]any, error) {
	router := t.routers[origin]
	if router == nil {
		return nil, errors.New("offline")
	}
	r := httptest.NewRequest("PUT", origin+"/internal/v1/recordings/"+id, reader).WithContext(ctx)
	r.Header.Set("X-Recording-Capability", token)
	r.Header.Set("Content-Type", ct)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 200 {
		return nil, fmt.Errorf("recording HTTP %d: %s", w.Code, w.Body.String())
	}
	var result map[string]any
	e := controlJSON(w.Body.Bytes(), &result)
	return result, e
}

func (t *clusterHTTP) StorageUpload(ctx context.Context, origin, id, token string, reader io.Reader, size int64) (map[string]any, error) {
	router := t.routers[origin]
	if router == nil {
		return nil, errors.New("offline")
	}
	r := httptest.NewRequest("PUT", origin+"/internal/v1/storage/"+id, reader).WithContext(ctx)
	r.Header.Set("X-Storage-Capability", token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 200 {
		return nil, fmt.Errorf("storage HTTP %d", w.Code)
	}
	var result map[string]any
	err := controlJSON(w.Body.Bytes(), &result)
	return result, err
}

func (t *clusterHTTP) Identity(ctx context.Context, origin, id, key, role string) (node.Peer, error) {
	router := t.routers[origin]
	if router == nil {
		return node.Peer{}, errors.New("offline")
	}
	w := request(router, "GET", origin+"/internal/v1/identity?challenge="+strings.Repeat("a", 32), "")
	var signed node.Envelope
	if w.Code != 200 || controlJSON(w.Body.Bytes(), &signed) != nil {
		return node.Peer{}, errors.New("identity unavailable")
	}
	text := func(k string) string { v, _ := signed.Payload[k].(string); return v }
	public := text("public_key")
	if protocol.Verify(public, signed.Payload, signed.Signature) != nil || signed.Payload["challenge"] != strings.Repeat("a", 32) || id != "" && text("node_id") != id || key != "" && public != key || role != "" && text("role") != role {
		return node.Peer{}, errors.New("identity mismatch")
	}
	return node.Peer{ID: text("node_id"), Endpoint: origin, PublicKey: public, Role: text("role"), AppVersion: text("app_version")}, nil
}
func (t *clusterHTTP) Request(ctx context.Context, origin, route, method string, value any, relationship, credential string) (map[string]any, error) {
	router := t.routers[origin]
	if router == nil {
		return nil, errors.New("offline")
	}
	var raw []byte
	var err error
	if value != nil {
		raw, err = protocol.Canonical(value)
		if err != nil {
			return nil, err
		}
	}
	r := httptest.NewRequest(method, origin+route, bytes.NewReader(raw)).WithContext(ctx)
	r.Header.Set("Content-Type", "application/json")
	if relationship != "" {
		headers, err := protocol.AuthHeaders(credential, relationship, method, route, raw, time.Now().Unix())
		if err != nil {
			return nil, err
		}
		for k, v := range headers {
			r.Header.Set(k, v)
		}
	}
	if t.controlHook != nil {
		t.controlHook(route, r.Header.Clone(), append([]byte(nil), raw...))
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 200 {
		if w.Code == http.StatusConflict {
			return nil, node.ErrRemoteConflict
		}
		if w.Code == http.StatusNotFound && strings.HasPrefix(route, "/internal/v1/storage/") && strings.HasSuffix(route, "/stat") {
			return nil, node.ErrRemoteNotFound
		}
		return nil, fmt.Errorf("control status %d: %s", w.Code, w.Body.String())
	}
	if t.observePolicy != nil && route == node.HostPolicyPath {
		t.observePolicy(w.Body.Bytes())
	}
	if t.dropControlReply != nil && t.dropControlReply(route) {
		return nil, errors.New("fixture lost control reply")
	}
	var result map[string]any
	err = controlJSON(w.Body.Bytes(), &result)
	return result, err
}

func clusterFixture(t *testing.T, origin string, transport *clusterHTTP, empty bool, withRecordings ...bool) (*gin.Engine, *storeSQLite.Store, string, *Public, *node.Service) {
	return clusterFixtureRoots(t, origin, transport, empty, withRecordings, nil)
}

func clusterFixtureRoots(t *testing.T, origin string, transport *clusterHTTP, empty bool, withRecordings []bool, nativeDirectories map[string]string) (*gin.Engine, *storeSQLite.Store, string, *Public, *node.Service) {
	t.Helper()
	router, db, dir, public := publicFixtureWithUser(t, false, !empty)
	if empty {
		for _, name := range []string{"music/artist/song.mp3", "music/nested/album/音乐.mp3", "vido/director/video.mp4"} {
			if err := os.Remove(filepath.Join(dir, "media", name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "recordings"), 0700); err != nil {
		t.Fatal(err)
	}
	recordingDirectory := filepath.Join(dir, "recordings")
	if nativeDirectories["recordings"] != "" {
		recordingDirectory = nativeDirectories["recordings"]
	}
	recordingRoot, err := os.OpenRoot(recordingDirectory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { recordingRoot.Close() })
	public.settings.SecretsDirectory = filepath.Join(dir, "secrets")
	identity, err := node.Initialize(context.Background(), db.Nodes(), public.settings.SecretsDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if nativeDirectories["media"] != "" {
		mountedDirectory := nativeDirectories["media"]
		for _, category := range []string{"music", "vido", "lyrics"} {
			if err := os.Mkdir(filepath.Join(mountedDirectory, category), 0700); err != nil {
				t.Fatal(err)
			}
		}
		mounted, err := media.New(mountedDirectory, db.Media(), identity)
		if err != nil {
			t.Fatal(err)
		}
		public.media = mounted
		t.Cleanup(func() { mounted.Close() })
	}
	service := node.NewService(db.Nodes(), identity, transport)
	if err := service.ConfigurePublicOrigin(origin); err != nil {
		t.Fatal(err)
	}
	if nativeDirectories["retirement-provenance"] == "true" {
		public.settings.DatabaseType = config.DatabaseSQLite
		public.settings.SQLitePath, err = db.Pool().(store.RetirementNativeRepository).RetirementDatabasePath(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if err = deployment.Bind(context.Background(), public.settings, func(ctx context.Context) error {
			return service.ValidateRetainedIdentity(ctx, public.settings.SecretsDirectory)
		}); err != nil {
			t.Fatal(err)
		}
		if err = identity.RecordNativeRuntime(context.Background(), dir); err != nil {
			t.Fatal(err)
		}
		release, err := public.media.ControlLease(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
	service.ConfigureVolumes(db.Pool(), public.media, recordingRoot)
	public.media.ConfigureCluster(db.Nodes(), db.Pool(), service)
	resolver, _ := network.New(nil)
	public.settings.TLSEnabled = true
	public.ConfigureNetwork(service)
	public.RegisterDeliveryAdmission(router, &memoryGrants{})
	closeAdmission, err := RegisterNodeRetirementBarrier(router, public.settings, service)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeAdmission() })
	RegisterNodeIdentity(router, public.settings, resolver, service)
	RegisterNodeControl(router, public.settings, resolver, service, nil, nil, nil)
	RegisterNodeMedia(router, public.settings, resolver, service, public.media)
	RegisterNodeStorage(router, public.settings, resolver, service, public.media)
	var privateRecordings *recording.Storage
	if len(withRecordings) > 0 && withRecordings[0] {
		privateRecordings, err = recording.New(recordingRoot, db.Recordings(), db.Nodes())
		if err != nil {
			t.Fatal(err)
		}
		RegisterNodeRecordings(router, public.settings, resolver, service, privateRecordings)
		closeRetirement, e := RegisterNodeRetirementPeer(router, public.settings, resolver, service, db.Pool(), public.media, privateRecordings)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { closeRetirement() })
	}
	closeInventory, err := RegisterNodePhysicalInventory(router, public.settings, resolver, service, db.Pool().(store.PhysicalInventoryRepository), public.media.InventoryRoot(), recordingRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeInventory() })
	transport.routers[origin] = router
	return router, db, dir, public, service
}

func TestClusterHTTPPairCatalogDirectRelayCapabilitiesAndGlobalStats(t *testing.T) {
	ctx := context.Background()
	transport := &clusterHTTP{routers: map[string]*gin.Engine{}}
	masterRouter, masterDB, _, masterPublic, master := clusterFixture(t, "https://master.test", transport, false)
	followerRouter, followerDB, _, followerPublic, follower := clusterFixture(t, "https://follower.test", transport, true)
	for _, v := range []struct {
		service      *node.Service
		role, origin string
		allocation   int64
	}{{master, "Master", "https://master.test", 10 * store.GiB}, {follower, "Follower", "https://follower.test", 0}} {
		if _, err := v.service.Promote(ctx, v.role, v.origin, v.allocation, store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
	}
	pair, err := follower.CreatePair(ctx, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	relationID, err := master.ImportPair(ctx, pair, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = master.ImportPair(ctx, pair, store.NodeAudit{}); err == nil {
		t.Fatal("pair package reused")
	}
	relation, err := masterDB.Nodes().Relationship(ctx, relationID)
	if err != nil {
		t.Fatal(err)
	}
	if relation.Status != "offline" {
		t.Fatal("inbound pairing incorrectly established reachability")
	}
	cfg := store.ResourceConfiguration{}
	cfg.Storage.Enabled = true
	cfg.Storage.Allocation = 5 * store.GiB
	if err = masterDB.Pool().ConfigureMember(ctx, relation.PeerID, cfg, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if err = masterDB.Nodes().SetRelationshipMode(ctx, relationID, "Direct", false, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	relation, _ = masterDB.Nodes().Relationship(ctx, relationID)
	if err = master.Tick(ctx, relation); err != nil {
		t.Fatal(err)
	}
	path := "music/远端专辑/曲目.mp3"
	upload, err := masterDB.Pool().ReserveUpload(ctx, path, "direct", 10, 20*store.GiB, store.AdminAudit{})
	if err != nil {
		t.Fatal(err)
	}
	storageToken, err := master.StorageCapability(ctx, upload, "upload")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r := httptest.NewRequest("PUT", "https://follower.test/internal/v1/storage/"+upload.MediaID, strings.NewReader("ID33456789"))
		r.Header.Set("X-Storage-Capability", storageToken)
		r.Header.Set("Origin", "https://master.test")
		w := httptest.NewRecorder()
		followerRouter.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal("durable Follower upload", w.Code, w.Body.String())
		}
	}
	stat, err := master.Call(ctx, relation, "/internal/v1/storage/"+upload.MediaID+"/stat", map[string]any{"path": path})
	if err != nil {
		t.Fatal(err)
	}
	etag, _ := stat["etag"].(string)
	if _, err = masterDB.Pool().FinalizeUpload(ctx, upload.ID, upload.MediaID, 10, etag, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	catalogTarget := "/api/v1/media/catalog/media?" + url.Values{"media_type": {"music"}, "path": {"music/远端专辑"}, "playback_session_id": {"test"}}.Encode()
	w := request(masterRouter, "GET", catalogTarget, "")
	var catalog struct{ Entries []media.Track }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &catalog) != nil || len(catalog.Entries) != 1 || catalog.Entries[0].MediaID != upload.MediaID || catalog.Entries[0].ResourceID != upload.MediaID || catalog.Entries[0].KaraokeID == "" {
		t.Fatal("global virtual catalog", w.Code, w.Body.String())
	}
	w = request(masterRouter, "GET", "/api/v1/media/catalog/categories?media_type=music", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "远端专辑") {
		t.Fatal("virtual categories", w.Body.String())
	}
	w = request(masterRouter, "GET", "/api/v1/media/music/category?"+url.Values{"path": {"music/远端专辑"}}.Encode(), "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "{{") {
		t.Fatal("virtual player", w.Code, w.Body.String())
	}
	target := catalog.Entries[0].URL
	w = request(masterRouter, "GET", target, "")
	if w.Code != 307 || w.Header().Get("X-Media-Resource-ID") != upload.MediaID || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("Direct delivery", w.Code, w.Body.String())
	}
	location := w.Header().Get("Location")
	parsed, _ := url.Parse(location)
	token := parsed.Query().Get("token")
	storageRouter := gin.New()
	storageRouter.Use(func(c *gin.Context) { c.Header("X-Audit-Trace-ID", "request-middleware-trace"); c.Next() })
	storageSettings := followerPublic.settings
	storageSettings.DeploymentMode = config.DeploymentStorage
	storageResolver, _ := network.New(nil)
	RegisterNodeMedia(storageRouter, storageSettings, storageResolver, follower, followerPublic.media)
	if copied := request(storageRouter, "GET", location, ""); copied.Code != 401 || copied.Header().Get("X-Accel-Redirect") != "" {
		t.Fatal("copied final location was readable", copied.Code)
	}
	browser := httptest.NewRequest("GET", location, nil)
	browser.Header.Set(holderHeader, testHolder)
	publicRead := httptest.NewRecorder()
	storageRouter.ServeHTTP(publicRead, browser)
	if publicRead.Code != 200 || publicRead.Body.String() != "ID33456789" {
		t.Fatal("storage public read failed", publicRead.Code)
	}
	// This ten-byte fixture has no MP3 frames. A valid public playback
	// request receives an empty seek result, never the file or its identity.
	seek := httptest.NewRequest("GET", location, nil)
	seek.Header.Set("Accept", seekAccept)
	for _, want := range []int{http.StatusUnauthorized, http.StatusNoContent} {
		out := httptest.NewRecorder()
		storageRouter.ServeHTTP(out, seek)
		if out.Code != want || out.Header().Get("X-Media-Object-ID") != "" || out.Header().Get("X-Media-Read-Ahead") != "" {
			t.Fatal("storage seek authorization", out.Code, want)
		}
		seek.Header.Set(holderHeader, testHolder)
	}
	for _, header := range []string{"X-Media-Resource-ID", "X-Media-Owner-ID", "X-Media-Object-ID", "X-Media-Parent-Request-ID", "X-Audit-Trace-ID"} {
		if publicRead.Header().Get(header) != "" {
			t.Fatal("storage public identity header leaked", header)
		}
	}
	serverRequest := httptest.NewRequest("GET", "https://follower.test"+parsed.Path, nil)
	serverRequest.Header.Set("X-Media-Capability", token)
	forged := httptest.NewRecorder()
	storageRouter.ServeHTTP(forged, serverRequest)
	if forged.Code != 401 {
		t.Fatal("browser ticket became a service ticket", forged.Code)
	}
	serviceToken, err := master.MediaCapability(ctx, relationID, upload.MemberID, upload.MediaID, upload.MediaID, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	serverRequest.Header.Set("X-Media-Capability", serviceToken)
	serverRequest.Header.Set("Accept", seekAccept)
	serverRead := httptest.NewRecorder()
	storageRouter.ServeHTTP(serverRead, serverRequest)
	if serverRead.Code != 200 || serverRead.Header().Get("X-Media-Resource-ID") != upload.MediaID || serverRead.Header().Get("X-Media-Object-ID") != upload.MediaID || serverRead.Header().Get("X-Media-Owner-ID") != upload.MemberID {
		t.Fatal("server download placement proof lost", serverRead.Code)
	}
	for _, v := range []struct {
		method, origin, rangeValue string
		want                       int
	}{{"GET", "https://master.test", "bytes=2-5", 206}, {"HEAD", "https://master.test", "", 200}, {"OPTIONS", "https://master.test", "", 200}, {"GET", "https://evil.test", "", 403}} {
		dest := location
		if v.method == "HEAD" {
			dest = request(masterRouter, "HEAD", target, "").Header().Get("Location")
			if dest == "" {
				t.Fatal("missing HEAD grant")
			}
		}
		r := httptest.NewRequest(v.method, dest, nil)
		if v.method != "OPTIONS" {
			r.Header.Set(holderHeader, testHolder)
		}
		r.Header.Set("Origin", v.origin)
		if v.rangeValue != "" {
			r.Header.Set("Range", v.rangeValue)
		}
		out := httptest.NewRecorder()
		followerRouter.ServeHTTP(out, r)
		if out.Code != v.want {
			t.Fatalf("owned media %+v: %d %s", v, out.Code, out.Body.String())
		}
		if v.want == 206 && !strings.Contains(out.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("approved public range lost playback cache policy", out.Header().Get("Cache-Control"))
		}
		if v.want == 206 && out.Body.String() != "3345" {
			t.Fatal("incorrect Range")
		}
		if v.want == 200 && v.method != "GET" && out.Body.Len() != 0 {
			t.Fatal("HEAD/OPTIONS streamed body")
		}
	}
	r := httptest.NewRequest("GET", location, nil)
	r.Header.Set("X-Media-Capability", token+"x")
	out := httptest.NewRecorder()
	followerRouter.ServeHTTP(out, r)
	if out.Code != 401 {
		t.Fatal("conflicting capability", out.Code)
	}
	w = request(followerRouter, "GET", "http://follower.test"+parsed.RequestURI(), "")
	if w.Code != 403 {
		t.Fatal("plaintext capability accepted")
	}
	w = request(followerRouter, "GET", "/api/v1/media/stream?"+url.Values{"file_path": {path}}.Encode(), "")
	if w.Code != 403 {
		t.Fatal("Follower public catalog leaked placement", w.Code)
	}
	for range 2 {
		body, _ := json.Marshal(map[string]any{"media_path": path, "resource_id": upload.MediaID, "playback_session_id": "20512c3b-5340-4185-b76d-20402279482a", "played_seconds": 30, "duration": 100})
		w = request(masterRouter, "POST", "https://master.test/api/v1/media/playback", string(body))
		if w.Code != 200 {
			t.Fatal("global playback", w.Code, w.Body.String())
		}
	}
	stats, err := masterDB.Media().Stats(ctx, []string{upload.MediaID})
	if err != nil || stats[upload.MediaID].PlayScore != 1 {
		t.Fatal("global exact once", stats, err)
	}
	w = request(masterRouter, "GET", "/api/v1/media/lyrics/content?"+url.Values{"track": {path}, "resource_id": {upload.MediaID}}.Encode(), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "暂无歌词") {
		t.Fatal("global fallback lyric", w.Code, w.Body.String())
	}
	volume := masterPublic.media
	tree, err := volume.Tree(ctx, "music/远端专辑")
	if err != nil || len(tree.Items) != 1 || tree.Items[0].MediaID != upload.MediaID || tree.Items[0].MemberID != upload.MemberID || tree.Items[0].NodeHealth != "online" {
		t.Fatal("global Admin tree", tree, err)
	}
	searched, err := volume.Search(ctx, "qumu", "music")
	if err != nil || len(searched.Items) != 1 || searched.Items[0].MediaID != upload.MediaID {
		t.Fatal("global pinyin search", searched, err)
	}
	if err = volume.Hide(ctx, []string{"music/远端专辑"}, true, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	w = request(masterRouter, "GET", catalogTarget, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"entries":[]`) {
		t.Fatal("remote inherited hide", w.Body.String())
	}
	if err = volume.Hide(ctx, []string{"music/远端专辑"}, false, store.AdminAudit{}); err != nil {
		t.Fatal(err)
	}
	if _, err = volume.Preference(ctx, path, 42, false, store.AdminAudit{}); err != nil {
		t.Fatal("remote media priority", err)
	}
	if _, err = volume.Preference(ctx, "music/远端专辑", 30, true, store.AdminAudit{}); err != nil {
		t.Fatal("remote directory priority", err)
	}
	// The same Master-owned reorder works for both delivery transports. It
	// never asks a Follower to store business preferences or move media bytes.
	for _, mode := range []string{"Direct", "Relay"} {
		if err = masterDB.Nodes().SetRelationshipMode(ctx, relationID, mode, false, store.NodeAudit{}); err != nil {
			t.Fatal(err)
		}
		order, e := volume.PriorityOrder(ctx, "music", "directory")
		if e != nil {
			t.Fatal(e)
		}
		others := []string{}
		for _, item := range order.Items {
			if item.Path != "music/远端专辑" {
				others = append(others, item.Path)
			}
		}
		if len(others) < 2 {
			t.Fatal("missing sibling fixture", order)
		}
		_, e = volume.MovePriority(ctx, "music", "directory", store.PriorityMove{Revision: order.Revision, Path: "music/远端专辑", After: others[0], Before: others[1]}, store.AdminAudit{Action: "priority_reorder"})
		if e != nil {
			t.Fatal(mode, e)
		}
		remote, e := volume.PriorityOrder(ctx, "music/远端专辑", "media")
		if e != nil || len(remote.Items) != 1 || remote.Items[0].ID != upload.MediaID || remote.Items[0].Preference != 42 {
			t.Fatal("placement or media preference changed", remote, e)
		}
		if _, e = volume.Preference(ctx, "music/远端专辑", 30, true, store.AdminAudit{}); e != nil {
			t.Fatal(e)
		}
	}
	if err = masterDB.Nodes().SetRelationshipMode(ctx, relationID, "Direct", false, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	priorities, err := volume.Priorities(ctx, "music/远端专辑", "", "audio", 1, 100)
	if err != nil || len(priorities.Items) != 1 || priorities.Items[0].MediaID != upload.MediaID || priorities.Items[0].Preference != 42 {
		t.Fatal("global priority catalog", priorities, err)
	}
	stage, err := volume.Stage(ctx, strings.NewReader("[00:01]远端歌词\n"), 1024)
	if err != nil {
		t.Fatal(err)
	}
	lyricPath, err := volume.Publish(ctx, stage, "曲目.lrc", "", "", true, 240, store.AdminAudit{})
	stage.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = volume.ReplaceLyrics(ctx, "track", path, []string{lyricPath}, store.AdminAudit{}); err != nil {
		t.Fatal("remote lyric binding", err)
	}
	lyricCatalog, err := volume.LyricCatalog(ctx, "music/远端专辑", "lyrics", "", "")
	if err != nil || len(lyricCatalog.Tracks) != 1 || lyricCatalog.Tracks[0].MediaID != upload.MediaID || lyricCatalog.Tracks[0].LyricPath == nil || *lyricCatalog.Tracks[0].LyricPath != lyricPath {
		t.Fatal("global lyric catalog", lyricCatalog, err)
	}
	entries, err := volume.LyricsResource(ctx, path, upload.MediaID)
	if err != nil || len(entries) != 1 || entries[0].Text != "远端歌词" {
		t.Fatal("remote explicit lyric", entries, err)
	}
	auto, err := volume.AutoLyrics(ctx, store.AdminAudit{})
	if err != nil || auto.Preserved != 1 {
		t.Fatal("global auto lyrics replaced explicit link", auto, err)
	}
	var localCount int
	if err = masterDB.Database().QueryRow("SELECT COUNT(*) FROM media_objects WHERE media_id=?", upload.MediaID).Scan(&localCount); err != nil || localCount != 0 {
		t.Fatal("remote track manufactured local identity", localCount, err)
	}
	if err = masterDB.Nodes().SetRelationshipMode(ctx, relationID, "Relay", false, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	w = request(masterRouter, "GET", target, "")
	if w.Code != 503 {
		t.Fatal("Relay enabled without Nginx")
	}
	masterPublic.settings.NginxMedia = true
	w = request(masterRouter, "GET", target, "")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("X-Accel-Redirect"), "/_relay_media/follower.test/443/"+upload.MediaID+"/") || w.Body.Len() != 0 {
		t.Fatal("Relay Nginx delegation", w.Code, w.Header(), w.Body.String())
	}
	relay := httptest.NewRequest("GET", "https://follower.test"+parsed.Path, nil)
	relay.Header.Set("Accept", seekAccept)
	relay.Header.Set("X-Media-Capability", strings.TrimPrefix(w.Header().Get("X-Accel-Redirect"), "/_relay_media/follower.test/443/"+upload.MediaID+"/"))
	relayRead := httptest.NewRecorder()
	storageRouter.ServeHTTP(relayRead, relay)
	if relayRead.Code != http.StatusNoContent {
		t.Fatal("storage relay seek", relayRead.Code)
	}
	if _, err = masterDB.Database().Exec("UPDATE node_relationships SET last_heartbeat=? WHERE relationship_id=?", time.Now().Unix()-120, relationID); err != nil {
		t.Fatal(err)
	}
	w = request(masterRouter, "GET", target, "")
	if w.Code != 503 || w.Header().Get("Retry-After") != "30" {
		t.Fatal("stale peer served", w.Code, w.Body.String())
	}
	// Revocation blocks already-issued capabilities, independently of expiry.
	if _, err = followerDB.Database().Exec("UPDATE node_relationships SET state='revoked' WHERE relationship_id=?", relationID); err != nil {
		t.Fatal(err)
	}
	w = request(followerRouter, "GET", location, "")
	if w.Code != 401 {
		t.Fatal("revoked capability accepted", w.Code)
	}
}

func TestNodeControlBoundsHTTPSMalformedJSONAndAuthentication(t *testing.T) {
	transport := &clusterHTTP{routers: map[string]*gin.Engine{}}
	router, _, _, _, _ := clusterFixture(t, "https://node.test", transport, true)
	for _, tc := range []struct {
		route, body string
		want        int
	}{{"http://node.test/internal/v1/confirm", "{}", 403}, {"https://node.test/internal/v1/pair", strings.Repeat("x", node.MaxControlBytes+1), 413}, {"https://node.test/internal/v1/pair", "{} {}", 409}, {"https://node.test/internal/v1/heartbeat", "{}", 401}, {"https://node.test/internal/v1/confirm", "{}", 401}, {"https://node.test/internal/v1/revoke", "{}", 401}} {
		w := request(router, "POST", tc.route, tc.body)
		if w.Code != tc.want {
			t.Fatalf("%s => %d %s", tc.route, w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest(http.MethodGet, "https://node.test/internal/v1/identity?challenge="+strings.Repeat("a", 32), nil)
	r.Header.Add("X-Forwarded-Proto", "https")
	r.Header.Add("X-Forwarded-Proto", "https")
	r.TLS = nil
	r.RemoteAddr = "127.0.0.1:1"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("untrusted duplicate forwarded protocol")
	}
}

func TestObservationSignedFollowerReceipt(t *testing.T) {
	ctx := context.Background()
	wire := &clusterHTTP{routers: map[string]*gin.Engine{}}
	const origin = "https://master.test"
	_, db, _, public, master := clusterFixture(t, origin, wire, false)
	_, _, _, _, follower := clusterFixture(t, "https://storage.test", wire, true)
	if _, err := master.Promote(ctx, "Master", origin, 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if _, err := follower.Promote(ctx, "Follower", "https://storage.test", 0, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	pair, err := follower.CreatePair(ctx, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := master.ImportPair(ctx, pair, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	rel, err := db.Nodes().Relationship(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	observations := observation.New(db.Observations(), nil, 30)
	router := gin.New()
	resolver, _ := network.New(nil)
	RegisterNodeControl(router, public.settings, resolver, master, observations, nil, nil)
	wire.routers[origin] = router
	peer := netip.MustParseAddr("192.0.2.19")
	token, err := observations.BeginNodeProbe(peer, rel.PeerID)
	if err != nil {
		t.Fatal(err)
	}
	storageReceiver := gin.New()
	RegisterNodeControl(storageReceiver, public.settings, resolver, follower, nil, stun.NewProbes(), nil)
	wire.routers["https://storage.test"] = storageReceiver
	browserPwd := strings.Repeat("B", 24)
	if _, _, err := master.PrepareObservation(ctx, id, strings.Repeat("0", 32), token, "browser", browserPwd); err == nil {
		t.Fatal("unexpected target accepted")
	}
	user, password, err := master.PrepareObservation(ctx, id, rel.PeerID, token, "browser", browserPwd)
	if err != nil || len(user) < 4 || len(password) < 22 {
		t.Fatalf("paired ICE preparation failed: %v", err)
	}
	if _, _, err := master.PrepareObservation(ctx, id, rel.PeerID, token, "browser", browserPwd); err == nil {
		t.Fatal("active credential overwritten")
	}
	source := netip.MustParseAddrPort("[2001:db8::7]:41001")
	at := time.Now()
	if err := follower.ReportObservation(ctx, id, token, source, at); err != nil {
		t.Fatal(err)
	}
	if err := follower.ReportObservation(ctx, id, token, source, at); err == nil {
		t.Fatal("consumed probe accepted")
	}
	var count int
	err = db.Database().QueryRowContext(ctx, "SELECT COUNT(*) FROM webrtc_verified_observations WHERE client_ip=? AND udp_ip=? AND udp_port=? AND node_id=?", peer.String(), source.Addr().String(), source.Port(), rel.PeerID).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("recorded %d: %v", count, err)
	}
}
func TestObservationPublicPreparationAndCooldown(t *testing.T) {
	raw := os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("requires disposable Redis")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(opts)
	defer cache.Close()
	ctx := context.Background()
	wire := &clusterHTTP{routers: map[string]*gin.Engine{}}
	const origin = "https://master.test"
	const storageOrigin = "https://192.0.2.14"
	router, db, _, public, master := clusterFixture(t, origin, wire, false)

	_, _, _, _, follower := clusterFixture(t, storageOrigin, wire, true)
	if _, err := master.Promote(ctx, "Master", origin, 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	if _, err := follower.Promote(ctx, "Follower", storageOrigin, 0, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	follower.SetSTUNPort(3478)
	pair, err := follower.CreatePair(ctx, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := master.ImportPair(ctx, pair, store.NodeAudit{})
	if err != nil {
		t.Fatal(err)
	}
	rel, err := db.Nodes().Relationship(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err = master.Tick(ctx, rel); err != nil {
		t.Fatal(err)
	}
	resolver, _ := network.New(nil)
	receiver := gin.New()
	RegisterNodeControl(receiver, public.settings, resolver, follower, nil, stun.NewProbes(), nil)
	wire.routers[storageOrigin] = receiver
	local := &MasterProbe{URL: "stun:192.0.2.10:43878", Probes: stun.NewProbes()}
	RegisterObservations(router, &Admin{}, observation.New(db.Observations(), cache, 30), resolver, master, local)
	body := "{\"prepare\":{\"target\":\"stun:192.0.2.14:3478\",\"user\":\"browser\",\"password\":\"abcdefghijklmnopqrstuv\"}}"
	first := request(router, "POST", "/api/v1/media/network-observation", body)
	if first.Code != 200 {
		t.Fatalf("prepare returned %d %s", first.Code, first.Body.String())
	}
	var result map[string]string
	if json.Unmarshal(first.Body.Bytes(), &result) != nil || result["address"] != "192.0.2.14" || len(result["password"]) < 22 || len(result["user"]) < 4 {
		t.Fatal("invalid browser preparation result")
	}
	if repeat := request(router, "POST", "/api/v1/media/network-observation", body); repeat.Code != 429 {
		t.Fatalf("repeat returned %d", repeat.Code)
	}
	// The same browser can prepare the Master even while Storage is cooling down.
	masterBody := strings.Replace(body, "stun:192.0.2.14:3478", local.URL, 1)
	first = request(router, "POST", "/api/v1/media/network-observation", masterBody)
	if first.Code != 200 || json.Unmarshal(first.Body.Bytes(), &result) != nil || result["address"] != "192.0.2.10" {
		t.Fatalf("Master preparation failed: HTTP %d", first.Code)
	}
	if repeat := request(router, "POST", "/api/v1/media/network-observation", masterBody); repeat.Code != 429 {
		t.Fatalf("repeated Master preparation returned %d", repeat.Code)
	}
	wrongPort := strings.Replace(masterBody, ":43878", ":3478", 1)
	if wrong := request(router, "POST", "/api/v1/media/network-observation", wrongPort); wrong.Code != 409 {
		t.Fatalf("unconfigured Master endpoint returned %d", wrong.Code)
	}
}

func TestHostPolicyPairedRoundTrip(t *testing.T) {
	for _, releaseAction := range []string{"unban", "whitelist"} {
		t.Run(releaseAction, func(t *testing.T) {
			ctx := context.Background()
			wire := &clusterHTTP{routers: map[string]*gin.Engine{}}
			const origin = "https://master.test"
			const storageOrigin = "https://192.0.2.14"
			_, db, dir, public, master := clusterFixture(t, origin, wire, false)

			_, _, _, _, follower := clusterFixture(t, storageOrigin, wire, true)
			if _, err := master.Promote(ctx, "Master", origin, 10*store.GiB, store.NodeAudit{}); err != nil {
				t.Fatal(err)
			}
			if _, err := follower.Promote(ctx, "Follower", storageOrigin, 0, store.NodeAudit{}); err != nil {
				t.Fatal(err)
			}
			follower.SetSTUNPort(3478)
			pair, err := follower.CreatePair(ctx, store.NodeAudit{})
			if err != nil {
				t.Fatal(err)
			}
			id, err := master.ImportPair(ctx, pair, store.NodeAudit{})
			if err != nil {
				t.Fatal(err)
			}
			rel, err := db.Nodes().Relationship(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if err = master.Tick(ctx, rel); err != nil {
				t.Fatal(err)
			}
			resolver, _ := network.New(nil)
			policy, err := security.New(public.settings, db.Security())
			if err != nil {
				t.Fatal(err)
			}
			defer policy.Close()
			if err := policy.Publish(ctx, true); err != nil {
				t.Fatal(err)
			}
			receiver := gin.New()
			RegisterNodeControl(receiver, public.settings, resolver, master, nil, nil, policy)
			wire.routers[origin] = receiver
			want, generation, err := policy.PublishedHostPolicy(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got, remoteGeneration, err := follower.FetchHostPolicy(ctx, "")
			if err != nil || got != want || got == "" || remoteGeneration != generation {
				t.Fatalf("signed policy got %q generation %d, want %q generation %d: %v", got, remoteGeneration, want, generation, err)
			}
			const address = "198.51.100.19"
			if err := follower.ReportHostObservation(ctx, "udp", netip.MustParseAddr(address), 33001); err != nil {
				t.Fatal(err)
			}
			auditDB, err := sql.Open("sqlite", filepath.Join(dir, "data.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer auditDB.Close()
			var reportedBy, verification string
			var observedPort int
			if err := auditDB.QueryRowContext(ctx, "SELECT json_extract(detail,'$.node_id'),json_extract(detail,'$.verification'),json_extract(detail,'$.port') FROM ip_security_audit_log WHERE ip_address=? AND action='unverified_udp_probe'", address).Scan(&reportedBy, &verification, &observedPort); err != nil || reportedBy != rel.PeerID || verification != "unverified" || observedPort != 33001 {
				t.Fatalf("unexpected UDP audit: %s %s %d %v", reportedBy, verification, observedPort, err)
			}
			if _, _, err := policy.Policy(ctx, address, "permanent_ban", "test", store.AdminAudit{}); err != nil {
				t.Fatal(err)
			}
			blocked, blockGeneration, err := follower.FetchHostPolicy(ctx, got)
			if err != nil || blockGeneration <= generation || !strings.Contains(blocked, address+"\t0\n") {
				t.Fatalf("ban publication generation %d, snapshot %q: %v", blockGeneration, blocked, err)
			}
			// Exercise conditional and stale clients separately, within the
			// four-request burst budget of the normal policy endpoint.
			prior := blocked
			if releaseAction == "whitelist" {
				prior += "stale"
			}
			wire.observePolicy = func(body []byte) {
				same := bytes.Contains(body, []byte(`"unchanged_sha256"`))
				if same != (prior == blocked) || bytes.Contains(body, []byte(`"snapshot"`)) == same {
					t.Fatal("expected exactly one signed policy representation")
				}
			}
			restored, restoredGeneration, err := follower.FetchHostPolicy(ctx, prior)
			wire.observePolicy = nil
			if err != nil || restored != blocked || restoredGeneration != blockGeneration {
				t.Fatalf("conditional policy generation %d: %v", restoredGeneration, err)
			}
			if _, _, err := policy.Policy(ctx, address, releaseAction, "", store.AdminAudit{}); err != nil {
				t.Fatal(err)
			}
			released, releaseGeneration, err := follower.FetchHostPolicy(ctx, blocked)
			if err != nil || releaseGeneration <= blockGeneration || released != want {
				t.Fatalf("unban publication generation %d, snapshot %q: %v", releaseGeneration, released, err)
			}
			tcpIP := netip.MustParseAddr("198.51.100.27")
			// Older peers can still report a temporarily unavailable HTTPS listener.
			for range 2 {
				if err := follower.ReportHostObservation(ctx, "tcp", tcpIP, 443); err != nil {
					t.Fatal(err)
				}
			}
			for attempt := 1; attempt <= 2; attempt++ {
				if err := follower.ReportHostObservation(ctx, "tcp", tcpIP, 22); err != nil {
					t.Fatalf("report TCP observation %d: %v", attempt, err)
				}
				snapshot, _, err := policy.PublishedHostPolicy(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if blocked := strings.Contains(snapshot, tcpIP.String()+"\t"); blocked != (attempt == 2) {
					t.Fatalf("after %d TCP observations, blocked=%v", attempt, blocked)
				}
			}

		})
	}
}
