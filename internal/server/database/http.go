package database

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/aiops"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	systembiz "github.com/ydcloud-dy/opshub/internal/biz/system"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	dbdata "github.com/ydcloud-dy/opshub/internal/data/database"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	systemdata "github.com/ydcloud-dy/opshub/internal/data/system"
	aiopsservice "github.com/ydcloud-dy/opshub/internal/service/aiops"
	dbservice "github.com/ydcloud-dy/opshub/internal/service/database"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
)

const (
	permDatabaseInstanceView    = "database:instance:view"
	permDatabaseInstanceCreate  = "database:instance:create"
	permDatabaseInstanceUpdate  = "database:instance:update"
	permDatabaseInstanceDelete  = "database:instance:delete"
	permDatabaseInstanceStatus  = "database:instance:status"
	permDatabaseConnectionTest  = "database:connection:test"
	permDatabaseMetadataView    = "database:metadata:view"
	permDatabaseMetadataSync    = "database:metadata:sync"
	permDatabaseMetadataExport  = "database:metadata:export"
	permDatabaseQueryExecute    = "database:query:execute"
	permDatabaseQueryWrite      = "database:query:write"
	permDatabaseQueryExplain    = "database:query:explain"
	permDatabaseQueryWritePlan  = "database:query:write-explain"
	permDatabaseQueryDDL        = "database:query:ddl"
	permDatabaseQueryExport     = "database:query:export"
	permDatabaseQueryHistory    = "database:query:history:view"
	permDatabaseDiagnosisView   = "database:diagnosis:view"
	permDatabaseTopologyView    = "database:topology:view"
	permDatabaseAuditView       = "database:audit:view"
	permDatabaseAuditExport     = "database:audit:export"
	permDatabaseCapacityView    = "database:capacity:view"
	permDatabaseCapacityCollect = "database:capacity:collect"
	permDatabaseReplicaView     = "database:replica:view"
	permDatabaseReplicaCheck    = "database:replica:check"
	permDatabaseReplicaDelete   = "database:replica:delete-record"
)

var databaseUIPermissionCodes = map[string]string{
	"tabInstances":               permDatabaseInstanceView,
	"tabPermissions":             rbacbiz.ActionDatabasePermissionsManage,
	"tabSchemas":                 permDatabaseMetadataView,
	"tabQuery":                   permDatabaseQueryExecute,
	"tabDiagnosis":               permDatabaseDiagnosisView,
	"tabTopology":                permDatabaseTopologyView,
	"tabAudit":                   permDatabaseAuditView,
	"instanceCreate":             permDatabaseInstanceCreate,
	"instanceUpdate":             permDatabaseInstanceUpdate,
	"instanceDelete":             permDatabaseInstanceDelete,
	"instanceStatus":             permDatabaseInstanceStatus,
	"connectionTest":             permDatabaseConnectionTest,
	"metadataSync":               permDatabaseMetadataSync,
	"metadataExport":             permDatabaseMetadataExport,
	"queryExecute":               permDatabaseQueryExecute,
	"queryWrite":                 permDatabaseQueryWrite,
	"queryExplain":               permDatabaseQueryExplain,
	"queryWriteExplain":          permDatabaseQueryWritePlan,
	"queryDDL":                   permDatabaseQueryDDL,
	"queryExport":                permDatabaseQueryExport,
	"auditExport":                permDatabaseAuditExport,
	"platformAuditView":          "operation-logs",
	"capacityCollect":            permDatabaseCapacityCollect,
	"capacityView":               permDatabaseCapacityView,
	"replicaView":                permDatabaseReplicaView,
	"replicaCheck":               permDatabaseReplicaCheck,
	"replicaRecordDelete":        permDatabaseReplicaDelete,
	"instancePermissionView":     rbacbiz.ActionDatabasePermissionsManage,
	"instancePermissionManage":   rbacbiz.ActionDatabasePermissionsManage,
	"instanceObjectPermissionUI": rbacbiz.ActionDatabasePermissionsManage,
	"systemConfigManage":         rbacbiz.ActionPlatformAdminister,
}

