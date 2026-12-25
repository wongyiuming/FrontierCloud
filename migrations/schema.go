// Package migrations owns the physical schemas used by the plain media runtime.
package migrations

import (
	"embed"
	"encoding/json"
	"fmt"
)

const Generation = 16

//go:embed sqlite/0016-schema.json
var assets embed.FS

func Statements(backend string) ([]string, error) {
	if backend != "sqlite" {
		return nil, fmt.Errorf("unsupported schema backend %q", backend)
	}
	data, err := assets.ReadFile(fmt.Sprintf("%s/%04d-schema.json", backend, Generation))
	if err != nil {
		return nil, err
	}
	var document struct {
		Generation int      `json:"generation"`
		Statements []string `json:"statements"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, err
	}
	if document.Generation != Generation {
		return nil, fmt.Errorf("shared schema generation mismatch")
	}
	return document.Statements, nil
}
