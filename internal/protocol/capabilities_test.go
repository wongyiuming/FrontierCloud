package protocol

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestSharedCapabilityNegotiationVectors(t *testing.T) {
	b, err := os.ReadFile("../../protocol/v2/vectors/capabilities.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Cases []struct {
			Name               string
			Message            map[string]any
			Valid, Compatible  bool
			Required, Selected []string
		}
	}
	if err = json.Unmarshal(b, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors.Cases {
		t.Run(v.Name, func(t *testing.T) {
			_, err := ReadCapabilities(v.Message)
			if (err == nil) != v.Valid {
				t.Fatal("validation mismatch", err)
			}
			if !v.Valid {
				return
			}
			selected, err := NegotiateCapabilities(v.Message)
			if err != nil || !reflect.DeepEqual(selected, v.Selected) {
				t.Fatal(selected, err)
			}
			_, err = NegotiateCapabilities(v.Message, v.Required...)
			if (err == nil) != v.Compatible {
				t.Fatal("required operation not negotiated", err)
			}
		})
	}
	values := make([]string, 65)
	for i := range values {
		values[i] = "valid-name"
	}
	if _, err = ReadCapabilities(map[string]any{"capabilities": values}); err == nil {
		t.Fatal("unbounded list admitted")
	}
	baseline := BaselineCapabilities()
	baseline[0] = "mutated"
	if BaselineCapabilities()[0] == "mutated" {
		t.Fatal("caller modified local advertisement")
	}
}

func TestRetiredOperationsDoNotNegotiate(t *testing.T) {
	for _, legacy := range []map[string]any{
		{}, {"capabilities": []string{}}, {"capabilities": BaselineCapabilities()},
	} {
		if _, err := NegotiateCapabilities(legacy, "resource-migration-direct-v1"); err == nil {
			t.Fatal("legacy or explicit non-migration peer was authorized")
		}
	}
	current := AdvertisedCapabilities()
	for _, capability := range []string{"backup-v2", "resource-migration-direct-v1"} {
		peer := map[string]any{"capabilities": []string{capability}}
		if _, err := NegotiateCapabilities(peer, capability); err == nil {
			t.Fatal("retired capability negotiated", capability)
		}
	}
	selected, err := NegotiateCapabilities(map[string]any{"capabilities": current}, "native-transport-apply-v1")
	if err != nil || !reflect.DeepEqual(selected, current) {
		t.Fatal("current explicit capabilities did not negotiate", selected, err)
	}
	current[0] = "mutated"
	if AdvertisedCapabilities()[0] == "mutated" {
		t.Fatal("caller changed process capabilities")
	}
}
