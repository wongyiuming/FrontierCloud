package media

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type DownloadEntry struct {
	Path      string `json:"path"`
	MediaID   string `json:"media_id"`
	Filename  string `json:"filename"`
	URL       string `json:"url"`
	Bytes     int64  `json:"size_bytes"`
	Transport string `json:"transport,omitempty"`
	ObjectID  string `json:"object_id,omitempty"`
	Snapshot  string `json:"-"`
}

// Bind each download to its source identity and revision.
func downloadSnapshot(id, name string, size int64, revision string) string {
	payload, _ := json.Marshal([]any{id, name, size, revision})
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func globalDownloadRevision(row store.GlobalMedia) string {
	payload, _ := json.Marshal([]any{row.MemberID, row.ObjectID, row.ETag})
	return string(payload)
}

func (d *Download) Plan(limit int) ([]DownloadEntry, error) {
	return d.BrowserPlan(limit)
}

// SelectionRevision pins file identities, paths, sizes and versions to the issued
// download. Order may differ when the same directory is read a second time.
func (d *Download) SelectionRevision() (string, error) {
	var revisions []string
	if err := d.walkPlan(func(entry DownloadEntry) { revisions = append(revisions, entry.Snapshot) }); err != nil {
		return "", err
	}
	sort.Strings(revisions)
	digest := sha256.New()
	for _, revision := range revisions {
		digest.Write([]byte(revision))
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
