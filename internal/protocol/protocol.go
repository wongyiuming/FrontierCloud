// Package protocol implements the language-independent FrontierCloud protocol.
package protocol

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	Version                  = 2
	PlainIngressTokenVersion = 4
	TokenSeconds             = int64(300)
	AuthSkewSeconds          = int64(60)
)

const PlainProbeFixtureSize = (1 << 20) + 24

// PlainProbeFixture is public synthetic content, never a user object. The
// signed probe descriptor and the owner's verified read use these same bytes.
func PlainProbeFixture() []byte { return bytes.Repeat([]byte("probe-v4"), (1<<20)/8+3) }

var plainProbeDigest = func() string {
	data := PlainProbeFixture()
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}()

var (
	encodedValue = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	identifier   = regexp.MustCompile(`^[a-f0-9]{32}$`)
	objectID     = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

var recordingContentTypes = map[string]bool{
	"audio/webm":               true,
	"audio/ogg":                true,
	"audio/mp4":                true,
	"audio/mpeg":               true,
	"audio/wav":                true,
	"application/octet-stream": true,
}

// Encode returns unpadded RFC 4648 Base64URL.
func Encode(value []byte) string {
	return base64.RawURLEncoding.EncodeToString(value)
}

// Decode validates and decodes an unpadded Base64URL protocol value.
func Decode(value string) ([]byte, error) {
	if len(value) < 1 || len(value) > 4096 || !encodedValue.MatchString(value) {
		return nil, errors.New("invalid base64url encoding")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("decode base64url: %w", err)
	}
	return decoded, nil
}

// PublicKey derives the raw Ed25519 public key for a protocol private key.
func PublicKey(private string) (string, error) {
	seed, err := Decode(private)
	if err != nil || len(seed) != ed25519.SeedSize {
		return "", errors.New("invalid Ed25519 private key")
	}
	key := ed25519.NewKeyFromSeed(seed)
	return Encode(key.Public().(ed25519.PublicKey)), nil
}

// Sign signs canonical payload bytes with a raw Ed25519 seed.
func Sign(private string, payload any) (string, error) {
	seed, err := Decode(private)
	if err != nil || len(seed) != ed25519.SeedSize {
		return "", errors.New("invalid Ed25519 private key")
	}
	canonical, err := Canonical(payload)
	if err != nil {
		return "", err
	}
	return Encode(ed25519.Sign(ed25519.NewKeyFromSeed(seed), canonical)), nil
}

// Verify validates an Ed25519 signature over canonical payload bytes.
func Verify(public string, payload any, signature string) error {
	publicBytes, err := Decode(public)
	if err != nil || len(publicBytes) != ed25519.PublicKeySize {
		return errors.New("invalid Ed25519 public key")
	}
	signatureBytes, err := Decode(signature)
	if err != nil || len(signatureBytes) != ed25519.SignatureSize {
		return errors.New("invalid Ed25519 signature")
	}
	canonical, err := Canonical(payload)
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(publicBytes), canonical, signatureBytes) {
		return errors.New("node identity signature mismatch")
	}
	return nil
}

// VerifyAuth validates the relationship HMAC and returns the accepted nonce.
func VerifyAuth(credential string, headers map[string]string, method, path string, body []byte, now int64) (string, error) {
	normalized := make(map[string]string, len(headers))
	for name, value := range headers {
		normalized[strings.ToLower(name)] = value
	}
	relationship := normalized["x-node-relationship"]
	stamp := normalized["x-node-time"]
	nonce := normalized["x-node-nonce"]
	if !identifier.MatchString(relationship) || !identifier.MatchString(nonce) {
		return "", errors.New("invalid relationship authentication")
	}
	timestamp, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || timestamp < now-AuthSkewSeconds || timestamp > now+AuthSkewSeconds {
		return "", errors.New("invalid relationship authentication")
	}
	key, err := Decode(credential)
	if err != nil || len(key) != 48 {
		return "", errors.New("invalid relationship authentication")
	}
	bodyDigest := sha256.Sum256(body)
	message := strings.Join([]string{
		relationship,
		stamp,
		nonce,
		strings.ToUpper(method),
		path,
		hex.EncodeToString(bodyDigest[:]),
	}, "\n")
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(message))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(normalized["x-node-signature"])) {
		return "", errors.New("invalid relationship authentication")
	}
	return nonce, nil
}

