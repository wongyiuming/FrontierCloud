package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

func CanonicalDigest(v any) (string, error) {
	raw, e := json.Marshal(v)
	if e != nil || len(raw) > 16<<20 {
		return "", ErrNodeState
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
