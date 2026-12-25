package protocol

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestStorageUploadChecksumBindsReservationAndDestination(t *testing.T) {
	credential := base64.RawURLEncoding.EncodeToString(make([]byte, 48))
	relation, master, owner := strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)
	object, upload, digest := strings.Repeat("4", 64), strings.Repeat("5", 32), strings.Repeat("6", 64)
	path := "music/artist/song.mp3"
	token, err := CheckedStorageUploadToken(credential, relation, master, owner, object, path, upload, digest, 100, 1000)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := VerifyStorageToken(credential, token, 1001)
	if err != nil {
		t.Fatal(err)
	}
	for key, expected := range map[string]string{"r": relation, "m": master, "n": owner, "g": object, "i": object, "op": "upload", "path": path, "upload_id": upload, "sha256": digest} {
		if claims[key] != expected {
			t.Fatal("upload capability lost field", key)
		}
	}
	for key, value := range map[string]string{"op": "delete", "sha256": "invalid", "upload_id": "", "encryption": "unsupported"} {
		previous, existed := claims[key]
		claims[key] = value
		invalid, err := capabilityToken(credential, claims)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = VerifyStorageToken(credential, invalid, 1001); err == nil {
			t.Fatal("invalid storage capability accepted", key)
		}
		if existed {
			claims[key] = previous
		} else {
			delete(claims, key)
		}
	}
	if _, err = VerifyStorageToken(credential, token, 1001+TokenSeconds); err == nil {
		t.Fatal("expired upload capability accepted")
	}
}