// AuthHeaders creates the bounded, body-bound control-plane authentication.
func AuthHeaders(credential, relationship, method, path string, body []byte, now int64) (map[string]string, error) {
	key, err := Decode(credential)
	if err != nil || len(key) != 48 || !identifier.MatchString(relationship) {
		return nil, errors.New("invalid relationship credentials")
	}
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return nil, err
	}
	stamp, nonce := strconv.FormatInt(now, 10), hex.EncodeToString(random)
	digest := sha256.Sum256(body)
	message := strings.Join([]string{relationship, stamp, nonce, strings.ToUpper(method), path, hex.EncodeToString(digest[:])}, "\n")
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(message))
	return map[string]string{"X-Node-Relationship": relationship, "X-Node-Time": stamp, "X-Node-Nonce": nonce, "X-Node-Signature": hex.EncodeToString(mac.Sum(nil))}, nil
}

// MediaToken binds optional public playback caching to the signed grant.
func MediaToken(credential, relationship, master, owner, original, mediaID string, now int64, requestID, traceID string, publicPlayback bool) (string, error) {
	return DeliveryMediaToken(credential, relationship, master, owner, original, mediaID, now, requestID, traceID, publicPlayback, "")
}

func DeliveryMediaToken(credential, relationship, master, owner, original, mediaID string, now int64, requestID, traceID string, publicPlayback bool, kind string) (string, error) {
	if !objectID.MatchString(mediaID) || !objectID.MatchString(original) || !identifier.MatchString(relationship) || !identifier.MatchString(master) || !identifier.MatchString(owner) {
		return "", errors.New("invalid global media identity")
	}
	payload := map[string]any{
		"r": relationship, "m": master, "o": owner, "i": original,
		"g": mediaID, "e": now + TokenSeconds, "v": Version,
	}
	if publicPlayback {
		payload["public_playback"] = true
	}
	for name, value := range map[string]string{"request_id": requestID, "trace_id": traceID} {
		if identifier.MatchString(value) && value != strings.Repeat("0", 32) {
			payload[name] = value
		}
	}
	if kind != "" {
		payload["kind"] = kind
	}
	return capabilityToken(credential, payload)
}

// VerifyMediaToken validates and decodes a media capability.
func VerifyMediaToken(credential, token string, now int64) (map[string]any, error) {
	value, err := verifyCapabilityToken(credential, token)
	if err != nil || !validExpiry(value, now) || !objectID.MatchString(stringField(value, "g")) ||
		!identifier.MatchString(stringField(value, "r")) || !identifier.MatchString(stringField(value, "m")) ||
		!identifier.MatchString(stringField(value, "o")) || !objectID.MatchString(stringField(value, "i")) {
		return nil, errors.New("invalid or expired media capability")
	}
	for _, name := range []string{"request_id", "trace_id"} {
		if raw, present := value[name]; present {
			text, ok := raw.(string)
			if !ok || !identifier.MatchString(text) || text == strings.Repeat("0", 32) {
				return nil, errors.New("invalid or expired media capability")
			}
		}
	}
	return value, nil
}

func validIngressOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || strings.ContainsAny(raw, "\\\r\n\t ") || u.Scheme != "https" || u.Hostname() == "" || u.Host != strings.ToLower(u.Host) || u.User != nil || u.Opaque != "" || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.String() != raw || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || n == 443 || strconv.Itoa(n) != port {
			return false
		}
	}
	return true
}

