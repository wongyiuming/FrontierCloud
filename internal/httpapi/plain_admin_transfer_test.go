package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/media"
)

func plainUploadHash(payload string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(payload))) }

func TestPlainAdminTransfers(t *testing.T) {
	const root = "/api/v1/media/admin"
	for _, role := range []string{"Standalone", "Master"} {
		t.Run(role, func(t *testing.T) {
			f := newAdminHTTP(t, role)
			identity, err := f.public.media.IdentityState(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			call := func(method, route, body string, code int) *httptest.ResponseRecorder {
				t.Helper()
				w := f.call(method, root+route, body, true, true, true)
				if w.Code != code {
					t.Fatalf("%s %s: %d %s", method, route, w.Code, w.Body.String())
				}
				return w
			}
			pool := call("GET", "/storage-pool", "", 200)
			if !strings.Contains(pool.Body.String(), identity.ID) || !strings.Contains(pool.Body.String(), `"writable":true`) {
				t.Fatal(pool.Body.String())
			}
			const song = "music/专辑/子目录/song.mp3"
			const lyric = "lyrics/专辑/子目录/song.lrc"
			const original = "ID3payload"
			const modified = "ID3failure"
			const lrc = "[00:00]原始歌词\n"
			local := func(name, body string) string {
				return "/upload/item?" + url.Values{"path": {name}, "sha256": {plainUploadHash(body)}, "storage_member_id": {identity.ID}}.Encode()
			}
			for _, denied := range []struct {
				auth, csrf, secure bool
				status             int
			}{{false, false, true, 401}, {true, false, true, 403}, {true, true, false, 426}} {
				w := f.call("PUT", root+local(song, original), original, denied.auth, denied.csrf, denied.secure)
				if w.Code != denied.status {
					t.Fatalf("invalid access: %d %s", w.Code, w.Body.String())
				}
			}
			call("PUT", local("lyrics/default.lrc", lrc), lrc, 400)
			call("PUT", local("lyrics/a/b/c/deep.lrc", lrc), lrc, 400)
			call("PUT", local(lyric, lrc), lrc, 200)
			call("PUT", local(lyric, lrc), lrc, 409)
			if role == "Master" {
				call("PUT", local(song, original), original, 409)
				metadata := map[string]any{"storage_member_id": identity.ID, "path": song, "size_bytes": len(original), "sha256": plainUploadHash(original)}
				metadata["encryption"] = map[string]int{"version": 1}
				body, _ := json.Marshal(metadata)
				call("POST", "/upload/session", string(body), 400)
				delete(metadata, "encryption")
				body, _ = json.Marshal(metadata)
				var ticket media.UploadTicket
				resp := call("POST", "/upload/session", string(body), 200)
				if err := json.Unmarshal(resp.Body.Bytes(), &ticket); err != nil || ticket.Path != song || ticket.MemberID != identity.ID || ticket.Transport != "Local" {
					t.Fatal(ticket, err)
				}
				route := strings.TrimPrefix(ticket.URL, root)
				call("PUT", route, modified, 400)
				call("PUT", route, original, 200)
				call("POST", "/upload/session/"+ticket.ID+"/finalize", "{}", 200)
				cancel := "/upload/session/" + ticket.ID + "/cancel"
				if denied := f.call("POST", root+cancel, "{}", true, false, true); denied.Code != 403 {
					t.Fatal("unauthorized cancellation", denied.Code)
				}
				var outcome map[string]string
				if json.Unmarshal(call("POST", cancel, "{}", 200).Body.Bytes(), &outcome) != nil ||
					outcome["status"] != "complete" || outcome["media_id"] != ticket.MediaID || outcome["path"] != song {
					t.Fatal("lost confirmation did not recover the original identity", outcome)
				}
				metadata["path"] = "music/Retry/upload.mp3"
				body, _ = json.Marshal(metadata)
				if err := json.Unmarshal(call("POST", "/upload/session", string(body), 200).Body.Bytes(), &ticket); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					resp := call("POST", "/upload/session/"+ticket.ID+"/cancel", "{}", 200)
					if resp.Body.String() != `{"status":"ok"}` {
						t.Fatal("cancellation retry changed the outcome", resp.Body.String())
					}
				}
			} else {
				call("PUT", local(song, original), modified, 400)
				call("PUT", local(song, original), original, 200)
			}
			for name, want := range map[string]string{song: original, lyric: lrc} {
				data, err := os.ReadFile(filepath.Join(f.public.settings.DataRoot, "media", filepath.FromSlash(name)))
				if err != nil || string(data) != want {
					t.Fatalf("original bytes %q: %q %v", name, data, err)
				}
			}
			var tree media.Tree
			if err := json.Unmarshal(call("GET", "/tree?path="+url.QueryEscape("music/专辑/子目录"), "", 200).Body.Bytes(), &tree); err != nil || len(tree.Items) != 1 || tree.Items[0].Path != song || tree.Items[0].MediaID == "" {
				t.Fatal(tree, err)
			}
			pref := fmt.Sprintf(`{"media_path":%q,"resource_id":%q,"value":23}`, song, tree.Items[0].MediaID)
			call("POST", "/media-priority", pref, 200)
			call("POST", "/media-priority", strings.Replace(pref, tree.Items[0].MediaID, strings.Repeat("f", 64), 1), 404)
			call("POST", "/directory-priority", `{"path":"music/专辑","value":11}`, 200)
			call("POST", "/lyrics/relations", fmt.Sprintf(`{"origin_kind":"lyric","origin_path":%q,"linked_paths":[%q],"unlinked_paths":[]}`, lyric, song), 200)
			catalog := call("GET", "/lyrics/catalog?track_q=song&lyric_usage=used", "", 200)
			if !strings.Contains(catalog.Body.String(), `"lyric_path":"`+lyric+`"`) {
				t.Fatal(catalog.Body.String())
			}
			call("POST", "/lyrics/relations", fmt.Sprintf(`{"origin_kind":"lyric","origin_path":%q,"linked_paths":[],"unlinked_paths":[%q]}`, lyric, song), 200)
			auto := call("POST", "/lyrics/auto-relate", `{"manual":true,"track_path":"music/专辑","lyric_path":"lyrics/专辑"}`, 200)
			if !strings.Contains(auto.Body.String(), `"linked":1`) {
				t.Fatal(auto.Body.String())
			}
			issueDownload := func(paths ...string) string {
				t.Helper()
				body, _ := json.Marshal(map[string]any{"paths": paths})
				var plan struct {
					Plan string `json:"plan"`
				}
				resp := call("POST", "/download/plan", string(body), 200)
				if json.Unmarshal(resp.Body.Bytes(), &plan) != nil || len(plan.Plan) != 32 {
					t.Fatal(resp.Body.String())
				}
				return "/download/bytes?plan=" + plan.Plan
			}
			download := func(paths ...string) *httptest.ResponseRecorder {
				t.Helper()
				route := issueDownload(paths...)
				if denied := f.call("GET", root+route, "", false, false, true); denied.Code != 401 {
					t.Fatal("anonymous download", denied.Code)
				}
				head := call("HEAD", route, "", 200)
				if head.Body.Len() != 0 {
					t.Fatal("HEAD sent download bytes")
				}
				w := call("GET", route, "", 200)
				if !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
					t.Fatal(w.Header())
				}
				call("GET", route, "", 404)
				return w
			}
			if content := download(song).Body.String(); content != original {
				t.Fatal("media download mismatch", content)
			}
			if content := download(lyric).Body.String(); content != lrc {
				t.Fatal("lyric download mismatch", content)
			}
			archive := download("music/专辑", "lyrics/专辑", song).Body.Bytes()
			z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
			if err != nil || len(z.File) != 2 {
				t.Fatal("archive", err)
			}
			staleFile := issueDownload(lyric)
			staleDirectory := issueDownload("lyrics/专辑")
			deleted, _ := json.Marshal(map[string]any{"paths": []string{lyric}})
			call("POST", "/delete", string(deleted), 200)
			replacement := "[00:01]替换歌词\n"
			call("PUT", local(lyric, replacement), replacement, 200)
			call("GET", staleFile, "", 409)
			call("GET", staleDirectory, "", 409)
			if content := download(lyric).Body.String(); content != replacement {
				t.Fatal("download of replacement", content)
			}
			call("POST", "/hide", `{"paths":["music/专辑"],"hidden":true}`, 200)
			call("POST", "/directory/rename", `{"path":"music/专辑","new_name":"改名"}`, 200)
			call("POST", "/delete", `{"paths":["music/改名"]}`, 200)
			call("POST", "/delete", `{"paths":["lyrics/专辑"]}`, 200)
		})
	}
}
