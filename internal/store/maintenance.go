package store

import (
	"context"
	"errors"
)

var ErrMaintenanceBusy = errors.New("pending business mutations prevent maintenance")

// This is a read-only logical diagnostic, not a restore/adoption permission.
// A lease only fences native writers sharing the same local data volume.
type MaintenanceSnapshot struct {
	SchemaGeneration       int              `json:"schema_generation"`
	Role                   string           `json:"role"`
	Pending                map[string]int64 `json:"pending"`
	CompletedNativeRenames int64            `json:"completed_native_renames"`
	LogicalIdle            bool             `json:"logical_idle"`
}

type MaintenanceRepository interface {
	InspectMaintenance(context.Context) (MaintenanceSnapshot, error)
	DrainCompletedRenames(context.Context, string, NodeAudit) (int, error)
	ReconcileArchivedRecordings(context.Context, string, string, []ArchivedRecording) (int64, error)
}

// ArchivedRecording identifies one finalized charge on a retired storage
// member. The operator verifies the bytes against the preserved owner copy.
type ArchivedRecording struct {
	ID       string `json:"recording_id"`
	MemberID string `json:"storage_member_id"`
	Bytes    int64  `json:"size_bytes"`
	SHA256   string `json:"sha256"`
}