func probeDescriptor() string {
	data, _ := json.Marshal(struct {
		Size int64 `json:"size"`
	}{PlainProbeFixtureSize})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// PlainIngressProbeToken cannot authorize a media route: its distinct kind is
// accepted only by the authenticated readiness endpoint and binds fixed,
// non-user fixture data to a fresh paired challenge.
func PlainIngressProbeToken(credential, relationship, master, owner, challenge string, now int64) (string, error) {
	if !identifier.MatchString(relationship) || !identifier.MatchString(master) || !identifier.MatchString(owner) || !identifier.MatchString(challenge) || now < 0 || now > math.MaxInt64-30 {
		return "", errors.New("invalid plain readiness probe")
	}
	descriptor := probeDescriptor()
	object := strings.Repeat("0", 64)
	return capabilityToken(credential, map[string]any{"v": PlainIngressTokenVersion, "kind": "public-ingress-plain-probe-v1", "r": relationship, "m": master, "o": owner, "i": object, "g": object, "ingress": master, "origin": "https://readiness.invalid", "session": challenge, "generation": 1, "descriptor": descriptor, "content_sha256": plainProbeDigest, "e": now + 30})
}

func VerifyPlainIngressProbeToken(credential, token, challenge string, now int64) (map[string]any, error) {
	value, err := verifyIngressMediaToken(credential, token, now, PlainIngressTokenVersion, "public-ingress-plain-probe-v1", true)
	descriptor := probeDescriptor()
	generation, validGeneration := integerField(value, "generation")
	if err != nil || !identifier.MatchString(challenge) || !validGeneration || generation != 1 || stringField(value, "session") != challenge || stringField(value, "ingress") != stringField(value, "m") || stringField(value, "i") != strings.Repeat("0", 64) || stringField(value, "g") != strings.Repeat("0", 64) || stringField(value, "origin") != "https://readiness.invalid" || stringField(value, "descriptor") != descriptor || stringField(value, "content_sha256") != plainProbeDigest {
		return nil, errors.New("invalid plain readiness probe")
	}
	return value, nil
}

func verifyIngressMediaToken(credential, token string, now int64, expectedVersion int64, expectedKind string, plain bool) (map[string]any, error) {
	value, err := verifyCapabilityToken(credential, token)
	version, vok := integerField(value, "v")
	expiry, eok := integerField(value, "e")
	generation, gok := integerField(value, "generation")
	if err != nil || !vok || version != expectedVersion || !eok || now < 0 || now > math.MaxInt64-TokenSeconds-60 || expiry <= now || expiry > now+TokenSeconds+60 || !gok || generation < 1 || stringField(value, "kind") != expectedKind || !identifier.MatchString(stringField(value, "r")) || !identifier.MatchString(stringField(value, "m")) || !identifier.MatchString(stringField(value, "o")) || !identifier.MatchString(stringField(value, "ingress")) || !identifier.MatchString(stringField(value, "session")) || !objectID.MatchString(stringField(value, "i")) || !objectID.MatchString(stringField(value, "g")) || !objectID.MatchString(stringField(value, "descriptor")) || !validIngressOrigin(stringField(value, "origin")) {
		return nil, errors.New("invalid or expired ingress media capability")
	}
	_, present := value["content_sha256"]
	if plain && (!present || !objectID.MatchString(stringField(value, "content_sha256"))) || !plain && present {
		return nil, errors.New("invalid plaintext content proof")
	}
	return value, nil
}

// StorageToken creates a storage capability compatible with historical serialized capabilities.
func StorageToken(credential, relationship, master, storageNode, mediaID, storageObjectID, operation, path string, size, now int64) (string, error) {
	return storageToken(credential, relationship, master, storageNode, mediaID, storageObjectID, operation, path, "", "", size, now)
}

// StorageUploadToken binds an upload to one reservation generation. Older
// storage runtimes ignore this additional signed field; new ones fence aborted
// generations before reserving or writing bytes.
func StorageUploadToken(credential, relationship, master, storageNode, mediaID, storageObjectID, path, uploadID string, size, now int64) (string, error) {
	if !identifier.MatchString(uploadID) {
		return "", errors.New("invalid storage upload generation")
	}
	return storageToken(credential, relationship, master, storageNode, mediaID, storageObjectID, "upload", path, uploadID, "", size, now)
}

// CheckedStorageUploadToken signs the digest with the destination, path and reservation.
func CheckedStorageUploadToken(credential, relationship, master, storageNode, object, path, uploadID, digest string, size, now int64) (string, error) {
	if !identifier.MatchString(uploadID) || !objectID.MatchString(digest) {
		return "", errors.New("invalid storage upload checksum or generation")
	}
	return storageToken(credential, relationship, master, storageNode, object, object, "upload", path, uploadID, digest, size, now)
}

func storageToken(credential, relationship, master, storageNode, mediaID, storageObjectID, operation, path, uploadID, digest string, size, now int64) (string, error) {
	if !identifier.MatchString(relationship) || !identifier.MatchString(master) || !identifier.MatchString(storageNode) ||
		!objectID.MatchString(mediaID) || !objectID.MatchString(storageObjectID) ||
		(operation != "upload" && operation != "delete") || size < 0 || size > 10*1024*1024*1024 ||
		utf8.RuneCountInString(path) < 1 || utf8.RuneCountInString(path) > 1024 {
		return "", errors.New("invalid storage capability")
	}
	payload := map[string]any{
		"r": relationship, "m": master, "n": storageNode, "g": mediaID,
		"i": storageObjectID, "op": operation, "path": path, "size": size,
		"e": now + TokenSeconds, "v": Version,
	}
	if uploadID != "" {
		payload["upload_id"] = uploadID
	}
	if digest != "" {
		payload["sha256"] = digest
	}
	return capabilityToken(credential, payload)
}

// VerifyStorageToken validates and decodes a storage capability.
func VerifyStorageToken(credential, token string, now int64) (map[string]any, error) {
	value, err := verifyCapabilityToken(credential, token)
	size, sizeOK := integerField(value, "size")
	path := stringField(value, "path")
	operation := stringField(value, "op")
	if err != nil || !validExpiry(value, now) || (operation != "upload" && operation != "delete") ||
		!sizeOK || size < 0 || size > 10*1024*1024*1024 || utf8.RuneCountInString(path) < 1 ||
		utf8.RuneCountInString(path) > 1024 {
		return nil, errors.New("invalid or expired storage capability")
	}
	for _, name := range []string{"r", "m", "n"} {
		if !identifier.MatchString(stringField(value, name)) {
			return nil, errors.New("invalid or expired storage capability")
		}
	}
	for _, name := range []string{"g", "i"} {
		if !objectID.MatchString(stringField(value, name)) {
			return nil, errors.New("invalid or expired storage capability")
		}
	}
	if _, present := value["upload_id"]; present && !identifier.MatchString(stringField(value, "upload_id")) {
		return nil, errors.New("invalid or expired storage capability")
	}
	if _, present := value["sha256"]; present && (operation != "upload" || !objectID.MatchString(stringField(value, "sha256")) || !identifier.MatchString(stringField(value, "upload_id"))) {
		return nil, errors.New("invalid upload checksum or generation")
	}
	if _, present := value["encryption"]; present {
		return nil, errors.New("unsupported storage capability field")
	}
	return value, nil
}

// RecordingToken creates a bounded, owner-scoped recording capability.
func RecordingToken(credential, relationship, master, owner, recording, operation string, now, size int64, contentType, filename string) (string, error) {
	return DeliveryRecordingToken(credential, relationship, master, owner, recording, operation, now, size, contentType, filename, "")
}

func DeliveryRecordingToken(credential, relationship, master, owner, recording, operation string, now, size int64, contentType, filename string, kind string) (string, error) {
	if !identifier.MatchString(relationship) || !identifier.MatchString(master) || !identifier.MatchString(owner) ||
		!identifier.MatchString(recording) || (operation != "upload" && operation != "stream" && operation != "download") ||
		size < 0 || size > 1024*1024*1024 || !recordingContentTypes[contentType] ||
		utf8.RuneCountInString(filename) < 1 || utf8.RuneCountInString(filename) > 255 ||
		strings.ContainsAny(filename, "\r\n") {
		return "", errors.New("invalid recording capability")
	}
	payload := map[string]any{
		"r": relationship, "m": master, "u": owner, "i": recording,
		"op": operation, "size": size, "ct": contentType, "name": filename,
		"e": now + TokenSeconds, "v": Version,
	}
	if kind != "" {
		payload["kind"] = kind
	}
	return capabilityToken(credential, payload)
}

// VerifyRecordingToken validates and decodes a recording capability.
func VerifyRecordingToken(credential, token string, now int64) (map[string]any, error) {
	value, err := verifyCapabilityToken(credential, token)
	size, sizeOK := integerField(value, "size")
	operation := stringField(value, "op")
	contentType := stringField(value, "ct")
	filename := stringField(value, "name")
	if err != nil || !(len(value) == 10 && !hasKind(value) || len(value) == 11 && validDeliveryKind(value)) || !validExpiry(value, now) ||
		(operation != "upload" && operation != "stream" && operation != "download") || !sizeOK ||
		size < 0 || size > 1024*1024*1024 || !recordingContentTypes[contentType] ||
		utf8.RuneCountInString(filename) < 1 || utf8.RuneCountInString(filename) > 255 ||
		strings.ContainsAny(filename, "\r\n") {
		return nil, errors.New("invalid or expired recording capability")
	}
	for _, name := range []string{"r", "m", "u", "i"} {
		if !identifier.MatchString(stringField(value, name)) {
			return nil, errors.New("invalid or expired recording capability")
		}
	}
	return value, nil
}

func capabilityToken(credential string, payload map[string]any) (string, error) {
	key, err := Decode(credential)
	if err != nil || len(key) != 48 {
		return "", errors.New("invalid capability credential")
	}
	canonical, err := Canonical(payload)
	if err != nil {
		return "", err
	}
	encoded := Encode(canonical)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(encoded))
	return encoded + "." + Encode(mac.Sum(nil)), nil
}

