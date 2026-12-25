package node

import (
	"errors"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func validMasterDirectOrigin(origin string) bool {
	value, err := MasterEndpoint(origin)
	return err == nil && value == origin
}

func ValidateMasterResourceOrigin(value string) error {
	if !validMasterDirectOrigin(value) {
		return errors.New("explicit canonical HTTPS Master resource origin required")
	}
	return nil
}

func opaqueRelationshipBinding(r store.Relationship) string {
	return store.PeerIngressBinding(store.PeerIngressEvidence{MemberID: r.PeerID, RelationshipID: r.ID, PublicKey: r.PublicKey, ControlEndpoint: r.Endpoint, CredentialDigest: store.PeerCredentialDigest(r.Credential), CreatedAt: r.CreatedAt})
}

func sameCatalogRelationship(a, b store.Relationship) bool {
	return a.ID == b.ID && a.PeerID == b.PeerID && a.Endpoint == b.Endpoint && a.PublicKey == b.PublicKey && a.Credential == b.Credential && a.Direction == b.Direction && a.Mode == b.Mode && a.State == "active" && b.State == "active" && a.Protocol == b.Protocol && a.CreatedAt == b.CreatedAt
}
