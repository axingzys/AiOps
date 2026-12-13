package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

type clientCredentialMaterial struct {
	PrivateKey  []byte `json:"privateKey,omitempty"`
	CSR         []byte `json:"csr,omitempty"`
	Certificate []byte `json:"certificate,omitempty"`
	Token       string `json:"token,omitempty"`
}

func clientCredentialAAD(c *model.ClientAccessCredential) []byte {
	return []byte(fmt.Sprintf("opshub:client-access:v1:%d:%s:%s:%s", c.ClusterID, c.IdentityID, c.ID, c.Kind))
}

func sealClientCredential(c *model.ClientAccessCredential, material clientCredentialMaterial) (string, error) {
	id, key, err := namespaceAccessKey("")
	if err != nil {
		return "", err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", ErrNamespaceAccessKey
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", ErrNamespaceAccessKey
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	plain, err := json.Marshal(material)
	if err != nil {
		return "", err
	}
	defer clear(plain)
	raw, err := json.Marshal(accessEnvelope{Version: 1, KeyID: id, Data: aead.Seal(nonce, nonce, plain, clientCredentialAAD(c))})
	return string(raw), err
}

func openClientCredential(c *model.ClientAccessCredential) (clientCredentialMaterial, error) {
	var material clientCredentialMaterial
	var envelope accessEnvelope
	if json.Unmarshal([]byte(c.MaterialCipher), &envelope) != nil || envelope.Version != 1 || envelope.KeyID == "" {
		return material, ErrNamespaceAccessKey
	}
	_, key, err := namespaceAccessKey(envelope.KeyID)
	if err != nil {
		return material, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return material, ErrNamespaceAccessKey
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(envelope.Data) < aead.NonceSize()+aead.Overhead() {
		return material, ErrNamespaceAccessKey
	}
	plain, err := aead.Open(nil, envelope.Data[:aead.NonceSize()], envelope.Data[aead.NonceSize():], clientCredentialAAD(c))
	if err != nil {
		return material, ErrNamespaceAccessKey
	}
	defer clear(plain)
	if json.Unmarshal(plain, &material) != nil {
		return material, ErrNamespaceAccessKey
	}
	return material, nil
}

func prepareClientCredential(cluster uint, identityID, id string, actor uint, request ClientAccessRequest) (*model.ClientAccessCredential, error) {
	kind := "x509"
	material := clientCredentialMaterial{}
	if request.Subject.Kind == "User" {
		generated, err := newAccessMaterial(request.Subject.Name)
		if err != nil {
			return nil, err
		}
		defer clear(generated.PrivateKey)
		material.PrivateKey, material.CSR = generated.PrivateKey, generated.CSR
	} else {
		kind = "service-account-token"
	}
	credential := &model.ClientAccessCredential{ID: id, IdentityID: identityID, ClusterID: cluster, Kind: kind, State: "pending", DefaultNamespace: request.DefaultNamespace, SubjectUID: request.Subject.UID, CreatedBy: actor}
	sealed, err := sealClientCredential(credential, material)
	if err != nil {
		return nil, err
	}
	credential.MaterialCipher = sealed
	return credential, nil
}

func clientCredentialConfig(admin *rest.Config, subject ClientAccessSubject, material clientCredentialMaterial, defaultNamespace string, namespaces []string) ([]byte, error) {
	endpoint, err := url.Parse(admin.Host)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil {
		return nil, accessFail("客户端配置需要有效的 HTTPS 集群地址")
	}
	ca := admin.CAData
	if len(ca) == 0 && admin.CAFile != "" {
		ca, err = os.ReadFile(admin.CAFile)
		if err != nil {
			return nil, accessFail("无法读取集群 CA")
		}
	}
	if len(ca) == 0 {
		return nil, accessFail("集群未配置 CA，无法签发可校验的客户端配置")
	}
	name := subject.Name
	if subject.Kind == "ServiceAccount" {
		name = "system:serviceaccount:" + subject.Namespace + ":" + subject.Name
	}
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters["kubernetes"] = &clientcmdapi.Cluster{Server: admin.Host, CertificateAuthorityData: ca, TLSServerName: admin.ServerName}
	cfg.AuthInfos[name] = &clientcmdapi.AuthInfo{ClientCertificateData: material.Certificate, ClientKeyData: material.PrivateKey, Token: material.Token}
	seen := map[string]bool{defaultNamespace: true}
	for _, namespace := range namespaces {
		if namespace != "" {
			seen[namespace] = true
		}
	}
	ordered := []string{}
	for namespace := range seen {
		ordered = append(ordered, namespace)
	}
	sort.Strings(ordered)
	for _, namespace := range ordered {
		cfg.Contexts[name+"@"+namespace] = &clientcmdapi.Context{Cluster: "kubernetes", AuthInfo: name, Namespace: namespace}
	}
	cfg.CurrentContext = name + "@" + defaultNamespace
	return clientcmd.Write(*cfg)
}

func verifyClientCredential(ctx context.Context, content []byte, subject ClientAccessSubject) error {
	cfg, err := clientcmd.RESTConfigFromKubeConfig(content)
	if err != nil {
		return ErrNamespaceAccessNotReady
	}
	cfg.Timeout = 10 * time.Second
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return ErrNamespaceAccessNotReady
	}
	identity, err := accessSelfSubjectIdentity(ctx, client)
	if err != nil {
		return err
	}
	expected := subject.Name
	if subject.Kind == "ServiceAccount" {
		expected = "system:serviceaccount:" + subject.Namespace + ":" + subject.Name
	}
	if identity != nil && identity.Username != expected {
		return accessFail("签发凭据的实际身份与所选身份不一致")
	}
	if identity != nil && subject.Kind == "User" {
		for _, group := range identity.Groups {
			if group != "system:authenticated" {
				return accessFail("签发的用户证书包含非预期用户组")
			}
		}
	}
	// A denied permission is valid for an identity with no current business RBAC.
	// The review verifies authentication without requiring new privilege grants.
	review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: "default", Resource: "pods", Verb: "get"}}}, metav1.CreateOptions{})
	if err != nil {
		return accessAPIError("验证客户端身份失败", err)
	}
	if review.Status.EvaluationError != "" {
		return accessFail("集群无法确认客户端身份的权限，请核查认证配置")
	}
	return nil
}

