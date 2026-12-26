package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
)

func TestAdminSelectionRejectsEqualSizeReplacement(t *testing.T) {
	f := newAdminHTTP(t, "Master")
	const root = "/api/v1/media/admin"
	const raw = "ID3initial"
	const alt = "ID3changed"
	const name = "music/cat/暗湧.mp3"
	const canonical = "music/cat/暗涌.mp3"
	id, e := f.public.media.IdentityState(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	metadata, _ := json.Marshal(map[string]any{"path": name, "storage_member_id": id.ID, "size_bytes": len(raw), "sha256": plainUploadHash(raw)})
	w := f.call("POST", root+"/upload/session", string(metadata), true, true, true)
	var ticket media.UploadTicket
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ticket) != nil {
		t.Fatal("ticket", w.Code)
	}
	if ticket.Path != canonical {
		t.Fatal("unexpected path", ticket.Path)
	}
	w = f.call("PUT", ticket.URL, raw, true, true, true)
	if w.Code != 200 {
		t.Fatal("upload", w.Code)
	}
	sel, _ := json.Marshal(map[string]any{"paths": []string{canonical}})
	w = f.call("POST", root+"/download/plan", string(sel), true, true, true)
	var result struct{ Plan string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatal("plan", w.Code)
	}
	target := root + "/download/bytes?plan=" + result.Plan
	query := func() int {
		var n int
		e := f.db.Database().QueryRow("SELECT count(*) FROM admin_audit_log WHERE action='download' AND result='success'").Scan(&n)
		if e != nil {
			t.Fatal(e)
		}
		return n
	}
	before := query()
	w = f.call("HEAD", target, "", true, true, true)
	if w.Code != 200 || w.Body.Len() != 0 || query() != before {
		t.Fatal("head", w.Code, query()-before)
	}
	another := func() string {
		t.Helper()
		w := f.call("POST", root+"/download/plan", string(sel), true, true, true)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal("another plan", w.Code)
		}
		return root + "/download/bytes?plan=" + result.Plan
	}
	modified := w.Header().Get("Last-Modified")
	w = f.callWithHeaders("GET", another(), "", true, true, true, http.Header{"If-Modified-Since": {modified}})
	if w.Code != 304 || query() != before {
		t.Fatal("conditional metadata", w.Code, query()-before)
	}
	w = f.callWithHeaders("GET", another(), "", true, true, true, http.Header{"Range": {"bytes=2-5"}})
	if w.Code != 206 || w.Body.String() != raw[2:6] || query() != before+1 {
		t.Fatal("range response", w.Code, query()-before)
	}
	before++
	local := filepath.Join(f.public.settings.DataRoot, "media", filepath.FromSlash(canonical))
	info, e := os.Stat(local)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.public.settings.DataRoot, "media", filepath.FromSlash(canonical)), []byte(alt), 0600); e != nil {
		t.Fatal(e)
	}
	when := time.Now().Add(-time.Hour)
	if e = os.Chtimes(filepath.Join(f.public.settings.DataRoot, "media", filepath.FromSlash(canonical)), when, when); e != nil {
		t.Fatal(e)
	}
	w = f.call("GET", target, "", true, true, true)
	if w.Code != 409 || query() != before {
		t.Fatal("stale local plan", w.Code, query()-before)
	}

	// Repeat with the original timestamp so the snapshot matches. Only
	// digest verification during streaming can identify the wrong bytes.
	if e = os.WriteFile(local, []byte(raw), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(local, info.ModTime(), info.ModTime()); e != nil {
		t.Fatal(e)
	}
	w = f.call("POST", root+"/download/plan", string(sel), true, true, true)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatal("second plan", w.Code)
	}
	target = root + "/download/bytes?plan=" + result.Plan
	if e = os.WriteFile(local, []byte(alt), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(local, info.ModTime(), info.ModTime()); e != nil {
		t.Fatal(e)
	}
	w = f.call("GET", target, "", true, true, true)
	if w.Code < 400 || w.Body.String() == alt || query() != before {
		t.Fatal("replaced local bytes", w.Code, query()-before)
	}
	var failures int
	if err := f.db.Database().QueryRow("SELECT count(*) FROM admin_audit_log WHERE action='download' AND result='failed'").Scan(&failures); err != nil || failures != 1 {
		t.Fatal("failed transfer audit", failures, err)
	}

}

func TestAdminSelectionNamedDirectory(t *testing.T) {
	f := newAdminHTTP(t, "Master")
	const root = "/api/v1/media/admin"
	const raw = "ID3initial"
	const dir = "music/Collection/live.mp3"
	const name = dir + "/take.mp3"
	id, e := f.public.media.IdentityState(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	metadata, _ := json.Marshal(map[string]any{"path": name, "storage_member_id": id.ID, "size_bytes": len(raw), "sha256": plainUploadHash(raw)})
	w := f.call("POST", root+"/upload/session", string(metadata), true, true, true)
	var ticket media.UploadTicket
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ticket) != nil {
		t.Fatal("ticket", w.Code)
	}
	w = f.call("PUT", ticket.URL, raw, true, true, true)
	if w.Code != 200 {
		t.Fatal("upload", w.Code)
	}
	w = f.call("GET", root+"/tree?path=music/Collection", "", true, true, true)
	var tree media.Tree
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &tree) != nil || len(tree.Items) != 1 || tree.Items[0].Path != dir || tree.Items[0].Kind != "directory" {
		t.Fatal("unexpected tree", w.Code)
	}
	sel, _ := json.Marshal(map[string]any{"paths": []string{dir}})
	w = f.call("POST", root+"/download/plan", string(sel), true, true, true)
	var result struct{ Plan string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatal("directory plan", w.Code)
	}
	w = f.call("GET", root+"/download/bytes?plan="+result.Plan, "", true, true, true)
	archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if w.Code != 200 || err != nil || len(archive.File) != 1 || archive.File[0].Name != name {
		t.Fatal("archive", w.Code, err)
	}
	var downloads int
	if err = f.db.Database().QueryRow("SELECT count(*) FROM admin_audit_log WHERE action='download' AND result='success'").Scan(&downloads); err != nil || downloads != 1 {
		t.Fatal("download events", downloads, err)
	}
	w = f.call("POST", root+"/delete", string(sel), true, true, true)
	if w.Code != 200 {
		t.Fatal("directory deletion", w.Code)
	}
	sel, _ = json.Marshal(map[string]any{"paths": []string{name}})
	w = f.call("POST", root+"/download/plan", string(sel), true, true, true)
	if w.Code != 404 {
		t.Fatal("leaf after deletion", w.Code)
	}
}
