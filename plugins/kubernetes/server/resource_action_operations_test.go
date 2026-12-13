package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestResourceActionRejectsMissingIdentityAndUnknownPayload(t *testing.T) {
	request := service.ResourceOperationRequest{Target: model.ResourceRef{Kind: "Node", Resource: "nodes", Version: "v1", UID: "uid", ResourceVersion: "1"}, Payload: json.RawMessage(`{"timeout":20}`)}
	if err := validateResourceActionRequest("node-drain", request); err != nil {
		t.Fatal(err)
	}
	request.Target.UID = ""
	if validateResourceActionRequest("node-drain", request) == nil {
		t.Fatal("missing UID accepted")
	}
	request.Target.UID = "uid"
	request.Payload = json.RawMessage(`{"password":"PRIVATE"}`)
	if validateResourceActionRequest("node-drain", request) == nil {
		t.Fatal("unexpected payload could enter durable store")
	}
	request.Target = model.ResourceRef{Kind: "Deployment", Resource: "deployments", APIGroup: "apps", Version: "v1", Namespace: "ns", UID: "uid", ResourceVersion: "2"}
	request.Payload = json.RawMessage(`{"revision":"0"}`)
	if validateResourceActionRequest("deployment-rollback", request) == nil {
		t.Fatal("invalid rollback revision accepted")
	}
}

type recordingActionTransport struct{ called bool }

func (t *recordingActionTransport) RoundTrip(*http.Request) (*http.Response, error) {
	t.called = true
	return nil, nil
}

func TestResourceActionTransportFencesEveryRequest(t *testing.T) {
	for _, method := range []string{"GET", "PATCH", "POST", "PUT", "DELETE"} {
		next := &recordingActionTransport{}
		transport := resourceActionTransport{next: next, check: func(context.Context) error { return errors.New("lease lost") }}
		if _, err := transport.RoundTrip(httptest.NewRequest(method, "http://cluster.test/api", nil)); err == nil || next.called {
			t.Fatalf("%s escaped the operation fence", method)
		}
	}
}