type HTTPServer struct {
	metadataScheduler    *dbbiz.MetadataScheduler
	service              *dbservice.Service
	capacityScheduler    *dbbiz.CapacityScheduler
	replicationScheduler *dbbiz.ReplicationCheckScheduler
	performanceRun       func(context.Context)
	performanceCancel    context.CancelFunc
	performanceDone      chan struct{}
	authMiddleware       *rbacservice.AuthMiddleware
}

func NewHTTPServer(db *gorm.DB, authMiddleware *rbacservice.AuthMiddleware) *HTTPServer {
	instanceRepo := dbdata.NewInstanceRepo(db)
	permissionRepo := dbdata.NewDatabasePermissionRepo(db)
	schemaRepo := dbdata.NewSchemaRepo(db)
	tableRepo := dbdata.NewTableRepo(db)
	columnRepo := dbdata.NewColumnRepo(db)
	indexRepo := dbdata.NewIndexRepo(db)
	tableRelationRepo := dbdata.NewTableRelationRepo(db)
	metadataRepo := dbdata.NewMetadataRepo(db)
	redisMetadataRepo := dbdata.NewRedisMetadataRepo(db)
	syncJobRepo := dbdata.NewSyncJobRepo(db)
	auditRepo := dbdata.NewQueryAuditRepo(db)
	capacitySnapshotRepo := dbdata.NewCapacitySnapshotRepo(db)
	instanceReplicaRepo := dbdata.NewInstanceReplicaRepo(db)
	replicationCheckRepo := dbdata.NewReplicationCheckRepo(db)
	replicaIncidentGuideRepo := dbdata.NewReplicaIncidentGuideRepo(db)
	replicaActionRepo := dbdata.NewReplicaActionRepo(db)
	credentialRepo := assetdata.NewCredentialRepo(db)
	credentialUseCase := assetbiz.NewCredentialUseCase(credentialRepo, nil)
	configRepo := systemdata.NewConfigRepo(db)
	loginAttemptRepo := systemdata.NewLoginAttemptRepo(db)
	configUseCase := systembiz.NewConfigUseCase(configRepo, loginAttemptRepo)

	useCase := dbbiz.NewUseCase(
		instanceRepo,
		schemaRepo,
		tableRepo,
		columnRepo,
		indexRepo,
		tableRelationRepo,
		metadataRepo,
		redisMetadataRepo,
		syncJobRepo,
		auditRepo,
		nil, nil, nil,
		capacitySnapshotRepo,
		nil,
		func(ctx context.Context, id uint) error {
			_, err := credentialRepo.GetByID(ctx, id)
			return err
		},
		func(ctx context.Context, id uint) (*dbbiz.ConnectionCredential, error) {
			credential, err := credentialRepo.GetByIDDecrypted(ctx, id)
			if err != nil {
				return nil, err
			}
			return &dbbiz.ConnectionCredential{
				Username:   credential.Username,
				Password:   credential.Password,
				PrivateKey: credential.PrivateKey,
				Passphrase: credential.Passphrase,
			}, nil
		},
		func(ctx context.Context) (*dbbiz.DatabaseWritePolicy, error) {
			cfg, err := configUseCase.GetDatabaseConfig(ctx)
			if err != nil {
				return nil, err
			}
			return &dbbiz.DatabaseWritePolicy{
				WriteEnabled:            cfg.WriteEnabled,
				WriteExplainEnabled:     cfg.WriteExplainEnabled,
				DDLEnabled:              cfg.DDLEnabled,
				DDLHighRiskConfirm:      cfg.DDLHighRiskRequiresConfirm,
				DDLReasonRequired:       cfg.DDLReasonRequired,
				DDLRequireBackupHint:    cfg.DDLRequireBackupHint,
				HighRiskRequiresConfirm: cfg.HighRiskRequiresConfirm,
				OperationReasonRequired: cfg.OperationReasonRequired,
				MaxAffectedRows:         int64(cfg.MaxAffectedRows),
			}, nil
		},
		nil,
	)

	useCase.WithDatabaseCatalogRepo(dbdata.NewDatabaseCatalogRepo(db))
	useCase.WithCredentialBindingValidator(func(ctx context.Context, id uint, targetType, purpose, protocol string) error {
		return credentialUseCase.ValidateForBinding(ctx, id, assetbiz.CredentialOptionQuery{
			TargetType: targetType,
			Purpose:    purpose,
			Protocol:   protocol,
		})
	})
	useCase.SetReplicaGovernanceRepos(instanceReplicaRepo, replicationCheckRepo, replicaIncidentGuideRepo, replicaActionRepo)
	capacityScheduler := dbbiz.NewCapacityScheduler(useCase, dbbiz.CapacitySchedulerOptions{
		Interval: 6 * time.Hour,
		RunRetention: func(ctx context.Context) error {
			runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			defer cancel()
			_, err := logpolicy.RunDatabaseHistoryRetention(db.WithContext(runCtx), time.Now())
			return err
		},
	})
	replicationScheduler := dbbiz.NewReplicationCheckScheduler(useCase, dbbiz.ReplicationCheckSchedulerOptions{
		Interval:       5 * time.Minute,
		StaleAfter:     5 * time.Minute,
		InitialDelay:   45 * time.Second,
		MaxConcurrency: 2,
	})

	service := dbservice.NewService(useCase, permissionRepo, func(ctx context.Context) (string, error) {
		cfg, err := configUseCase.GetDatabaseConfig(ctx)
		if err != nil {
			return "", err
		}
		return cfg.InstancePermissionMode, nil
	}).WithMenuPermissionChecker(authMiddleware.HasMenuPermission).WithPermissionPreviewUserChecker(func(ctx context.Context, userID uint) (bool, error) {
		return rbacdata.IsActiveUser(ctx, db, userID)
	})
	useCase.WithMetadataTasks(dbdata.NewMetadataTaskRepo(db), service.AuthorizeMetadataTask)
	useCase.WithInstancePerformance(dbdata.NewInstancePerformanceRepo(db))
	service.WithInstancePerformanceAgents(assetdata.NewHostRepo(db), assetdata.NewAssetAgentRepo(db), rbacdata.NewAssetPermissionRepo(db))
	aiops.RegisterDatabaseProvider(aiopsservice.NewDatabaseAIOpsProvider(db, useCase))
	return &HTTPServer{
		service:              service,
		metadataScheduler:    dbbiz.NewMetadataScheduler(useCase),
		capacityScheduler:    capacityScheduler,
		replicationScheduler: replicationScheduler,
		performanceRun:       useCase.RunInstancePerformanceScheduler,
		authMiddleware:       authMiddleware,
	}
}