func (s *ClientAccessService) issueClientCredential(ctx context.Context, execution *ResourceOperationExecution, client kubernetes.Interface, cfg *rest.Config, plan clientAccessPlan) error {
	var credential model.ClientAccessCredential
	if err := s.db.WithContext(ctx).Where("id = ? AND identity_id = ? AND cluster_id = ? AND operation_id = ?", plan.CredentialID, execution.Target.Name, execution.Target.ClusterID, execution.Operation.ID).First(&credential).Error; err != nil {
		return err
	}
	material, err := openClientCredential(&credential)
	if err != nil {
		return err
	}
	defer clear(material.PrivateKey)
	if err := execution.Emit(ctx, "issuing", "正在为所选身份签发新凭据；原授权及原证书保持不变"); err != nil {
		return err
	}
	var expires time.Time
	fingerprint := ""
	if plan.Request.Subject.Kind == "User" {
		grant := &model.NamespaceAccessGrant{ID: credential.ID, ClusterID: credential.ClusterID, Username: plan.Request.Subject.Name, Namespace: credential.DefaultNamespace, ValidityDays: plan.Request.ValidityDays}
		legacy := accessMaterial{PrivateKey: material.PrivateKey, CSR: material.CSR}
		certificate, err := issueAccessCertificate(ctx, client, grant, legacy, execution.Check)
		if err != nil {
			return err
		}
		legacy.Certificate = certificate
		cert, err := validateAccessCertificate(grant, legacy)
		if err != nil {
			return err
		}
		material.Certificate = certificate
		expires = cert.NotAfter
		sum := sha256.Sum256(cert.Raw)
		fingerprint = hex.EncodeToString(sum[:])
		// Ownership verification of the CSR uses the same sealed key/CSR as the
		// existing implementation. Removing it does not revoke the certificate.
		grant.CredentialCipher, err = sealAccessMaterial(grant, legacy)
		if err != nil {
			return err
		}
		if err := removeAccessCSR(ctx, client, grant, execution.Check); err != nil {
			return err
		}
	} else {
		seconds := plan.Request.TokenSeconds
		if err := execution.Check(ctx); err != nil {
			return err
		}
		issued, err := client.CoreV1().ServiceAccounts(plan.Request.Subject.Namespace).CreateToken(ctx, plan.Request.Subject.Name, &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &seconds}}, metav1.CreateOptions{})
		if err != nil {
			return accessAPIError("签发服务账号短期凭据失败", err)
		}
		if issued.Status.Token == "" || !issued.Status.ExpirationTimestamp.After(time.Now()) {
			return accessFail("集群未返回有效的短期凭据")
		}
		if err := checkClientAccount(ctx, client, plan.Request.Subject); err != nil {
			return err
		}
		material.Token = issued.Status.Token
		expires = issued.Status.ExpirationTimestamp.Time
	}
	content, err := clientCredentialConfig(cfg, plan.Request.Subject, material, credential.DefaultNamespace, nil)
	if err != nil {
		return err
	}
	defer clear(content)
	if err := verifyClientCredential(ctx, content, plan.Request.Subject); err != nil {
		return err
	}
	sealed, err := sealClientCredential(&credential, material)
	if err != nil {
		return err
	}
	if err := execution.Check(ctx); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockRunningOperation(tx, execution.Operation.ID, execution.Operation.WorkerToken); err != nil {
			return err
		}
		result := tx.Model(&credential).Where("operation_id = ? AND state = ?", execution.Operation.ID, "pending").Updates(map[string]any{"state": "active", "material_cipher": sealed, "expires_at": expires, "fingerprint": fingerprint})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrResourceOperationLeaseLost
		}
		return tx.Create(&model.ClientAccessAudit{IdentityID: execution.Target.Name, ClusterID: execution.Target.ClusterID, ActorID: execution.Operation.ActorID, Action: "credential-issued", OperationID: execution.Operation.ID}).Error
	})
}

