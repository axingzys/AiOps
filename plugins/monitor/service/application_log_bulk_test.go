package service

import (
	"encoding/hex"
	"net/http"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

func TestApplicationLogDiscoveryIDForSiteGateway(t *testing.T) {
	id, err := newApplicationLogDiscoveryID(true)
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != 39 || !applicationLogDiscoveryID.MatchString(id) {
		t.Fatalf("invalid site discovery ID %q", id)
	}
	if !agentgateway.IsRelayRoute(http.MethodPost, "/api/v1/public/application-log-agent/discovery/"+id) {
		t.Fatalf("the deployed gateway route rejects discovery ID %q", id)
	}
}

func TestApplicationLogDiscoveryIDForDirectAgent(t *testing.T) {
	id, err := newApplicationLogDiscoveryID(false)
	if err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(id)
	if err != nil || len(key) != 16 || !applicationLogDiscoveryID.MatchString(id) {
		t.Fatalf("invalid direct discovery ID %q", id)
	}
}

func TestApplicationLogDiscoveryIDRejectsMalformedValues(t *testing.T) {
	for _, id := range []string{strings.Repeat("1", 38), strings.Repeat("a", 39), strings.Repeat("/", 32)} {
		if applicationLogDiscoveryID.MatchString(id) {
			t.Errorf("accepted malformed discovery ID %q", id)
		}
	}
}
