// Package migrations owns the physical schemas used by the plain media runtime.
package migrations

import (
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"strings"
)

const Generation = 19

//go:embed sqlite/0019-schema.json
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

// SQLiteSnapshot verifies stopped copies of the append-only schema.
// Pin the LF-joined historical statements independently
// so a future change to the current snapshot cannot redefine an older layout.
func SQLiteSnapshot(generation int) ([]string, error) {
	statements, err := Statements("sqlite")
	if err != nil || generation == Generation {
		return statements, err
	}
	var size int
	var digest string
	switch generation {
	case 16:
		size, digest = 81, "1c9d93e070b0751568a5c884723fc53f353fced98cf1454231b40b69c9da7afc"
	case 17:
		size, digest = 82, "94433af37ea131127afc15ad5b53fd0a9fdb0c70c3cb1fa73a9ee103cd017389"
	case 18:
		size, digest = 83, "42b86264436f2e67e854fadef0e53e7864d6765c28dff25596e109f0ddad42d7"
	default:
		return nil, fmt.Errorf("unsupported Plain schema generation %d", generation)
	}
	if len(statements) < size || fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(statements[:size], "\n")))) != digest {
		return nil, fmt.Errorf("Plain generation %d snapshot mismatch", generation)
	}
	return statements[:size], nil
}