func (s *ClientAccessService) addClientCredentials(ctx context.Context, actor, cluster uint, snapshot *clientAccessSnapshot) error {
	var credentials []model.ClientAccessCredential
	if err := s.db.WithContext(ctx).Where("cluster_id = ?", cluster).Find(&credentials).Error; err != nil {
		return err
	}
	var ops []model.ResourceOperation
	ids := []string{}
	for _, credential := range credentials {
		ids = append(ids, credential.OperationID)
	}
	byID := map[string]model.ResourceOperation{}
	if len(ids) > 0 {
		if err := s.db.WithContext(ctx).Where("id IN ?", ids).Find(&ops).Error; err != nil {
			return err
		}
		for _, op := range ops {
			byID[op.ID] = op
		}
	}
	for _, credential := range credentials {
		row := snapshot.identities[credential.IdentityID]
		if row == nil {
			continue
		}
		view := ClientAccessCredentialView{ID: credential.ID, Kind: credential.Kind, Source: "opshub", State: credential.State, CreatedAt: credential.CreatedAt, ExpiresAt: credential.ExpiresAt, Fingerprint: credential.Fingerprint, OperationID: credential.OperationID}
		op, exists := byID[credential.OperationID]
		if op.ActorID != actor {
			view.OperationID = ""
		}
		switch {
		case !exists:
			view.State = "needs_attention"
		case op.Status == model.ResourceOperationNeedsAttention:
			view.State = "needs_attention"
			view.Error = op.ErrorMessage
		case op.Status == model.ResourceOperationFailed || op.Status == model.ResourceOperationCancelled:
			view.State = "failed"
			view.Error = op.ErrorMessage
		case op.Status != model.ResourceOperationSucceeded:
			view.State = "pending"
		case credential.ExpiresAt != nil && !credential.ExpiresAt.After(time.Now()):
			view.State = "expired"
		case credential.State == "active":
			view.CanDownload = true
		}
		if credential.Kind == "service-account-token" && (!row.Exists || row.Subject.UID != credential.SubjectUID) {
			view.State = "invalid"
			view.CanDownload = false
		}
		row.Credentials = append(row.Credentials, view)
		appendClientSource(row, "opshub")
	}
	var legacy []model.NamespaceAccessGrant
	if err := s.db.WithContext(ctx).Where("cluster_id = ? AND state <> ?", cluster, "deleted").Find(&legacy).Error; err != nil {
		return err
	}
	legacyOps := []string{}
	for _, g := range legacy {
		legacyOps = append(legacyOps, g.OperationID)
	}
	ops = nil
	if len(legacyOps) > 0 {
		if err := s.db.WithContext(ctx).Where("id IN ?", legacyOps).Find(&ops).Error; err != nil {
			return err
		}
		for _, op := range ops {
			byID[op.ID] = op
		}
	}
	for _, grant := range legacy {
		row := snapshot.identity(cluster, ClientAccessSubject{Kind: "User", Name: grant.Username})
		appendClientSource(row, "legacy")
		if op, ok := byID[grant.OperationID]; ok {
			decorateAccessGrant(&grant, &op)
		} else {
			grant.State = "needs_attention"
		}
		view := ClientAccessCredentialView{ID: grant.ID, Kind: "x509", Source: "legacy", State: grant.State, CreatedAt: grant.CreatedAt, ExpiresAt: grant.ExpiresAt, CanDownload: grant.CanDownload, Error: grant.ErrorMessage}
		if op := byID[grant.OperationID]; op.ActorID == actor {
			view.OperationID = op.ID
		}
		row.Credentials = append(row.Credentials, view)
	}
	var platform []model.UserKubeConfig
	if err := s.db.WithContext(ctx).Where("cluster_id = ?", cluster).Find(&platform).Error; err != nil {
		return err
	}
	for _, record := range platform {
		if record.ServiceAccount == "" {
			continue
		}
		row := snapshot.identity(cluster, ClientAccessSubject{Kind: "ServiceAccount", Name: record.ServiceAccount, Namespace: record.Namespace})
		appendClientSource(row, "platform")
		state := "unmanaged"
		if !record.IsActive || record.RevokedAt != nil {
			state = "revoked"
		}
		row.Credentials = append(row.Credentials, ClientAccessCredentialView{ID: fmt.Sprint(record.ID), Kind: "service-account-token", Source: "platform", State: state, CreatedAt: record.CreatedAt})
	}
	return nil
}

