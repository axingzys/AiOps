package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

func TestSecretMaterializerUsesCreateOnlyAndUIDResourceVersionFencedUpdate(t *testing.T) {
	provider := &secretProviderStub{values: map[string][]byte{
		"username": []byte("loki"), "password": []byte("cas-canary-material"),
	}}
	createRef := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/create?version=1")
	updateRef := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/update?version=1")
	createSpec := secretMaterializationSpec(t, "create", "install-1", createRef)
	updateSpec := secretMaterializationSpec(t, "update", "install-1", updateRef)
	client := newSecretCASClient()
	client.current[updateSpec.Target.Name] = ownedMaterializedSecret(updateSpec, "uid-before", "17")
	materializer := newSecretMaterializerForTest(t, client, provider)

	approval, err := materializer.Preflight(
		context.Background(), phaseSecretScope(), phaseSecretExecutor(),
		[]SecretMaterializationSpec{updateSpec, createSpec},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(client.dryCreates) != 1 || client.dryCreates[0].name != createSpec.Target.Name ||
		client.dryCreates[0].uid != "" || client.dryCreates[0].resourceVersion != "" {
		t.Fatalf("missing target was not dry-run with create-only semantics: %+v", client.dryCreates)
	}
	if len(client.dryUpdates) != 1 || client.dryUpdates[0].name != updateSpec.Target.Name ||
		client.dryUpdates[0].uid != "uid-before" || client.dryUpdates[0].resourceVersion != "17" {
		t.Fatalf("existing target dry-run lacked UID/resourceVersion CAS: %+v", client.dryUpdates)
	}

	guard := &phaseGuardStub{}
	result, err := materializer.MaterializeApproved(
		context.Background(), guard, secretExecutionCheck(), phaseSecretScope(), phaseSecretExecutor(),
		[]SecretMaterializationSpec{updateSpec, createSpec}, approval,
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.Applied != 2 || guard.calls != 2 || len(client.creates) != 1 || len(client.updates) != 1 {
		t.Fatalf("unexpected multi-object CAS result=%+v guard=%d client=%+v", result, guard.calls, client)
	}
	if client.creates[0].name != createSpec.Target.Name || client.creates[0].uid != "" ||
		client.creates[0].resourceVersion != "" {
		t.Fatalf("missing target live request was not create-only: %+v", client.creates[0])
	}
	if client.updates[0].name != updateSpec.Target.Name || client.updates[0].uid != "uid-before" ||
		client.updates[0].resourceVersion != "17" || client.updates[0].installationUID != "install-1" ||
		client.updates[0].ownershipEpoch != "4" {
		t.Fatalf("existing target live request lost ownership CAS: %+v", client.updates[0])
	}
	assertNoSecretMaterialInCASRecords(t, client, "cas-canary-material")
}

func TestSecretMaterializerRacingCreateFailsUncertainWithoutOverwriteOrLeak(t *testing.T) {
	const materialCanary = "racing-create-private-material"
	provider := &secretProviderStub{values: map[string][]byte{
		"username": []byte("loki"), "password": []byte(materialCanary),
	}}
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/race?version=1")
	spec := secretMaterializationSpec(t, "race", "install-1", ref)
	client := newSecretCASClient()
	materializer := newSecretMaterializerForTest(t, client, provider)
	approval, err := materializer.Preflight(
		context.Background(), phaseSecretScope(), phaseSecretExecutor(), []SecretMaterializationSpec{spec},
	)
	if err != nil {
		t.Fatal(err)
	}
	client.createErr = apierrors.NewAlreadyExists(schema.GroupResource{Resource: "secrets"}, spec.Target.Name)

	result, err := materializer.MaterializeApproved(
		context.Background(), &phaseGuardStub{}, secretExecutionCheck(), phaseSecretScope(), phaseSecretExecutor(),
		[]SecretMaterializationSpec{spec}, approval,
	)
	assertUncertainPhaseError(t, err, "secretMaterialization")
	if result.Applied != 0 || len(client.creates) != 1 || len(client.updates) != 0 {
		t.Fatalf("racing create must not become an update: result=%+v creates=%+v updates=%+v", result, client.creates, client.updates)
	}
	if strings.Contains(err.Error(), materialCanary) || strings.Contains(err.Error(), "AlreadyExists") {
		t.Fatalf("racing create error leaked internal or material detail: %v", err)
	}
	assertNoSecretMaterialInCASRecords(t, client, materialCanary)
}

func TestSecretMaterializerRejectsChangedOwnerEpochBeforeMutation(t *testing.T) {
	provider := &secretProviderStub{values: map[string][]byte{
		"username": []byte("loki"), "password": []byte("owner-change-private-material"),
	}}
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/owned?version=1")
	spec := secretMaterializationSpec(t, "owned", "install-1", ref)
	client := newSecretCASClient()
	client.current[spec.Target.Name] = ownedMaterializedSecret(spec, "uid-owned", "22")
	materializer := newSecretMaterializerForTest(t, client, provider)
	approval, err := materializer.Preflight(
		context.Background(), phaseSecretScope(), phaseSecretExecutor(), []SecretMaterializationSpec{spec},
	)
	if err != nil {
		t.Fatal(err)
	}
	client.current[spec.Target.Name].Annotations[AnnotationOwnershipEpoch] = "5"
	guard := &phaseGuardStub{}

	result, err := materializer.MaterializeApproved(
		context.Background(), guard, secretExecutionCheck(), phaseSecretScope(), phaseSecretExecutor(),
		[]SecretMaterializationSpec{spec}, approval,
	)
	if err == nil || !strings.Contains(err.Error(), "not owned by the expected installation epoch") {
		t.Fatalf("changed owner/epoch must fail closed, got %v", err)
	}
	if result.Applied != 0 || guard.calls != 1 || len(client.creates) != 0 || len(client.updates) != 0 {
		t.Fatalf("ownership change reached mutation: result=%+v guard=%d client=%+v", result, guard.calls, client)
	}
}

func TestSecretMaterializerResourceVersionRaceRequiresRecovery(t *testing.T) {
	provider := &secretProviderStub{values: map[string][]byte{
		"username": []byte("loki"), "password": []byte("rv-race-private-material"),
	}}
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/rv-race?version=1")
	spec := secretMaterializationSpec(t, "rv-race", "install-1", ref)
	client := newSecretCASClient()
	client.current[spec.Target.Name] = ownedMaterializedSecret(spec, "uid-owned", "31")
	materializer := newSecretMaterializerForTest(t, client, provider)
	approval, err := materializer.Preflight(
		context.Background(), phaseSecretScope(), phaseSecretExecutor(), []SecretMaterializationSpec{spec},
	)
	if err != nil {
		t.Fatal(err)
	}
	client.updateErr = apierrors.NewConflict(
		schema.GroupResource{Resource: "secrets"}, spec.Target.Name, errors.New("resourceVersion changed"),
	)

	result, err := materializer.MaterializeApproved(
		context.Background(), &phaseGuardStub{}, secretExecutionCheck(), phaseSecretScope(), phaseSecretExecutor(),
		[]SecretMaterializationSpec{spec}, approval,
	)
	assertUncertainPhaseError(t, err, "secretMaterialization")
	if result.Applied != 0 || len(client.updates) != 1 || client.updates[0].uid != "uid-owned" ||
		client.updates[0].resourceVersion != "31" {
		t.Fatalf("resourceVersion race lacked exact CAS evidence: result=%+v updates=%+v", result, client.updates)
	}
}

type secretCASRequestRecord struct {
	name            string
	uid             types.UID
	resourceVersion string
	installationUID string
	ownershipEpoch  string
	dataHash        string
}

type secretCASClient struct {
	current    map[string]*corev1.Secret
	dryCreates []secretCASRequestRecord
	dryUpdates []secretCASRequestRecord
	creates    []secretCASRequestRecord
	updates    []secretCASRequestRecord
	createErr  error
	updateErr  error
}

func newSecretCASClient() *secretCASClient {
	return &secretCASClient{current: make(map[string]*corev1.Secret)}
}

func (client *secretCASClient) GetSecret(_ context.Context, namespace, name string) (*corev1.Secret, error) {
	secret := client.current[name]
	if secret == nil || secret.Namespace != namespace {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, name)
	}
	return secret.DeepCopy(), nil
}

func (client *secretCASClient) DryRunCreateSecret(_ context.Context, secret *corev1.Secret) error {
	client.dryCreates = append(client.dryCreates, newSecretCASRequestRecord(secret))
	return nil
}

func (client *secretCASClient) DryRunUpdateSecret(_ context.Context, secret *corev1.Secret) error {
	client.dryUpdates = append(client.dryUpdates, newSecretCASRequestRecord(secret))
	return nil
}

func (client *secretCASClient) CreateSecret(_ context.Context, secret *corev1.Secret) error {
	client.creates = append(client.creates, newSecretCASRequestRecord(secret))
	return client.createErr
}

func (client *secretCASClient) UpdateSecret(_ context.Context, secret *corev1.Secret) error {
	client.updates = append(client.updates, newSecretCASRequestRecord(secret))
	return client.updateErr
}

func newSecretCASRequestRecord(secret *corev1.Secret) secretCASRequestRecord {
	return secretCASRequestRecord{
		name: secret.Name, uid: secret.UID, resourceVersion: secret.ResourceVersion,
		installationUID: secret.Annotations[AnnotationInstallationUID],
		ownershipEpoch:  secret.Annotations[AnnotationOwnershipEpoch],
		dataHash:        secretDataHash(secret.Data),
	}
}

func ownedMaterializedSecret(spec SecretMaterializationSpec, uid types.UID, resourceVersion string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name: spec.Target.Name, Namespace: spec.Target.Namespace, UID: uid, ResourceVersion: resourceVersion,
		Annotations: map[string]string{
			AnnotationInstallationUID: spec.InstallationUID,
			AnnotationOwnershipEpoch:  "4",
			AnnotationResourcePolicy:  ResourcePolicyKeep,
		},
	}}
}

func assertNoSecretMaterialInCASRecords(t *testing.T, client *secretCASClient, forbidden string) {
	t.Helper()
	for _, records := range [][]secretCASRequestRecord{client.dryCreates, client.dryUpdates, client.creates, client.updates} {
		for _, record := range records {
			if strings.Contains(record.name, forbidden) || strings.Contains(record.dataHash, forbidden) ||
				strings.Contains(record.installationUID, forbidden) || strings.Contains(record.ownershipEpoch, forbidden) {
				t.Fatal("Secret material was retained in CAS request evidence")
			}
		}
	}
}

var _ secretMaterializationClient = (*secretCASClient)(nil)