func (s *HTTPServer) StartBackground(ctx context.Context) {
	if s == nil {
		return
	}
	if s.metadataScheduler != nil {
		s.metadataScheduler.Start(ctx)
	}
	if s.capacityScheduler != nil {
		s.capacityScheduler.Start(ctx)
	}
	if s.replicationScheduler != nil {
		s.replicationScheduler.Start(ctx)
	}
	if s.performanceRun != nil && s.performanceDone == nil {
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		s.performanceCancel = cancel
		s.performanceDone = done
		go func() {
			defer close(done)
			s.performanceRun(runCtx)
		}()
	}
}

func (s *HTTPServer) StopBackground(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if s.performanceDone != nil {
		s.performanceCancel()
		select {
		case <-s.performanceDone:
			s.performanceDone = nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if s.metadataScheduler != nil {
		if err := s.metadataScheduler.Stop(ctx); err != nil {
			return err
		}
	}
	if s.capacityScheduler != nil {
		if err := s.capacityScheduler.Stop(ctx); err != nil {
			return err
		}
	}
	if s.replicationScheduler != nil {
		if err := s.replicationScheduler.Stop(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *HTTPServer) GetUIPermissions(c *gin.Context) {
	userID := rbacservice.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusUnauthorized, "未登录")
		return
	}
	result := gin.H{}
	for key, code := range databaseUIPermissionCodes {
		ok, err := s.authMiddleware.HasMenuPermission(c.Request.Context(), userID, code)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
			return
		}
		result[key] = ok
	}
	response.Success(c, result)
}

func (s *HTTPServer) DescribeEffectivePermissions(ctx context.Context, userID uint, admin bool, roles map[uint]string, instanceIDs []uint) (string, []rbacbiz.PermissionOverviewRow, error) {
	return s.service.DescribeEffectivePermissions(ctx, userID, admin, roles, instanceIDs)
}

func (s *HTTPServer) RegisterRoutes(r *gin.RouterGroup) {
	databases := r.Group("/databases")
	managePermissions := s.authMiddleware.RequirePlatformAction(rbacbiz.ActionDatabasePermissionsManage)
	{
		databases.GET("/overview", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceView), s.service.GetOverview)
		databases.GET("/supported-types", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceView), s.service.GetSupportedTypes)
		databases.GET("/ui-permissions", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceView), s.GetUIPermissions)
		databases.GET("/permission-preview", managePermissions, s.service.GetPermissionPreview)
		databases.GET("/instance-permissions", managePermissions, s.service.ListInstancePermissions)
		databases.POST("/instance-permissions", managePermissions, s.service.UpsertInstancePermission)
		databases.DELETE("/instance-permissions/:id", managePermissions, s.service.DeleteInstancePermission)
		databases.GET("/query-history", s.authMiddleware.RequireMenuPermission(permDatabaseQueryHistory), s.service.ListQueryHistory)
		databases.GET("/query-audits", s.authMiddleware.RequireMenuPermission(permDatabaseAuditView), s.service.ListQueryAudits)
		databases.GET("/query-audits/export", s.authMiddleware.RequireMenuPermission(permDatabaseAuditExport), s.service.ExportQueryAudits)
		databases.GET("/monitoring", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceView), s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.service.ListMonitoringInstances)
		databases.GET("/replicas", s.authMiddleware.RequireMenuPermission(permDatabaseReplicaView), s.service.ListReplicas)
		databases.POST("/replicas/mark", s.authMiddleware.RequireMenuPermission(permDatabaseReplicaCheck), s.service.MarkReplicaRelation)
		databases.DELETE("/replicas/:id", s.authMiddleware.RequireMenuPermission(permDatabaseReplicaDelete), s.service.DeleteReplicaRelation)
		databases.POST("/replication-checks/batch", s.authMiddleware.RequireMenuPermission(permDatabaseReplicaCheck), s.service.RunReplicationCheckBatch)
		databases.GET("/replication-checks", s.authMiddleware.RequireMenuPermission(permDatabaseReplicaView), s.service.ListReplicationChecks)

		instances := databases.Group("/instances")
		{
			instances.GET("", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceView), s.service.ListInstances)
			instances.POST("", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceCreate), s.service.CreateInstance)
			instances.GET("/:id/workbench", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceView), s.service.GetInstanceWorkbench)
			instances.GET("/:id", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceView), s.service.GetInstance)
			instances.PUT("/:id", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceUpdate), s.service.UpdateInstance)
			instances.DELETE("/:id", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceDelete), s.service.DeleteInstance)
			instances.POST("/:id/enable", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceStatus), s.service.EnableInstance)
			instances.POST("/:id/disable", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceStatus), s.service.DisableInstance)
			instances.POST("/:id/test", s.authMiddleware.RequireMenuPermission(permDatabaseConnectionTest), s.service.TestInstance)
			instances.POST("/:id/sync-metadata", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataSync), s.service.SyncMetadata)
			instances.POST("/:id/metadata-tasks", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataSync), s.service.EnqueueMetadata)
			instances.GET("/:id/metadata-tasks", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataView), s.service.ListMetadataTasks)
			instances.POST("/:id/metadata-tasks/retry", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataSync), s.service.RetryMetadataTasks)
			instances.GET("/:id/databases", s.authMiddleware.RequireMenuPermission(permDatabaseInstanceView), s.service.ListDatabases)
			instances.GET("/:id/database-inventory", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.service.PostgreSQLDatabaseInventory)
			instances.POST("/:id/databases/refresh", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataSync), s.service.RefreshDatabases)
			instances.GET("/:id/browse", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataView), s.service.BrowsePostgreSQL)
			instances.GET("/:id/browse/detail", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataView), s.service.PostgreSQLObjectDetail)
			instances.GET("/:id/schemas", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataView), s.service.ListSchemas)
			instances.GET("/:id/tables", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataView), s.service.ListTables)
			instances.GET("/:id/columns", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataView), s.service.ListColumns)
			instances.GET("/:id/indexes", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataView), s.service.ListIndexes)
			instances.GET("/:id/table-relations", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataView), s.service.ListTableRelations)
			instances.GET("/:id/ddl", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataView), s.service.GetTableDDL)
			instances.GET("/:id/dictionary/export", s.authMiddleware.RequireMenuPermission(permDatabaseMetadataExport), s.service.ExportTableDictionary)
			instances.GET("/:id/metrics", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.service.GetDiagnosisMetrics)
			instances.GET("/:id/performance", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.service.GetInstancePerformance)
			instances.PUT("/:id/performance", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.authMiddleware.RequireMenuPermission(permDatabaseInstanceUpdate), s.service.ConfigureInstancePerformance)
			instances.GET("/:id/performance/agents", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.authMiddleware.RequireMenuPermission(permDatabaseInstanceUpdate), s.service.ListInstancePerformanceAgents)
			instances.POST("/:id/performance/agent-trial", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.authMiddleware.RequireMenuPermission(permDatabaseInstanceUpdate), s.service.StartInstancePerformanceAgentTrial)
			instances.GET("/:id/mysql-performance", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.service.GetMySQLPerformance)
			instances.PUT("/:id/mysql-performance", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.authMiddleware.RequireMenuPermission(permDatabaseInstanceUpdate), s.service.ConfigureMySQLPerformance)
			instances.GET("/:id/sessions", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.service.ListDiagnosisSessions)
			instances.GET("/:id/slow-queries", s.authMiddleware.RequireMenuPermission(permDatabaseDiagnosisView), s.service.ListSlowQueries)
			instances.GET("/:id/topology", s.authMiddleware.RequireMenuPermission(permDatabaseTopologyView), s.service.GetTopology)
			instances.GET("/:id/replicas", s.authMiddleware.RequireMenuPermission(permDatabaseReplicaView), s.service.ListInstanceReplicas)
			instances.GET("/:id/replication-status", s.authMiddleware.RequireMenuPermission(permDatabaseReplicaView), s.service.GetInstanceReplicationStatus)
			instances.POST("/:id/replication-check", s.authMiddleware.RequireMenuPermission(permDatabaseReplicaCheck), s.service.CheckInstanceReplication)
			instances.GET("/:id/capacity-trend", s.authMiddleware.RequireMenuPermission(permDatabaseCapacityView), s.service.GetCapacityTrend)
			instances.POST("/:id/capacity-snapshots", s.authMiddleware.RequireMenuPermission(permDatabaseCapacityCollect), s.service.CollectCapacitySnapshot)
			instances.POST("/:id/query/format", s.authMiddleware.RequireMenuPermission(permDatabaseQueryExecute), s.service.FormatQuerySQL)
			instances.POST("/:id/query/write/validate", s.authMiddleware.RequireMenuPermission(permDatabaseQueryWrite), s.service.ValidateWriteQuery)
			instances.POST("/:id/query/write/explain", s.authMiddleware.RequireMenuPermission(permDatabaseQueryWritePlan), s.service.ExplainWriteQuery)
			instances.POST("/:id/query/write", s.authMiddleware.RequireMenuPermission(permDatabaseQueryWrite), s.service.ExecuteWriteQuery)
			instances.POST("/:id/query/ddl/validate", s.authMiddleware.RequireMenuPermission(permDatabaseQueryDDL), s.service.ValidateDDLQuery)
			instances.POST("/:id/query/ddl", s.authMiddleware.RequireMenuPermission(permDatabaseQueryDDL), s.service.ExecuteDDLQuery)
			instances.POST("/:id/query", s.authMiddleware.RequireMenuPermission(permDatabaseQueryExecute), s.service.ExecuteQuery)
			instances.POST("/:id/query/explain", s.authMiddleware.RequireMenuPermission(permDatabaseQueryExplain), s.service.ExplainQuery)
			instances.POST("/:id/query/export", s.authMiddleware.RequireMenuPermission(permDatabaseQueryExport), s.service.ExportQueryResult)
		}
	}
}

func (s *HTTPServer) RegisterPublicRoutes(r *gin.RouterGroup, authenticate func(context.Context, string) (uint, error)) {
	s.service.RegisterInstancePerformanceAgentRoutes(r, authenticate)
}