func (s *ClientAccessService) DownloadClientCredential(ctx context.Context, actor, cluster uint, identityID, credentialID, source string) ([]byte, error) {
	row, err := s.GetClient(ctx, actor, cluster, identityID)
	if err != nil {
		return nil, err
	}
	var selected *ClientAccessCredentialView
	for i := range row.Credentials {
		if row.Credentials[i].ID == credentialID && row.Credentials[i].Source == source {
			selected = &row.Credentials[i]
			break
		}
	}
	if selected == nil || !selected.CanDownload || row.System {
		return nil, ErrNamespaceAccessNotReady
	}
	client, cfg, err := s.adminClient(ctx, actor, cluster)
	if err != nil {
		return nil, err
	}
	var material clientCredentialMaterial
	defaultNamespace := ""
	operationID := ""
	if source == "legacy" {
		grant, err := s.NamespaceAccessService.Get(ctx, actor, cluster, credentialID)
		if err != nil {
			return nil, err
		}
		if !grant.CanDownload || grant.Username != row.Subject.Name || row.Subject.Kind != "User" {
			return nil, ErrNamespaceAccessNotReady
		}
		legacy, err := openAccessMaterial(grant)
		if err != nil {
			return nil, err
		}
		defer clear(legacy.PrivateKey)
		if _, err := validateAccessCertificate(grant, legacy); err != nil {
			return nil, err
		}
		material = clientCredentialMaterial{PrivateKey: legacy.PrivateKey, Certificate: legacy.Certificate}
		defaultNamespace, operationID = grant.Namespace, grant.OperationID
	} else if source == "opshub" {
		var credential model.ClientAccessCredential
		if err := s.db.WithContext(ctx).Where("id = ? AND identity_id = ? AND cluster_id = ? AND state = ?", credentialID, identityID, cluster, "active").First(&credential).Error; err != nil {
			return nil, err
		}
		if credential.ExpiresAt == nil || !credential.ExpiresAt.After(time.Now()) {
			return nil, ErrNamespaceAccessNotReady
		}
		if credential.Kind == "service-account-token" {
			subject := row.Subject
			subject.UID = credential.SubjectUID
			if err := checkClientAccount(ctx, client, subject); err != nil {
				return nil, err
			}
		}
		material, err = openClientCredential(&credential)
		if err != nil {
			return nil, err
		}
		defer clear(material.PrivateKey)
		defaultNamespace, operationID = credential.DefaultNamespace, credential.OperationID
	} else {
		return nil, ErrNamespaceAccessNotReady
	}
	content, err := clientCredentialConfig(cfg, row.Subject, material, defaultNamespace, row.Namespaces)
	if err != nil {
		return nil, err
	}
	if err := verifyClientCredential(ctx, content, row.Subject); err != nil {
		clear(content)
		return nil, err
	}
	if err := s.authorize(ctx, actor, cluster); err != nil {
		clear(content)
		return nil, err
	}
	if err := s.db.WithContext(ctx).Create(&model.ClientAccessAudit{IdentityID: identityID, ClusterID: cluster, ActorID: actor, Action: "credential-downloaded", OperationID: operationID}).Error; err != nil {
		clear(content)
		return nil, err
	}
	return content, nil
}

