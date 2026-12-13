package server

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

// Logging queries execute against a shared Loki connection. The caller's
// current Kubernetes identity authorizes the namespace before that connection
// is used; neither a stored query nor a shared URL is an authorization grant.
type loggingAccessContextKey struct{}

type loggingAccessScope struct {
	PlatformAdmin bool     `json:"canManage"`
	AllNamespaces bool     `json:"allNamespaces"`
	Namespaces    []string `json:"namespaces"`
	actor         *kubernetes.Clientset
}

func loggingScope(ctx context.Context) (*loggingAccessScope, bool) {
	scope, ok := ctx.Value(loggingAccessContextKey{}).(*loggingAccessScope)
	return scope, ok && scope != nil
}

func (scope *loggingAccessScope) allows(namespace string) bool {
	if scope == nil || namespace == "" || strings.TrimSpace(namespace) != namespace {
		return false
	}
	if scope.AllNamespaces {
		return true
	}
	for _, allowed := range scope.Namespaces {
		if namespace == allowed {
			return true
		}
	}
	return false
}

func requireLoggingNamespace(ctx context.Context, namespace string) error {
	scope, ok := loggingScope(ctx)
	if !ok || !scope.allows(namespace) {
		return k8serrors.NewForbidden(schema.GroupResource{Resource: "pods/log"}, namespace, errors.New("没有该命名空间的日志读取权限"))
	}
	return nil
}

// Evaluate both permissions: pod read access alone must not authorize logs.
// Namespace candidates come from active platform grants, then Kubernetes
// verifies that the corresponding RBAC objects still authorize the identity.
func resolveLoggingScope(ctx context.Context, snapshot *service.ResourceAccessSnapshot, client kubernetes.Interface) (*loggingAccessScope, error) {
	if snapshot == nil {
		return nil, service.ErrClusterAccessDenied
	}
	scope := &loggingAccessScope{PlatformAdmin: snapshot.PlatformAdmin, Namespaces: []string{}}
	if snapshot.PlatformAdmin {
		scope.AllNamespaces = true
		return scope, nil
	}
	if client == nil {
		return nil, service.ErrClusterAccessDenied
	}
	canReadLogs := func(namespace string) (bool, error) {
		for _, permission := range []struct{ verb, resource string }{{"list", "pods"}, {"get", "pods/log"}} {
			allowed, err := service.UserCanResource(ctx, client, permission.verb, "", permission.resource, namespace, "")
			if err != nil || !allowed {
				return false, err
			}
		}
		return true, nil
	}
	if snapshot.AllNamespaces {
		allowed, err := canReadLogs("")
		if err != nil {
			return nil, err
		}
		if allowed {
			scope.AllNamespaces = true
			return scope, nil
		}
	}
	seen := map[string]bool{}
	for _, namespace := range snapshot.Namespaces {
		if namespace == "" || seen[namespace] {
			continue
		}
		seen[namespace] = true
		allowed, err := canReadLogs(namespace)
		if err != nil {
			return nil, err
		}
		if allowed {
			scope.Namespaces = append(scope.Namespaces, namespace)
		}
	}
	if len(scope.Namespaces) == 0 {
		return nil, service.ErrClusterAccessDenied
	}
	sort.Strings(scope.Namespaces)
	return scope, nil
}

func (h *AddonHandler) resolveLoggingAccess(ctx context.Context, clusterID, userID uint) (*loggingAccessScope, error) {
	if h.clusterService == nil {
		return nil, service.ErrClusterAccessDenied
	}
	snapshot, err := h.clusterService.ResolveUserAccess(ctx, clusterID, userID)
	if err != nil {
		return nil, err
	}
	actor, err := h.clusterService.GetClientsetForUser(ctx, clusterID, userID)
	if err != nil {
		return nil, err
	}
	scope, err := resolveLoggingScope(ctx, snapshot, actor)
	if err != nil {
		return nil, err
	}
	scope.actor = actor
	return scope, nil
}

func (h *AddonHandler) requireLoggingWorkbenchReadAccess(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		c.Abort()
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		c.Abort()
		return
	}
	scope, err := h.resolveLoggingAccess(c.Request.Context(), clusterID, userID)
	if err != nil {
		if errors.Is(err, service.ErrClusterAccessDenied) || k8serrors.IsForbidden(err) || k8serrors.IsUnauthorized(err) {
			writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "当前用户没有该集群的日志读取权限")
		} else {
			writeLoggingError(c, http.StatusServiceUnavailable, "LOGGING_ACCESS_UNAVAILABLE", "暂时无法验证日志读取权限，请稍后重试")
		}
		c.Abort()
		return
	}
	ctx := context.WithValue(c.Request.Context(), loggingAccessContextKey{}, scope)
	if !scope.AllNamespaces {
		cfg, _, loadErr := h.loadLoggingAddonConfig(ctx, clusterID)
		if loadErr != nil {
			writeLoggingError(c, http.StatusServiceUnavailable, errorCodeLoggingLokiUnavailable, "无法确认日志数据范围，请稍后重试")
			c.Abort()
			return
		}
		if cfg.Bound {
			if err := checkLoggingDataScope(ctx, cfg); err != nil {
				writeLoggingError(c, http.StatusForbidden, "LOGGING_DATA_SCOPE_UNCONFIRMED", err.Error())
				c.Abort()
				return
			}
		}
	}
	// Preserve the restricted observer transport contract for Loki Service GETs.
	ctx = context.WithValue(ctx, capabilityWorkbenchReadContextKey{}, true)
	c.Request = c.Request.WithContext(ctx)
	c.Next()
}

func loggingActorClient(ctx context.Context) (*kubernetes.Clientset, error) {
	scope, ok := loggingScope(ctx)
	if !ok || scope.actor == nil {
		return nil, service.ErrClusterAccessDenied
	}
	return scope.actor, nil
}

// Apply before pagination so old records from revoked namespaces neither leak
// metadata nor hide the caller's remaining, authorized records.
func loggingRecordScope(ctx context.Context) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		scope, ok := loggingScope(ctx)
		if !ok {
			return db.Where("1 = 0")
		}
		if scope.PlatformAdmin {
			return db
		}
		db = db.Where("raw_log_ql = ?", false)
		if !scope.AllNamespaces {
			db = db.Where("namespace IN ?", scope.Namespaces)
		}
		return db
	}
}
