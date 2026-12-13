package server

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNodeMetadataRecognizesCurrentAndLegacyRoles(t *testing.T) {
	for _, tc := range []struct {
		name   string
		labels map[string]string
		want   string
	}{
		{"master key", map[string]string{"node-role.kubernetes.io/master": ""}, "master"},
		{"control-plane key", map[string]string{"node-role.kubernetes.io/control-plane": ""}, "control-plane"},
		{"legacy master", map[string]string{"kubernetes.io/role": "master"}, "master"},
		{"legacy control-plane", map[string]string{"kubernetes.io/role": "control-plane"}, "control-plane"},
		{"normalized legacy master", map[string]string{"kubernetes.io/role": " Master "}, "master"},
		{"legacy node", map[string]string{"kubernetes.io/role": "node"}, "worker"},
		{"worker", map[string]string{"node-role.kubernetes.io/worker": ""}, "worker"},
		{"unlabeled", nil, "worker"},
		{"unknown custom role", map[string]string{"kubernetes.io/role": "database"}, "worker"},
		{"current label takes priority", map[string]string{"node-role.kubernetes.io/control-plane": "", "kubernetes.io/role": "worker"}, "control-plane"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "192.168.169.14", Labels: tc.labels}}
			if got := nodeMetadata(node).Roles; got != tc.want {
				t.Fatalf("role = %q, want %q", got, tc.want)
			}
		})
	}
}