func (s *ClientAccessService) ClientAudits(ctx context.Context, actor, cluster uint, id string) ([]model.ClientAccessAudit, error) {
	if _, err := uuidForClientID(id); err != nil {
		return nil, err
	}
	identity, err := s.GetClient(ctx, actor, cluster, id)
	if err != nil {
		return nil, err
	}
	rows := []model.ClientAccessAudit{}
	if err := s.db.WithContext(ctx).Where("cluster_id = ? AND identity_id = ?", cluster, id).Order("id DESC").Limit(100).Find(&rows).Error; err != nil {
		return nil, err
	}
	if identity.Subject.Kind == "User" {
		var ids []string
		if err := s.db.WithContext(ctx).Model(&model.NamespaceAccessGrant{}).Where("cluster_id = ? AND username = ?", cluster, identity.Subject.Name).Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		if len(ids) > 0 {
			var legacy []model.NamespaceAccessAudit
			if err := s.db.WithContext(ctx).Where("cluster_id = ? AND grant_id IN ?", cluster, ids).Order("id DESC").Limit(100).Find(&legacy).Error; err != nil {
				return nil, err
			}
			for _, audit := range legacy {
				rows = append(rows, model.ClientAccessAudit{ID: audit.ID, IdentityID: id, ClusterID: cluster, ActorID: audit.ActorID, Action: "legacy:" + audit.Action, OperationID: audit.OperationID, CreatedAt: audit.CreatedAt})
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].CreatedAt.After(rows[j].CreatedAt) })
	if len(rows) > 100 {
		rows = rows[:100]
	}
	return rows, nil
}

// Kept small so every route consistently rejects malformed, cross-resource IDs.
func uuidForClientID(id string) (string, error) {
	if len(id) != 36 {
		return "", ErrNamespaceAccessInvalid
	}
	if _, err := uuid.Parse(id); err != nil {
		return "", ErrNamespaceAccessInvalid
	}
	return id, nil
}