func verifyCapabilityToken(credential, token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, errors.New("invalid capability token")
	}
	key, err := Decode(credential)
	if err != nil || len(key) != 48 {
		return nil, err
	}
	signature, err := Decode(parts[1])
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(parts[0]))
	if !hmac.Equal(mac.Sum(nil), signature) {
		return nil, errors.New("invalid capability signature")
	}
	payload, err := Decode(parts[0])
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	value := make(map[string]any)
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if err := ensureEOF(decoder); err != nil {
		return nil, err
	}
	return value, nil
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}

func validExpiry(value map[string]any, now int64) bool {
	version, versionOK := integerField(value, "v")
	expiry, expiryOK := integerField(value, "e")
	return versionOK && expiryOK && version == Version && expiry > now && expiry <= now+TokenSeconds+60
}

func integerField(value map[string]any, name string) (int64, bool) {
	if value == nil {
		return 0, false
	}
	switch typed := value[name].(type) {
	case json.Number:
		result, err := typed.Int64()
		return result, err == nil
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case float64:
		if math.Trunc(typed) != typed {
			return 0, false
		}
		return int64(typed), true
	default:
		return 0, false
	}
}

func stringField(value map[string]any, name string) string {
	if value == nil {
		return ""
	}
	result, _ := value[name].(string)
	return result
}

const BrowserDelivery = "browser-v3"
const ServiceDelivery = "service-v3"

func validDeliveryKind(v map[string]any) bool {
	return v["kind"] == BrowserDelivery || v["kind"] == ServiceDelivery
}
func hasKind(v map[string]any) bool { _, ok := v["kind"]; return ok }
