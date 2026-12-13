//go:build roadmap_kind

package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func TestApplicationBindingKindMetadataOnlyRecreationAndLocalUnbind(t *testing.T) {
	path := os.Getenv("OPSHUB_ROADMAP_KUBECONFIG")
	if path == "" {
		t.Skip("isolated roadmap kind kubeconfig required")
	}
	raw, err := clientcmd.LoadFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw.CurrentContext != "kind-opshub-roadmap-ci" {
		t.Fatal("refusing non-roadmap Kubernetes context")
	}
	config, err := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	db := resourceOperationMySQLDB(t)
	if err := MigrateApplications(db); err != nil {
		t.Fatal(err)
	}
	if err := MigrateCustomResourceAudit(db); err != nil {
		t.Fatal(err)
	}
	const actor uint = 987654374
	if err := db.Exec("INSERT INTO sys_user(id,status) VALUES (?,1) ON DUPLICATE KEY UPDATE status=1,deleted_at=NULL", actor).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec("DELETE FROM sys_user WHERE id=?", actor) })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	namespace, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "roadmap-app-binding-"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = client.CoreV1().Namespaces().Delete(cleanup, namespace.Name, metav1.DeleteOptions{})
	})
	const sentinel = "application-kind-secret-should-never-persist"
	secret, err := client.CoreV1().Secrets(namespace.Name).Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "database-config", Annotations: map[string]string{"sensitive-note": sentinel}}, Data: map[string][]byte{"password": []byte(sentinel)}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewApplicationKubernetesResolver(&ClusterService{}).(*applicationKubernetesResolver)
	resolver.resolveConfig = func(_ context.Context, cluster, user uint) (*rest.Config, error) {
		if cluster != 1 || user != actor {
			t.Fatal("binding actor/cluster not preserved")
		}
		return rest.CopyConfig(config), nil
	}
	s := NewApplicationService(db, nil, nil, nil)
	s.kubernetes = resolver
	app, err := s.Create(ctx, actor, ApplicationRequest{Name: "kind-metadata-app"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("application_id = ?", app.ID).Delete(&model.ApplicationBinding{})
		db.Where("id = ?", app.ID).Delete(&model.Application{})
	})
	ref := model.ResourceRef{ClusterID: 1, Version: "v1", Resource: "secrets", Kind: "Secret", Namespace: namespace.Name, Name: secret.Name, UID: string(secret.UID), ResourceVersion: secret.ResourceVersion}
	binding, err := s.Bind(ctx, actor, app.ID, ApplicationBindingRequest{Kind: "kubernetes", ResourceRef: &ref})
	if err != nil || binding.Status != "ready" {
		t.Fatalf("kind metadata binding failed: %v %+v", err, binding)
	}
	var stored model.ApplicationBinding
	if err := db.First(&stored, "id = ?", binding.BindingID).Error; err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(stored.ResourceRef)
	if strings.Contains(string(encoded), sentinel) {
		t.Fatal("Secret content persisted in binding")
	}
	window := model.EvidenceWindow{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Minute)}
	timeline, err := s.Timeline(ctx, actor, app.ID, window)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(timeline)
	if timeline.Bindings[0].Status != "ready" || strings.Contains(string(encoded), sentinel) {
		t.Fatal("metadata timeline leaked Secret body")
	}
	if err := client.CoreV1().Secrets(namespace.Name).Delete(ctx, secret.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &secret.UID}}); err != nil {
		t.Fatal(err)
	}
	replacement, err := client.CoreV1().Secrets(namespace.Name).Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secret.Name}, Data: map[string][]byte{"password": []byte("different")}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if replacement.UID == secret.UID {
		t.Fatal("fixture did not recreate identity")
	}
	timeline, err = s.Timeline(ctx, actor, app.ID, window)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(timeline)
	if timeline.Bindings[0].Status != "stale" || timeline.Bindings[0].ResourceRef != nil || len(timeline.Items) != 0 || strings.Contains(string(encoded), secret.Name) {
		t.Fatalf("stale binding revealed old/new object: %s", encoded)
	}
	if err := s.Unbind(ctx, actor, app.ID, binding.BindingID); err != nil {
		t.Fatal(err)
	}
	stillExists, err := client.CoreV1().Secrets(namespace.Name).Get(ctx, secret.Name, metav1.GetOptions{})
	if err != nil || stillExists.UID != replacement.UID {
		t.Fatal("local unbind changed Kubernetes object")
	}
	if err := s.Delete(ctx, actor, app.ID); err != nil {
		t.Fatal(err)
	}
}
