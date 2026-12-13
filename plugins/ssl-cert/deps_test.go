package sslcert

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestMergeExistingSecretFieldsPreservesOtherKeysAndLabels(t *testing.T) {
	existing := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-tls",
			Namespace: "prod",
			Labels: map[string]string{
				"team": "payments",
			},
		},
		Data: map[string][]byte{
			"ca.crt":  []byte("existing-ca"),
			"tls.crt": []byte("old-cert"),
			"tls.key": []byte("old-key"),
		},
	}

	mergeExistingSecretFields(existing, map[string][]byte{
		"tls.crt": []byte("new-cert"),
		"tls.key": []byte("new-key"),
	}, map[string]string{
		"app.kubernetes.io/managed-by": "opshub-ssl-cert",
	})

	if got := string(existing.Data["ca.crt"]); got != "existing-ca" {
		t.Fatalf("expected ca.crt to be preserved, got %q", got)
	}
	if got := string(existing.Data["tls.crt"]); got != "new-cert" {
		t.Fatalf("expected tls.crt to be updated, got %q", got)
	}
	if got := existing.Labels["team"]; got != "payments" {
		t.Fatalf("expected team label to be preserved, got %q", got)
	}
	if got := existing.Labels["app.kubernetes.io/managed-by"]; got != "opshub-ssl-cert" {
		t.Fatalf("expected managed-by label to be set, got %q", got)
	}
}
