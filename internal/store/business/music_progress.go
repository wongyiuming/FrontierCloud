package business

import (
	"context"
	"database/sql"
	"errors"
	"path"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

var _ store.MusicProgressRepository = (*Repository)(nil)

const progressColumns = "resource_id,content_version,media_path,position_ms,duration_ms,state,writer,generation,sequence,revision,updated_ms"

// Repeat the epoch and account check inside the same SQLite snapshot as
// the progress operation. Deletion and logout-all use the same write lock.
func progressOwner(ctx context.Context, q queryer, user store.KaraokeUser) (store.NodeIdentity, error) {
	var node store.NodeIdentity
	auth, err := scanAuthState(q.QueryRowContext(ctx, `SELECT n.node_id,n.role,`+authColumns+` FROM node_identity n
        JOIN karaoke_users u ON u.user_id=? JOIN public_auth a ON a.user_id=u.user_id
        WHERE n.singleton=1 AND n.role IN ('Master','Standalone')
        AND u.status='active' AND a.epoch=?`, user.ID, user.SessionEpoch), &node.ID, &node.Role)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (user.SessionProof == "" || user.SessionProof != auth.SessionProof()) {
		return node, store.ErrAccountConflict
	}
	return node, err
}

func loadProgress(ctx context.Context, q queryer, userID string) (store.MusicProgress, error) {
	var p store.MusicProgress
	err := q.QueryRowContext(ctx, "SELECT "+progressColumns+" FROM music_progress WHERE user_id=?", userID).
		Scan(&p.ResourceID, &p.Version, &p.Path, &p.PositionMS, &p.DurationMS, &p.State,
			&p.Writer, &p.Generation, &p.Sequence, &p.Revision, &p.UpdatedMS)
	if errors.Is(err, sql.ErrNoRows) {
		return store.MusicProgress{}, nil
	}
	return p, err
}

// Only the active ledger placement may establish the current path. A
// temporarily offline node keeps its bookmark. Delivery checks its health.
func progressPath(ctx context.Context, q queryer, node store.NodeIdentity, p store.MusicProgress) (string, error) {
	var name string
	var err error
	if node.Role == "Master" {
		var row store.GlobalMedia
		err = q.QueryRowContext(ctx, `SELECT g.media_path,g.object_id,g.etag,g.size_bytes
            FROM global_media_objects g
            JOIN cluster_storage_members m ON m.member_id=g.storage_member_id
            LEFT JOIN node_relationships r ON r.relationship_id=m.relationship_id
            WHERE g.media_id=? AND g.object_kind='audio' AND g.state='active'
            AND ((m.member_kind='MasterLocal' AND m.member_id=? AND m.relationship_id IS NULL)
              OR (m.member_kind='Follower' AND r.peer_id=m.member_id AND r.direction='downstream' AND r.state='active'))`,
			p.ResourceID, node.ID).Scan(&name, &row.ObjectID, &row.ETag, &row.Bytes)
		if err == nil && (row.Bytes <= 0 || row.ETag == "" || store.GlobalMusicVersion(row) != p.Version) {
			return "", store.ErrProgressUnavailable
		}
	} else {
		// Standalone has no placement ledger. The media service also
		// verifies the live regular file and its version under the root.
		err = q.QueryRowContext(ctx, "SELECT media_path FROM media_objects WHERE media_id=? AND object_kind='audio'", p.ResourceID).Scan(&name)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", store.ErrProgressUnavailable
	}
	if err != nil {
		return "", err
	}
	if !poolPath(store.LocalMedia{MediaObject: store.MediaObject{Path: name, Kind: "audio"}}) {
		return "", store.ErrProgressUnavailable
	}
	var hidden bool
	dir := path.Dir(name)
	if err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM media_visibility
        WHERE hidden=1 AND relative_path IN (?,?,?,'music'))`, name, dir, path.Dir(dir)).Scan(&hidden); err != nil {
		return "", err
	}
	if hidden {
		return "", store.ErrProgressUnavailable
	}
	return name, nil
}

func (r *Repository) MusicProgress(ctx context.Context, user store.KaraokeUser) (store.MusicProgress, error) {
	var empty store.MusicProgress
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	node, err := progressOwner(ctx, tx, user)
	if err != nil {
		return empty, err
	}
	p, err := loadProgress(ctx, tx, user.ID)
	if err != nil || p.Revision == 0 {
		return empty, err
	}
	if p.State == "completed" {
		// The queue has ended. A later rename or removal must not turn
		// this into an unavailable-track prompt on every sign-in.
		return store.MusicProgress{Generation: p.Generation, Revision: p.Revision, State: p.State}, nil
	}
	name, err := progressPath(ctx, tx, node, p)
	if errors.Is(err, store.ErrProgressUnavailable) {
		// Retain the fence even when the old title may no longer be disclosed.
		return store.MusicProgress{Generation: p.Generation, Revision: p.Revision}, nil
	}
	if err != nil {
		return empty, err
	}
	p.Path = name
	p.TrackNumber, err = progressRank(ctx, tx, node.Role, p)
	if err != nil {
		return empty, err
	}
	return p, nil
}

// Match media.sortTracks without materializing a playlist or issuing URLs.
// A binary prefix range on directory+"/" also handles LIKE metacharacters.
// The upper bound replaces the final slash with the next ASCII character.
func progressRank(ctx context.Context, q queryer, role string, p store.MusicProgress) (int, error) {
	source := "media_objects o"
	if role == "Master" {
		source = "global_media_objects o JOIN cluster_storage_members m ON m.member_id=o.storage_member_id AND o.state='active'"
	}
	dir := path.Dir(p.Path)
	var rank int
	err := q.QueryRowContext(ctx, `SELECT 1+COUNT(*) FROM `+source+`
        LEFT JOIN media_playback_stats s ON s.media_id=o.media_id
        LEFT JOIN media_playback_stats current ON current.media_id=?
        WHERE o.object_kind='audio' AND o.media_path>=? AND o.media_path<?
          AND instr(substr(o.media_path,length(?)+1),'/')=0
          AND NOT EXISTS(SELECT 1 FROM media_visibility WHERE relative_path=o.media_path AND hidden=1)
          AND (COALESCE(s.preference,0)>COALESCE(current.preference,0) OR
            (COALESCE(s.preference,0)=COALESCE(current.preference,0) AND (o.media_path,o.media_id)<(?,?)))`,
		p.ResourceID, dir+"/", dir+"0", dir+"/", p.Path, p.ResourceID).Scan(&rank)
	return rank, err
}

func validProgress(p store.MusicProgress) bool {
	const maxSafeInteger = 1<<53 - 1
	return nodeHashPattern.MatchString(p.Writer) && nodeHashPattern.MatchString(p.ResourceID) &&
		nodeHashPattern.MatchString(p.Version) && p.Sequence > 0 && p.Sequence <= maxSafeInteger &&
		p.Generation >= 0 && p.Generation < maxSafeInteger &&
		p.DurationMS > 0 && p.DurationMS <= int64(7*24*time.Hour/time.Millisecond) &&
		p.PositionMS >= 0 && p.PositionMS <= p.DurationMS &&
		(p.State == "playing" || p.State == "paused" || p.State == "completed") &&
		(p.State == "completed") == (p.PositionMS == p.DurationMS)
}

func (r *Repository) SaveMusicProgress(ctx context.Context, user store.KaraokeUser, p store.MusicProgress) (store.MusicProgress, error) {
	var empty store.MusicProgress
	if !validProgress(p) {
		return empty, store.ErrProgressInvalid
	}
	p.TrackNumber = 0
	// One private row per listener changes independently of shared catalog
	// caches and play counters. Never publish a speculative acknowledgement.
	err := r.writeTx(ctx, false, func(q queryer) error {
		node, err := progressOwner(ctx, q, user)
		if err != nil {
			return err
		}
		name, err := progressPath(ctx, q, node, p)
		if err != nil {
			return err
		}
		if name != p.Path {
			return store.ErrProgressUnavailable
		}
		prev, err := loadProgress(ctx, q, user.ID)
		if err != nil {
			return err
		}

		// Compare the observed writer generation on start. The old device
		// can continue advancing while this device buffers.
		if p.Sequence == 1 {
			p.Generation++
		}
		p.Revision, p.UpdatedMS = prev.Revision, prev.UpdatedMS
		// Path is resolved by the authority and can change on rename
		// between an accepted write and a retry of the same report.
		prev.Path = p.Path
		if p == prev {
			return nil
		}
		if p.Sequence == 1 {
			if p.Writer == prev.Writer || p.Generation != prev.Generation+1 {
				return store.ErrProgressConflict
			}
		} else if p.Writer != prev.Writer || p.Generation != prev.Generation ||
			p.Sequence <= prev.Sequence || prev.State == "completed" {
			return store.ErrProgressConflict
		}
		p.Revision++
		p.UpdatedMS = time.Now().UnixMilli()
		_, err = q.ExecContext(ctx, "INSERT INTO music_progress(user_id,"+progressColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
            ON CONFLICT(user_id) DO UPDATE SET
            resource_id=excluded.resource_id,content_version=excluded.content_version,media_path=excluded.media_path,
            position_ms=excluded.position_ms,duration_ms=excluded.duration_ms,state=excluded.state,
            writer=excluded.writer,generation=excluded.generation,sequence=excluded.sequence,
            revision=excluded.revision,updated_ms=excluded.updated_ms`,
			user.ID, p.ResourceID, p.Version, p.Path, p.PositionMS, p.DurationMS, p.State, p.Writer, p.Generation, p.Sequence, p.Revision, p.UpdatedMS)
		return err
	})
	if err != nil {
		return empty, err
	}
	return p, nil
}
