package server

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
)

func TestIngressPathKeepsBackendIdentity(t *testing.T) {
	for _, test := range []struct {
		name    string
		backend networkingv1.IngressBackend
		want    string
	}{
		{
			name: "numeric port",
			backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
				Name: "api", Port: networkingv1.ServiceBackendPort{Number: 8080},
			}},
			want: `{"host":"app.example.test","path":"/api","pathType":"Prefix","service":"api","port":8080}`,
		},
		{
			name: "named port",
			backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
				Name: "api", Port: networkingv1.ServiceBackendPort{Name: "http"},
			}},
			want: `{"host":"app.example.test","path":"/api","pathType":"Prefix","service":"api","port":0,"portName":"http"}`,
		},
		{
			name:    "resource backend",
			backend: networkingv1.IngressBackend{Resource: &corev1.TypedLocalObjectReference{Kind: "StorageBucket", Name: "static"}},
			want:    `{"host":"app.example.test","path":"/api","pathType":"Prefix","service":"","port":0,"resource":{"apiGroup":null,"kind":"StorageBucket","name":"static"}}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			row := IngressPathInfo{
				Host: "app.example.test", Path: "/api", PathType: "Prefix",
				IngressBackendInfo: describeIngressBackend(test.backend),
			}
			got, err := json.Marshal(row)
			require.NoError(t, err)
			require.JSONEq(t, test.want, string(got))
		})
	}
}
