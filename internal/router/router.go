/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package router

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "github.com/LeonYoah/stx/docs"
	"github.com/LeonYoah/stx/internal/apps/admin"
	"github.com/LeonYoah/stx/internal/apps/agent"
	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/apps/capability"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	"github.com/LeonYoah/stx/internal/apps/dashboard"
	"github.com/LeonYoah/stx/internal/apps/diagnostics"
	"github.com/LeonYoah/stx/internal/apps/discovery"
	"github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/health"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/apps/javaruntime"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/LeonYoah/stx/internal/apps/oauth"
	"github.com/LeonYoah/stx/internal/apps/plugin"
	"github.com/LeonYoah/stx/internal/apps/retention"
	"github.com/LeonYoah/stx/internal/apps/selfupgrade"
	"github.com/LeonYoah/stx/internal/apps/stupgrade"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/apps/userwrite"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	grpcServer "github.com/LeonYoah/stx/internal/grpc"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/otel_trace"
	"github.com/LeonYoah/stx/internal/pkg/controlplaneurl"
	"github.com/LeonYoah/stx/internal/pkg/debugpprof"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/selfmetrics"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	pb "github.com/LeonYoah/stx/internal/proto/agent"
	"github.com/LeonYoah/stx/internal/seatunnel"
	"github.com/LeonYoah/stx/internal/session"
	"github.com/LeonYoah/stx/internal/tlsbootstrap"
	"github.com/LeonYoah/stx/internal/version"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	promcollectors "github.com/prometheus/client_golang/prometheus/collectors"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.uber.org/zap"
)

func Serve() {
	auth.OnUserBound = audit.BindOperator
	ctx, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()

	otel_trace.Init()
	defer otel_trace.Shutdown(ctx)

	if config.Config.App.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	if err := db.InitDatabase(); err != nil {
		logger.Error(ctx, "failed to initialize database", zap.Error(err))
		_ = logger.Sync()
		os.Exit(1)
	}

	var agentManager *agent.Manager
	self := selfmetrics.New(version.Version, func() float64 {
		if agentManager == nil {
			return 0
		}
		return float64(len(agentManager.ListAgents()))
	})
	db.SetQueryObserver(func(ev db.QueryEvent) {
		self.RecordDBQueryEvent(selfmetrics.DBQueryEvent{
			Elapsed:   ev.Elapsed,
			Err:       ev.Err,
			Slow:      ev.Slow,
			Rows:      ev.Rows,
			Op:        ev.Op,
			SQL:       ev.SQL,
			RequestID: ev.RequestID,
			Timestamp: ev.Timestamp,
		})
	})

	if leftovers := config.LegacyObservabilitySections(); len(leftovers) > 0 {
		logger.WarnF(ctx, "deprecated external monitoring sections [%s] detected; they no longer take effect, please remove them from the config file", strings.Join(leftovers, ", "))
	}

	if config.Config.Observability.Enabled {
		embedOpts, err := embedts.OptionsFromObservability(ctx, config.Config.Observability)
		if err == nil {
			err = embedts.Start(ctx, embedOpts)
		}
		if err != nil {
			logger.ErrorF(ctx, "embedded tsdb failed to start, observability queries will degrade: %v", err)
		} else {

			selfCollectors := self.Collectors()
			if globalDB := db.GetGlobalDB(); globalDB != nil {
				for _, target := range db.DBStatsTargets(globalDB) {
					selfCollectors = append(selfCollectors, promcollectors.NewDBStatsCollector(target.DB, target.Name))
				}
			}
			if rerr := embedts.RegisterSelfCollectors(selfCollectors...); rerr != nil {
				logger.WarnF(ctx, "failed to register platform self collectors: %v", rerr)
			}
		}

		go func() {
			<-ctx.Done()
			_ = embedts.Close()
		}()
		defer func() { _ = embedts.Close() }()
	}

	var grpcSrv *grpcServer.Server
	if config.IsGRPCEnabled() {

		if _, err := tlsbootstrap.EnsureGRPCTLS(tlsbootstrap.Options{}); err != nil {
			logger.Warn(ctx, "failed to bootstrap gRPC TLS, continuing with current config", zap.Error(err))
		}
		grpcSrv, agentManager = initGRPCServer(ctx, self)
		if grpcSrv != nil {
			defer grpcSrv.Stop()
		}
		if agentManager != nil {
			defer agentManager.Stop()
		}
	} else {
		logger.Info(ctx, "gRPC server is disabled")
	}

	r := gin.New()

	if err := session.InitSessionStore(); err != nil {
		logger.Error(ctx, "failed to initialize session store", zap.Error(err))
		_ = logger.Sync()
		os.Exit(1)
	}
	r.Use(sessions.Sessions(config.Config.App.SessionCookieName, session.GinStore))

	oauth.InitOAuthProviders()

	r.Use(otelgin.Middleware(config.Config.App.AppName), self.GinMiddleware(), loggerMiddleware(), recoveryMiddleware(self.RecordHTTPPanic), localeMiddleware())

	apiGroup := r.Group(config.Config.App.APIPrefix)
	{
		if config.Config.App.Env == "development" {

			apiGroup.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
		}

		apiV1Router := apiGroup.Group("/v1")
		{

			auditRepo := audit.NewRepository(db.GetDB(context.Background()))
			executionRepo := execution.NewRepository(db.GetDB(context.Background()))
			executionProviders := execution.NewProviderRegistry()
			executionService := execution.NewService(executionRepo, executionProviders)
			executionService.SetAuditRepository(auditRepo)
			userWriteHandler := userwrite.NewHandler(executionService, auditRepo)

			apiV1Router.GET("/health", health.Health)
			apiV1Router.GET("/health/ready", health.Ready)

			apiV1Router.GET("/version", capability.Version)

			apiV1Router.POST("/auth/login", auth.Login)
			apiV1Router.POST("/auth/logout", auth.LoginRequired(), auth.Logout)
			apiV1Router.GET("/auth/user-info", auth.LoginRequired(), auth.GetUserInfo)
			apiV1Router.PUT("/auth/profile", auth.LoginRequired(), userWriteHandler.UpdateProfile)
			apiV1Router.POST("/auth/cli/login", auth.CLIClientRequired(), auth.CLILogin)
			apiV1Router.POST("/auth/cli/logout", auth.CLIAuthRequired(), auth.CLILogout)
			apiV1Router.GET("/auth/cli/whoami", auth.CLIAuthRequired(), auth.CLIWhoAmI)
			apiV1Router.GET("/capabilities", auth.CLIAuthRequired(), capability.List)

			debugPprofRouter := apiV1Router.Group("/debug/pprof")
			debugPprofRouter.Use(auth.LoginRequired(), admin.LoginAdminRequired())
			debugPprofRouter.GET("/:name", debugPprofHandler)

			apiV1Router.GET("/oauth/providers", oauth.GetEnabledProvidersHandler)
			apiV1Router.GET("/oauth/login", oauth.GetLoginURL)
			apiV1Router.POST("/oauth/callback", oauth.Callback)

			retentionService := retention.NewService(db.GetDB(context.Background()))
			retentionService.StartRuntime(ctx)
			adminRouter := apiV1Router.Group("/admin")
			adminRouter.Use(auth.LoginRequired(), admin.LoginAdminRequired())
			{

				userAdminRouter := adminRouter.Group("/users")
				{
					userAdminRouter.GET("", admin.ListUsersHandler)
					userAdminRouter.POST("", userWriteHandler.CreateUser)
					userAdminRouter.GET("/:id", admin.GetUserHandler)
					userAdminRouter.PUT("/:id", userWriteHandler.UpdateUser)
					userAdminRouter.DELETE("/:id", userWriteHandler.DeleteUser)
				}
				retentionHandler := retention.NewHandler(retentionService, executionService, auditRepo)
				adminRouter.GET("/retention-settings", retentionHandler.GetSettings)
				adminRouter.PUT("/retention-settings", retentionHandler.PutSettings)
				tokenAdminRouter := adminRouter.Group("/cli-tokens")
				{
					tokenAdminRouter.GET("", admin.ListCLITokensHandler)
					tokenAdminRouter.POST("", userWriteHandler.CreateCLIToken)
					tokenAdminRouter.POST("/:id/revoke", userWriteHandler.RevokeCLIToken)
				}
			}

			hostRepo := host.NewRepository(db.GetDB(context.Background()))
			clusterRepo := cluster.NewRepository(db.GetDB(context.Background()))

			executionHandler := execution.NewHandler(executionService)
			executionRouter := apiV1Router.Group("/executions")
			executionRouter.Use(auth.LoginRequired())
			{
				executionRouter.GET("/:id", executionHandler.Get)
				executionRouter.GET("/:id/wait", executionHandler.Wait)
				executionRouter.POST("/:id/cancel", executionHandler.Cancel)
			}

			hostService := host.NewService(hostRepo, clusterRepo, &host.ServiceConfig{
				HeartbeatTimeout: time.Duration(config.Config.GRPC.HeartbeatTimeout) * time.Second,
				ControlPlaneAddr: config.GetExternalURL(),
				PublicURL:        config.GetPublicURL(),
				GRPCPort:         config.GetGRPCPort(),
				GRPCExternalAddr: config.GetGRPCExternalAddr(),
			})
			if extURL := config.GetExternalURL(); extURL == "" {
				logger.Info(context.Background(), "app.external_url is empty; using automatic runtime endpoint detection (set STX_EXTERNAL_URL or confirm in Web UI for remote hosts and async callbacks)")
			} else if controlplaneurl.IsLoopbackURL(extURL) {
				logger.WarnF(context.Background(), "app.external_url is set to loopback (%s); remote hosts and containers cannot reach it; set STX_EXTERNAL_URL or confirm in Web UI", extURL)
			}
			hostHandler := host.NewHandler(hostService, auditRepo)
			hostHandler.SetExecutionService(executionService)

			k8sClientManager := k8s.NewClientManager(host.K8sCredentialsLoaderFromRepository(hostRepo))
			hostHandler.SetK8sClientManager(k8sClientManager)
			hostService.StartK8sProbeLoop(context.Background(), k8sClientManager, time.Minute)

			localRuntime := k8s.DetectLocalRuntime()
			if localRuntime.InPod && localRuntime.AutoRegister {
				go func() {
					registerCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					registeredHost, err := hostService.EnsureLocalCluster(registerCtx, false)
					if err != nil {
						logger.WarnF(registerCtx, "[API] auto-register local cluster failed: %v", err)
						return
					}
					if registeredHost != nil {
						logger.InfoF(registerCtx, "[API] auto-registered local cluster host: %s (id=%d)", registeredHost.Name, registeredHost.ID)
					}
				}()
			}

			k8sJarLoader := func(epoch string) ([]byte, error) {
				path := filepath.Join("lib", seatunnel.STXJavaProxyJarFileName(epoch))
				data, err := os.ReadFile(path)
				if err != nil {
					return nil, fmt.Errorf("read java proxy jar %s: %w", path, err)
				}
				return data, nil
			}
			k8sPreviewSinkJarLoader := func(clusterVersion string) ([]byte, error) {
				dirs := make([]string, 0, 5)
				if exePath, exeErr := os.Executable(); exeErr == nil {
					dirs = append(dirs, filepath.Join(filepath.Dir(exePath), "lib"))
				}
				dirs = append(dirs, "lib", "/opt/stx/lib", "/opt/stx/default-lib", "./default-lib")
				candidates := seatunnel.PreviewSinkJarCandidates(clusterVersion)
				var lastErr error
				for _, fileName := range candidates {
					for _, dir := range dirs {
						candidate := filepath.Join(dir, fileName)
						data, readErr := os.ReadFile(candidate)
						if readErr == nil && len(data) > 0 {
							return data, nil
						}
						if readErr != nil && !os.IsNotExist(readErr) {
							lastErr = readErr
						}
					}
				}
				if lastErr != nil {
					return nil, fmt.Errorf("read preview sink jar (%v): %w", candidates, lastErr)
				}
				return nil, fmt.Errorf("preview sink jar (%v) not found in lib dirs", candidates)
			}
			k8sHostTypeChecker := func(ctx context.Context, hostID uint) (bool, error) {
				h, err := hostRepo.GetByID(ctx, hostID)
				if err != nil {
					return false, err
				}
				if h == nil {
					return false, nil
				}
				return h.HostType == host.HostTypeKubernetes, nil
			}

			hostRouter := apiV1Router.Group("/hosts")
			hostRouter.Use(auth.LoginRequired())
			{
				hostRouter.POST("", hostHandler.CreateHost)
				hostRouter.GET("", hostHandler.ListHosts)
				hostRouter.GET("/:id", hostHandler.GetHost)
				hostRouter.PUT("/:id", hostHandler.UpdateHost)
				hostRouter.DELETE("/:id", hostHandler.DeleteHost)
				hostRouter.GET("/:id/install-command", hostHandler.GetInstallCommand)
				hostRouter.POST("/k8s/test-connection", hostHandler.TestK8sDraftConnection)
				hostRouter.POST("/k8s/inspect-kubeconfig", hostHandler.InspectK8sKubeconfig)
				hostRouter.GET("/k8s/local", hostHandler.GetLocalCluster)
				hostRouter.POST("/k8s/local", hostHandler.RegisterLocalCluster)
				hostRouter.GET("/agent-endpoint", hostHandler.GetAgentEndpoint)
				hostRouter.PUT("/agent-endpoint", admin.LoginAdminRequired(), hostHandler.UpdateAgentEndpoint)
				hostRouter.POST("/:id/test-connection", hostHandler.TestK8sConnection)
				hostRouter.GET("/:id/k8s/namespaces", hostHandler.ListK8sNamespaces)
				hostRouter.GET("/:id/k8s/namespaces/:namespace/objects", hostHandler.ListK8sNamespaceObjects)
				hostRouter.GET("/:id/k8s/node-scheduling", hostHandler.GetK8sNodeScheduling)
				hostRouter.GET("/:id/k8s/discover", hostHandler.DiscoverK8sSeaTunnelClusters)
			}

			overviewService := dashboard.NewOverviewService(hostRepo, clusterRepo, auditRepo, time.Duration(config.Config.GRPC.HeartbeatTimeout)*time.Second, hostService.GetProcessStartedAt())
			overviewHandler := dashboard.NewOverviewHandler(overviewService)

			overviewRouter := apiV1Router.Group("/dashboard/overview")
			overviewRouter.Use(auth.LoginRequired())
			{
				overviewRouter.GET("", overviewHandler.GetOverviewData)
				overviewRouter.GET("/stats", overviewHandler.GetOverviewStats)
				overviewRouter.GET("/clusters", overviewHandler.GetClusterSummaries)
				overviewRouter.GET("/hosts", overviewHandler.GetHostSummaries)
				overviewRouter.GET("/activities", overviewHandler.GetRecentActivities)
			}

			clusterService := cluster.NewService(clusterRepo, hostService, &cluster.ServiceConfig{
				HeartbeatTimeout:     time.Duration(config.Config.GRPC.HeartbeatTimeout) * time.Second,
				AssetBaseURLProvider: hostService.ResolveAgentAssetBaseURL,
			})
			clusterService.SetK8sDependencies(k8sClientManager, k8sJarLoader, k8sHostTypeChecker)
			clusterService.SetK8sPreviewSinkJarLoader(k8sPreviewSinkJarLoader)
			hostHandler.SetAdoptedK8sWorkloadLookup(func(ctx context.Context, hostID uint, namespace string) (map[string]host.AdoptedRef, error) {
				workloads, err := clusterService.AdoptedK8sWorkloads(ctx, hostID, namespace)
				if err != nil {
					return nil, err
				}
				refs := make(map[string]host.AdoptedRef, len(workloads))
				for name, item := range workloads {
					refs[name] = host.AdoptedRef{ID: item.ID, Name: item.Name}
				}
				return refs, nil
			})
			clusterService.StartEphemeralClusterCleaner(ctx)
			go func() {
				timer := time.NewTimer(2 * time.Second)
				defer timer.Stop()
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
				reconcileCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
				defer cancel()
				updated, skipped, failed, err := clusterService.ReconcileManagedK8sJavaProxies(reconcileCtx)
				if err != nil {
					logger.WarnF(reconcileCtx, "[API] startup k8s java proxy reconcile failed: updated=%d skipped=%d failed=%d err=%v", updated, skipped, failed, err)
				} else if failed > 0 {
					logger.WarnF(reconcileCtx, "[API] startup k8s java proxy reconcile finished with failures: updated=%d skipped=%d failed=%d", updated, skipped, failed)
				} else {
					logger.InfoF(reconcileCtx, "[API] startup k8s java proxy reconcile finished: updated=%d skipped=%d failed=%d", updated, skipped, failed)
				}
				psUpdated, psSkipped, psFailed, psErr := clusterService.ReconcileManagedK8sPreviewSinks(reconcileCtx)
				if psErr != nil {
					logger.WarnF(reconcileCtx, "[API] startup k8s preview sink reconcile failed: updated=%d skipped=%d failed=%d err=%v", psUpdated, psSkipped, psFailed, psErr)
					return
				}
				if psFailed > 0 {
					logger.WarnF(reconcileCtx, "[API] startup k8s preview sink reconcile finished with failures: updated=%d skipped=%d failed=%d", psUpdated, psSkipped, psFailed)
					return
				}
				logger.InfoF(reconcileCtx, "[API] startup k8s preview sink reconcile finished: updated=%d skipped=%d failed=%d", psUpdated, psSkipped, psFailed)
			}()
			bindEngineLocationLookup(clusterService)
			overviewService.SetClusterStatusProvider(clusterService)

			if agentManager != nil {
				clusterService.SetAgentCommandSender(&agentCommandSenderAdapter{manager: agentManager, auditRepo: auditRepo})
				clusterService.SetConfigAgentClient(&configAgentClientAdapter{
					manager:     agentManager,
					hostService: hostService,
				})
				logger.Debug(ctx, "agent command sender wired into cluster service")
			}

			clusterHandler := cluster.NewHandler(clusterService, auditRepo)
			clusterHandler.SetExecutionService(executionService)

			scaleService := cluster.NewScaleService(clusterService, cluster.NewScaleRepository(db.GetDB(context.Background())))
			scaleService.SetExecutionService(executionService)
			if recovered, err := scaleService.RecoverInterruptedOperations(ctx); err != nil {
				logger.Warn(ctx, "failed to mark interrupted scaling operations", zap.Error(err))
			} else if recovered > 0 {
				logger.Info(ctx, "marked scaling operations interrupted by restart as failed", zap.Int("recovered", recovered))
			}
			scaleHandler := cluster.NewScaleHandler(scaleService, auditRepo)

			clusterRouter := apiV1Router.Group("/clusters")
			clusterRouter.Use(auth.LoginRequired())
			{

				clusterRouter.POST("", clusterHandler.CreateCluster)
				clusterRouter.POST("/kubernetes", clusterHandler.CreateKubernetesCluster)
				clusterRouter.POST("/kubernetes/application-templates", clusterHandler.CreateK8sApplicationTemplateHandler)

				clusterRouter.POST("/k8s/precheck", clusterHandler.K8sPrecheckHandler)
				clusterRouter.POST("/k8s/application-precheck", clusterHandler.K8sApplicationPrecheckHandler)
				clusterRouter.POST("/k8s/ephemeral/cleanup", clusterHandler.CleanupEphemeralAppClustersHandler)
				clusterRouter.PUT("/:id/k8s/application-template", clusterHandler.UpdateK8sApplicationTemplateHandler)
				clusterRouter.GET("/:id/k8s/config-defaults", clusterHandler.GetK8sConfigDefaultsHandler)
				clusterRouter.GET("/:id/k8s/applications", clusterHandler.ListK8sApplicationsHandler)
				clusterRouter.POST("/:id/k8s/scale", clusterHandler.ScaleK8s)
				clusterRouter.POST("/:id/k8s/rollout-restart", clusterHandler.RolloutRestartK8s)
				clusterRouter.POST("/:id/k8s/upgrade-image", clusterHandler.UpgradeK8sImage)
				clusterRouter.GET("/:id/k8s/workload-spec", clusterHandler.GetK8sWorkloadSpecHandler)
				clusterRouter.PUT("/:id/k8s/workload-spec", clusterHandler.UpdateK8sWorkloadSpecHandler)
				clusterRouter.GET("/:id/k8s/pods", clusterHandler.GetK8sPodsHandler)
				clusterRouter.GET("/:id/k8s/pods/:pod/logs", clusterHandler.GetK8sPodLogsHandler)
				clusterRouter.GET("/:id/k8s/pods/:pod/logs/download", clusterHandler.DownloadK8sPodLogsHandler)
				clusterRouter.DELETE("/:id/k8s/pods/:pod", clusterHandler.DeleteK8sPodHandler)
				clusterRouter.POST("/:id/k8s/java-proxy/retry", clusterHandler.RetryK8sJavaProxy)
				clusterRouter.GET("/:id/k8s/configmap", clusterHandler.GetK8sConfigMap)
				clusterRouter.PUT("/:id/k8s/configmap/:file", clusterHandler.UpdateK8sConfigMapFile)
				clusterRouter.POST("/:id/k8s/configmap/reset", clusterHandler.ResetK8sAppConfigMapFileHandler)
				clusterRouter.GET("", clusterHandler.ListClusters)
				clusterRouter.GET("/:id", clusterHandler.GetCluster)
				clusterRouter.PUT("/:id", clusterHandler.UpdateCluster)
				clusterRouter.DELETE("/:id", clusterHandler.DeleteCluster)

				clusterRouter.POST("/:id/nodes", clusterHandler.AddNode)
				clusterRouter.POST("/:id/nodes/batch", clusterHandler.AddNodes)
				clusterRouter.GET("/:id/nodes", clusterHandler.GetNodes)
				clusterRouter.PUT("/:id/nodes/:nodeId", clusterHandler.UpdateNode)
				clusterRouter.DELETE("/:id/nodes/:nodeId", clusterHandler.RemoveNode)
				clusterRouter.POST("/:id/nodes/precheck", clusterHandler.PrecheckNode)

				clusterRouter.POST("/:id/scale-out/plan", scaleHandler.PlanScaleOut)
				clusterRouter.POST("/:id/scale-out", scaleHandler.ScaleOut)
				clusterRouter.POST("/:id/nodes/:nodeId/scale-in/plan", scaleHandler.PlanScaleIn)
				clusterRouter.POST("/:id/nodes/:nodeId/scale-in", scaleHandler.ScaleIn)
				clusterRouter.GET("/:id/scale-operations", scaleHandler.ListScaleOperations)
				clusterRouter.GET("/:id/scale-operations/:opId", scaleHandler.GetScaleOperation)
				clusterRouter.POST("/:id/scale-operations/:opId/retry", scaleHandler.RetryScaleOperation)

				clusterRouter.POST("/:id/nodes/:nodeId/start", clusterHandler.StartNode)
				clusterRouter.POST("/:id/nodes/:nodeId/stop", clusterHandler.StopNode)
				clusterRouter.POST("/:id/nodes/:nodeId/restart", clusterHandler.RestartNode)
				clusterRouter.GET("/:id/logs/search", clusterHandler.SearchClusterNodeLogs)
				clusterRouter.GET("/:id/nodes/:nodeId/logs", clusterHandler.GetNodeLogs)
				clusterRouter.GET("/:id/nodes/:nodeId/logs/download", clusterHandler.DownloadNodeLogs)
				clusterRouter.GET("/:id/nodes/:nodeId/java-runtime", clusterHandler.GetNodeJavaRuntime)

				clusterRouter.POST("/:id/start", clusterHandler.StartCluster)
				clusterRouter.POST("/:id/stop", clusterHandler.StopCluster)
				clusterRouter.POST("/:id/restart", clusterHandler.RestartCluster)
				clusterRouter.GET("/:id/status", clusterHandler.GetClusterStatus)
				clusterRouter.GET("/:id/stx-java-proxy/status", clusterHandler.GetSTXJavaProxyStatus)
				clusterRouter.GET("/:id/stx-java-proxy/logs", clusterHandler.PreviewSTXJavaProxyServiceLog)
				clusterRouter.POST("/:id/stx-java-proxy/start", clusterHandler.StartSTXJavaProxy)
				clusterRouter.POST("/:id/stx-java-proxy/stop", clusterHandler.StopSTXJavaProxy)
				clusterRouter.POST("/:id/stx-java-proxy/restart", clusterHandler.RestartSTXJavaProxy)
				clusterRouter.PUT("/:id/stx-java-proxy/config", clusterHandler.UpdateSTXJavaProxyConfig)
				clusterRouter.GET("/:id/runtime-storage", clusterHandler.GetRuntimeStorage)
				clusterRouter.POST("/:id/runtime-storage/:kind/validate", clusterHandler.ValidateRuntimeStorage)
				clusterRouter.POST("/:id/runtime-storage/:kind/apply", clusterHandler.ApplyRuntimeStorage)
				clusterRouter.POST("/:id/log-mode", clusterHandler.SwitchJobLogMode)
				clusterRouter.POST("/:id/runtime-storage/:kind/list", clusterHandler.ListRuntimeStorage)
				clusterRouter.POST("/:id/runtime-storage/:kind/preview", clusterHandler.PreviewRuntimeStorage)
				clusterRouter.POST("/:id/runtime-storage/checkpoint/inspect", clusterHandler.InspectCheckpointRuntimeStorage)
				clusterRouter.POST("/:id/runtime-storage/imap/inspect", clusterHandler.InspectIMAPRuntimeStorage)
				clusterRouter.POST("/:id/runtime-storage/imap/cleanup", clusterHandler.CleanupIMAPStorage)
				clusterRouter.GET("/:id/webui-endpoints", clusterHandler.GetWebUIEndpoints)
				clusterRouter.Any("/:id/webui", clusterHandler.ProxyWebUI)
				clusterRouter.Any("/:id/webui/*proxyPath", clusterHandler.ProxyWebUI)
			}

			monitorRepo := monitor.NewRepository(db.GetDB(context.Background()))
			monitorService := monitor.NewService(monitorRepo)

			monitorService.SetClusterCapabilityResolver(func(ctx context.Context, clusterID uint) (infra.Capabilities, bool) {
				c, err := clusterService.Get(ctx, clusterID)
				if err != nil || c == nil {
					return infra.Capabilities{}, false
				}
				return c.Capabilities(), true
			})
			if agentManager != nil {
				monitorService.SetNodeProvider(&monitorClusterNodeProviderAdapter{
					clusterService: clusterService,
					hostService:    hostService,
				})
				monitorService.SetConfigSender(&monitorAgentConfigSenderAdapter{
					manager: agentManager,
				})
				logger.Debug(ctx, "node provider and config sender wired into monitor service")
			}

			clusterService.SetOnBeforeClusterDelete(func(ctx context.Context, clusterID uint) {
				monitorService.PushDisableConfigForCluster(ctx, clusterID)
				_ = monitorService.DeleteConfig(ctx, clusterID)
				_ = monitorService.DeleteClusterEvents(ctx, clusterID)
			})

			monitorHandler := monitor.NewHandler(monitorService)

			clusterRouter.GET("/:id/monitor-config", monitorHandler.GetMonitorConfig)
			clusterRouter.PUT("/:id/monitor-config", monitorHandler.UpdateMonitorConfig)
			clusterRouter.GET("/:id/events", monitorHandler.ListProcessEvents)
			clusterRouter.GET("/:id/events/stats", monitorHandler.GetEventStats)

			monitoringRepo := monitoringapp.NewRepository(db.GetDB(context.Background()))
			monitoringService := monitoringapp.NewService(clusterService, monitorService, monitoringRepo)
			monitoringService.SetSelfMetrics(self)
			retentionService.SetLocalAlertGuard(monitoringService.UnresolvedLocalAlertEventIDs)
			monitorService.SetOnEventRecorded(monitoringService.DispatchAlertPolicyEvent)

			monitoringService.SetPlatformHostLister(hostService)
			monitoringService.SetK8sClientManager(k8sClientManager)
			monitoringService.StartNodeHealthEvaluator(ctx)
			clusterHandler.SetOnOperationExecuted(func(ctx context.Context, event *cluster.OperationEvent) error {
				if event == nil {
					return nil
				}
				var processEventType monitor.ProcessEventType
				switch {
				case event.NodeID > 0 && event.Operation == cluster.OperationStop:
					processEventType = monitor.EventTypeNodeStopRequested
				case event.NodeID > 0 && event.Operation == cluster.OperationRestart:

					if event.Success {
						processEventType = monitor.EventTypeNodeRestartRequested
					} else {
						processEventType = monitor.EventTypeRestartFailed
					}
				case event.Operation == cluster.OperationRestart:
					if event.Success {
						processEventType = monitor.EventTypeClusterRestartRequested
					} else {
						processEventType = monitor.EventTypeRestartFailed
					}
				default:
					return nil
				}

				ctx = context.WithoutCancel(ctx)
				details := map[string]string{
					"trigger":   event.Trigger,
					"operator":  event.Operator,
					"success":   fmt.Sprintf("%t", event.Success),
					"message":   event.Message,
					"scope":     "cluster",
					"operation": string(event.Operation),
				}
				if strings.TrimSpace(event.ClusterName) != "" {
					details["cluster_name"] = strings.TrimSpace(event.ClusterName)
				}
				if event.NodeID > 0 {
					details["scope"] = "node"
					details["node_id"] = strconv.FormatUint(uint64(event.NodeID), 10)
				}
				if event.HostID > 0 {
					details["host_id"] = strconv.FormatUint(uint64(event.HostID), 10)
				}
				if strings.TrimSpace(event.HostName) != "" {
					details["host_name"] = strings.TrimSpace(event.HostName)
				}
				if strings.TrimSpace(event.HostIP) != "" {
					details["host_ip"] = strings.TrimSpace(event.HostIP)
				}
				if strings.TrimSpace(event.Role) != "" {
					details["role"] = strings.TrimSpace(event.Role)
				}
				detailsJSON, _ := json.Marshal(details)
				processName := strings.TrimSpace(event.ClusterName)
				if event.NodeID > 0 {
					processName = strings.TrimSpace(event.HostName)
				}
				if processName == "" && event.NodeID > 0 {
					processName = fmt.Sprintf("node %d", event.NodeID)
				}
				if processName == "" {
					processName = "cluster restart"
				}
				return monitorService.RecordEvent(ctx, &monitor.ProcessEvent{
					ClusterID:   event.ClusterID,
					NodeID:      event.NodeID,
					HostID:      event.HostID,
					EventType:   processEventType,
					ProcessName: processName,
					Role:        strings.TrimSpace(event.Role),
					Details:     string(detailsJSON),
				})
			})
			monitoringHandler := monitoringapp.NewHandler(monitoringService)
			monitoringHandler.SetWriteDependencies(executionService, auditRepo)
			diagnosticsService := diagnostics.NewService(clusterService, monitorService, monitoringService)
			diagnosticsService.SetDefaultRetentionDaysProvider(retentionService.DefaultDays)
			diagnosticsService.SetHostReader(hostService)
			diagnosticsService.SetAuditRepository(auditRepo)
			diagnosticsService.SetAgentCommandSender(&agentCommandSenderAdapter{manager: agentManager, auditRepo: auditRepo})
			diagnosticsService.SetExecutionService(executionService)
			diagnosticsService.SetK8sClientManager(k8sClientManager)
			executionProviders.Register("diagnostics", diagnosticsService)
			diagnosticsService.ReconcileInterruptedDiagnostics(ctx, time.Now())
			diagnosticsService.StartAutoPolicyRuntime(ctx)
			diagnosticsService.WarnOnInvalidAutoPolicies(ctx)
			k8sErrorCollector := diagnostics.NewK8sErrorLogCollector(diagnosticsService, k8sClientManager)
			k8sErrorCollector.Start(ctx)
			defer k8sErrorCollector.Stop()
			diagnosticsHandler := diagnostics.NewHandler(diagnosticsService)
			diagnosticsHandler.SetAuditRepository(auditRepo)

			if config.Config.Observability.Enabled && embedts.Ready() {
				scrapeOpts, err := embedts.ScrapeOptionsFromObservability(config.Config.Observability)
				if err == nil {
					err = embedts.StartScraper(ctx, embedts.MetricsTargetProviderFunc(monitoringService.ScrapeTargets), scrapeOpts)
				}
				if err != nil {
					logger.ErrorF(ctx, "embedded scrape loop failed to start, SeaTunnel metrics will not be collected: %v", err)
				}

				if err := monitoringService.StartMetricEvaluator(ctx); err != nil {
					logger.ErrorF(ctx, "embedded alert evaluator failed to start, metric alerts will not be evaluated: %v", err)
				}

			}

			k8sResourceCollector := monitoringapp.NewK8sResourceCollector(monitoringService)
			k8sResourceCollector.Start(ctx)
			defer k8sResourceCollector.Stop()
			monitoringHandler.SetK8sResourceCollector(k8sResourceCollector)

			monitoringRouter := apiV1Router.Group("/monitoring")
			monitoringRouter.Use(auth.LoginRequired())
			monitoringRouter.Use(monitoringAuditMiddleware(auditRepo))
			{
				monitoringRouter.GET("/overview", monitoringHandler.GetOverview)
				monitoringRouter.GET("/clusters/:id/overview", monitoringHandler.GetClusterOverview)
				monitoringRouter.GET("/clusters/:id/k8s-resources", monitoringHandler.GetClusterK8sResources)
				monitoringRouter.GET("/alert-policies", monitoringHandler.ListAlertPolicies)
				monitoringRouter.GET("/alert-policies/:id/executions", monitoringHandler.ListAlertPolicyExecutions)
				monitoringRouter.POST("/alert-policies", monitoringHandler.CreateAlertPolicy)
				monitoringRouter.PUT("/alert-policies/:id", monitoringHandler.UpdateAlertPolicy)
				monitoringRouter.DELETE("/alert-policies/:id", monitoringHandler.DeleteAlertPolicy)
				monitoringRouter.GET("/alert-instances", monitoringHandler.ListAlertInstances)
				monitoringRouter.GET("/remote-alerts", monitoringHandler.ListRemoteAlerts)
				monitoringRouter.POST("/alert-instances/:id/ack", monitoringHandler.AcknowledgeAlertInstance)
				monitoringRouter.POST("/alert-instances/:id/silence", monitoringHandler.SilenceAlertInstance)
				monitoringRouter.POST("/alert-instances/:id/close", monitoringHandler.CloseAlertInstance)
				monitoringRouter.POST("/alert-instances/batch-delete", monitoringHandler.BatchDeleteAlertInstances)
				monitoringRouter.GET("/cluster-rules", monitoringHandler.ListClusterRuleViews)
				monitoringRouter.GET("/cluster-rules/:key", monitoringHandler.GetClusterRuleView)
				monitoringRouter.PUT("/cluster-rules/:key", monitoringHandler.PutClusterRule)
				monitoringRouter.DELETE("/cluster-rules/:key", monitoringHandler.DeleteClusterRule)
				monitoringRouter.PUT("/cluster-rules/:key/environments/:env", monitoringHandler.PutClusterRuleEnvironmentOverride)
				monitoringRouter.DELETE("/cluster-rules/:key/environments/:env", monitoringHandler.DeleteClusterRuleEnvironmentOverride)
				monitoringRouter.PUT("/cluster-rules/:key/clusters/:clusterId", monitoringHandler.PutClusterRuleOverride)
				monitoringRouter.DELETE("/cluster-rules/:key/clusters/:clusterId", monitoringHandler.DeleteClusterRuleOverride)
				monitoringRouter.GET("/alert-notification-defaults", monitoringHandler.GetAlertNotificationDefaults)
				monitoringRouter.PUT("/alert-notification-defaults", monitoringHandler.PutAlertNotificationDefaults)
				monitoringRouter.GET("/integration/status", monitoringHandler.GetIntegrationStatus)
				monitoringRouter.GET("/alert-rules/catalog", monitoringHandler.GetAlertRuleCatalog)
				monitoringRouter.GET("/notifiable-users", monitoringHandler.ListNotifiableUsers)
				monitoringRouter.GET("/platform-health", monitoringHandler.GetPlatformHealth)
				monitoringRouter.GET("/platform", monitoringHandler.GetPlatformSnapshot)
				monitoringRouter.GET("/notification-channels", monitoringHandler.ListNotificationChannels)
				monitoringRouter.POST("/notification-channels", monitoringHandler.CreateNotificationChannel)
				monitoringRouter.PUT("/notification-channels/:id", monitoringHandler.UpdateNotificationChannel)
				monitoringRouter.DELETE("/notification-channels/:id", monitoringHandler.DeleteNotificationChannel)
				monitoringRouter.POST("/notification-channels/test", monitoringHandler.TestNotificationChannelDraft)
				monitoringRouter.POST("/notification-channels/test-connection", monitoringHandler.TestNotificationChannelConnection)
				monitoringRouter.POST("/notification-channels/:id/test", monitoringHandler.TestNotificationChannel)
				monitoringRouter.GET("/notification-deliveries", monitoringHandler.ListNotificationDeliveries)
			}

			diagnosticsRouter := apiV1Router.Group("/diagnostics")
			diagnosticsRouter.Use(auth.LoginRequired())
			{
				diagnosticsRouter.GET("/bootstrap", diagnosticsHandler.GetWorkspaceBootstrap)
				diagnosticsRouter.GET("/triage/:id", diagnosticsHandler.GetClusterTriage)
				diagnosticsRouter.GET("/resources", diagnosticsHandler.ListDiagnosticResources)
				diagnosticsRouter.GET("/resources/:code", diagnosticsHandler.GetDiagnosticResource)
				diagnosticsRouter.POST("/resources/:code/run", diagnosticsHandler.RunDiagnosticResource)
				diagnosticsRouter.POST("/inspections", diagnosticsHandler.StartInspection)
				diagnosticsRouter.GET("/inspections", diagnosticsHandler.ListInspectionReports)
				diagnosticsRouter.GET("/inspections/:id", diagnosticsHandler.GetInspectionReportDetail)
				diagnosticsRouter.POST("/inspections/batch-delete", diagnosticsHandler.BatchDeleteInspectionReports)
				diagnosticsRouter.GET("/inspection-cleanup-settings", diagnosticsHandler.GetInspectionCleanupSettings)
				diagnosticsRouter.PUT("/inspection-cleanup-settings", diagnosticsHandler.PutInspectionCleanupSettings)
				diagnosticsRouter.POST("/tasks", diagnosticsHandler.CreateDiagnosticTask)
				diagnosticsRouter.GET("/tasks", diagnosticsHandler.ListDiagnosticTasks)
				diagnosticsRouter.GET("/tasks/:id", diagnosticsHandler.GetDiagnosticTask)
				diagnosticsRouter.POST("/tasks/:id/start", diagnosticsHandler.StartDiagnosticTask)
				diagnosticsRouter.GET("/tasks/:id/steps", diagnosticsHandler.ListDiagnosticTaskSteps)
				diagnosticsRouter.GET("/tasks/:id/artifacts", diagnosticsHandler.ListDiagnosticTaskArtifacts)
				diagnosticsRouter.GET("/tasks/:id/logs", diagnosticsHandler.ListDiagnosticTaskLogs)
				diagnosticsRouter.GET("/tasks/:id/events/stream", diagnosticsHandler.StreamDiagnosticTaskEvents)
				diagnosticsRouter.GET("/tasks/:id/html", diagnosticsHandler.PreviewDiagnosticTaskHTML)
				diagnosticsRouter.GET("/tasks/:id/files/*path", diagnosticsHandler.PreviewDiagnosticTaskFile)
				diagnosticsRouter.GET("/tasks/:id/bundle", diagnosticsHandler.DownloadDiagnosticTaskBundle)
				diagnosticsRouter.GET("/errors/groups", diagnosticsHandler.ListSeatunnelErrorGroups)
				diagnosticsRouter.GET("/errors/events", diagnosticsHandler.ListSeatunnelErrorEvents)
				diagnosticsRouter.GET("/errors/groups/:id", diagnosticsHandler.GetSeatunnelErrorGroupDetail)
				diagnosticsRouter.POST("/errors/groups/batch-delete", diagnosticsHandler.BatchDeleteErrorGroups)
				diagnosticsRouter.GET("/auto-policies/templates", diagnosticsHandler.ListBuiltinConditionTemplates)
				diagnosticsRouter.GET("/auto-policies", diagnosticsHandler.ListAutoPolicies)
				diagnosticsRouter.POST("/auto-policies", diagnosticsHandler.CreateAutoPolicy)
				diagnosticsRouter.GET("/auto-policies/:id", diagnosticsHandler.GetAutoPolicy)
				diagnosticsRouter.PUT("/auto-policies/:id", diagnosticsHandler.UpdateAutoPolicy)
				diagnosticsRouter.DELETE("/auto-policies/:id", diagnosticsHandler.DeleteAutoPolicy)
				diagnosticsRouter.GET("/troubleshooting-memories", diagnosticsHandler.ListTroubleshootingMemories)
				diagnosticsRouter.POST("/troubleshooting-memories", diagnosticsHandler.CreateTroubleshootingMemory)
				diagnosticsRouter.GET("/troubleshooting-memories/:id", diagnosticsHandler.GetTroubleshootingMemory)
				diagnosticsRouter.PUT("/troubleshooting-memories/:id", diagnosticsHandler.UpdateTroubleshootingMemory)
				diagnosticsRouter.DELETE("/troubleshooting-memories/:id", diagnosticsHandler.DeleteTroubleshootingMemory)
			}

			clusterRouter.GET("/health", monitoringHandler.GetClustersHealth)

			discoveryService := discovery.NewService()
			discoveryService.SetHostProvider(&discoveryHostProviderAdapter{hostService: hostService})

			if agentManager != nil {
				discoveryService.SetAgentDiscoverer(&discoveryAgentDiscovererAdapter{manager: agentManager})
				logger.Debug(ctx, "agent discoverer wired into discovery service")
			}

			discoveryService.SetClusterMatcher(clusterService)
			logger.Debug(ctx, "cluster matcher wired into discovery service")
			discoveryHandler := discovery.NewHandler(discoveryService)
			discoveryHandler.AuditRepo = auditRepo

			hostRouter.POST("/:id/discover", discoveryHandler.TriggerDiscovery)
			hostRouter.POST("/:id/discover/confirm", discoveryHandler.ConfirmDiscovery)
			hostRouter.POST("/:id/discover-processes", discoveryHandler.DiscoverProcesses)

			agentHandler := agent.NewHandler(&agent.HandlerConfig{
				ControlPlaneAddr:  config.GetExternalURL(),
				AgentBinaryDir:    "./lib/agent",
				GRPCPort:          fmt.Sprintf("%d", config.GetGRPCPort()),
				GRPCExternalAddr:  config.GetGRPCExternalAddr(),
				HeartbeatInterval: config.Config.GRPC.HeartbeatInterval,
				TLSEnabled:        config.Config.GRPC.TLSEnabled,
				CAFile:            tlsbootstrap.AgentCAPath(),
				EndpointResolver: func(ctx context.Context, requestOrigin string) (string, string) {
					st := hostService.ResolveAgentEndpoint(ctx, requestOrigin)
					return st.HTTPURL, st.GRPCAddr
				},
			})

			agentRouter := apiV1Router.Group("/agent")
			{

				agentRouter.GET("/install.sh", agentHandler.GetInstallScript)

				agentRouter.GET("/uninstall.sh", agentHandler.GetUninstallScript)

				agentRouter.GET("/ca.crt", agentHandler.DownloadCA)

				agentRouter.GET("/download", agentHandler.DownloadAgent)

				agentRouter.GET("/assets/stx-java-proxy.jar", agentHandler.DownloadSTXJavaProxyJar)

				agentRouter.GET("/assets/stx-java-proxy-v2.jar", func(c *gin.Context) {
					agentHandler.DownloadSTXJavaProxyEpochJarFor(c, "v2")
				})
				agentRouter.GET("/assets/stx-java-proxy-v3.jar", func(c *gin.Context) {
					agentHandler.DownloadSTXJavaProxyEpochJarFor(c, "v3")
				})

				agentRouter.GET("/assets/stx-java-proxy.sh", agentHandler.DownloadSTXJavaProxyScript)

				agentRouter.GET("/assets/stx-preview-sink.jar", agentHandler.DownloadPreviewSinkJar)

				agentRouter.GET("/assets/stx-preview-sink-v2.jar", func(c *gin.Context) {
					agentHandler.DownloadPreviewSinkEpochJarFor(c, "v2")
				})
				agentRouter.GET("/assets/stx-preview-sink-v3.jar", func(c *gin.Context) {
					agentHandler.DownloadPreviewSinkEpochJarFor(c, "v3")
				})
			}

			auditHandler := audit.NewHandler(auditRepo)
			auditHandler.SetHostEnvironmentResolver(func(reqCtx context.Context) (map[uint]string, error) {
				hosts, _, err := hostService.List(reqCtx, &host.HostFilter{})
				if err != nil {
					return nil, err
				}
				result := make(map[uint]string, len(hosts))
				for _, item := range hosts {
					if item == nil {
						continue
					}
					env, err := environment.Parse(item.Environment)
					if err != nil || env == "" {
						continue
					}
					result[item.ID] = env
				}
				return result, nil
			})

			commandRouter := apiV1Router.Group("/commands")
			commandRouter.Use(auth.LoginRequired())
			{

				commandRouter.GET("", auditHandler.ListCommandLogs)

				commandRouter.GET("/:id", auditHandler.GetCommandLog)
			}

			auditLogRouter := apiV1Router.Group("/audit-logs")
			auditLogRouter.Use(auth.LoginRequired())
			{

				auditLogRouter.GET("", auditHandler.ListAuditLogs)

				auditLogRouter.GET("/:id", auditHandler.GetAuditLog)
			}

			installerService := installer.NewService("", nil)
			installerService.SetDB(db.GetDB(context.Background()))
			installerService.SetExecutionService(executionService)
			executionProviders.Register("installer", installerService)

			installerService.SetHostProvider(&hostProviderAdapter{hostService: hostService})
			installerService.SetNodeJVMResolver(clusterService)

			if agentManager != nil {
				installerService.SetAgentManager(&installerAgentManagerAdapter{
					manager:     agentManager,
					hostService: hostService,
				})
			}
			installerHandler := installer.NewHandler(installerService)

			packageRouter := apiV1Router.Group("/packages")
			packageRouter.Use(auth.LoginRequired())
			{

				packageRouter.GET("", installerHandler.ListPackages)

				packageRouter.POST("/versions/refresh", installerHandler.RefreshVersions)

				packageRouter.GET("/registries", installerHandler.ListContainerRegistries)
				packageRouter.GET("/registries/:id/tags", installerHandler.ListContainerRegistryTags)

				packageRouter.POST("/registries", admin.LoginAdminRequired(), installerHandler.CreateContainerRegistry)
				packageRouter.PUT("/registries/:id", admin.LoginAdminRequired(), installerHandler.UpdateContainerRegistry)
				packageRouter.DELETE("/registries/:id", admin.LoginAdminRequired(), installerHandler.DeleteContainerRegistry)
				packageRouter.POST("/registries/:id/test", admin.LoginAdminRequired(), installerHandler.TestContainerRegistry)

				packageRouter.POST("/registries/probe", admin.LoginAdminRequired(), installerHandler.ProbeRegistryTransient)

				packageRouter.GET("/offline-bundles", installerHandler.ListOfflineBundles)
				packageRouter.POST("/offline-bundles", installerHandler.CreateOfflineBundle)
				packageRouter.POST("/offline-bundles/import", installerHandler.ImportOfflineBundle)
				packageRouter.POST("/offline-bundles/import-local", installerHandler.ImportOfflineBundleByName)
				packageRouter.GET("/offline-bundles/:name/download", installerHandler.DownloadOfflineBundle)
				packageRouter.DELETE("/offline-bundles/:name", installerHandler.DeleteOfflineBundle)

				packageRouter.GET("/:version", installerHandler.GetPackageInfo)

				packageRouter.POST("/upload", installerHandler.UploadPackage)

				packageRouter.POST("/upload/chunk", installerHandler.UploadPackageChunk)

				packageRouter.POST("/:version/source/upload", installerHandler.UploadSourcePackage)

				packageRouter.POST("/:version/source/fetch", installerHandler.FetchSourcePackage)

				packageRouter.GET("/:version/source/download", installerHandler.DownloadSourcePackage)

				packageRouter.DELETE("/:version", installerHandler.DeletePackage)

				packageRouter.POST("/download", installerHandler.StartDownload)

				packageRouter.GET("/downloads", installerHandler.ListDownloads)

				packageRouter.GET("/download/:version", installerHandler.GetDownloadStatus)

				packageRouter.POST("/download/:version/cancel", installerHandler.CancelDownload)
			}

			syncRepo := syncapp.NewRepository(db.GetDB(context.Background()))
			syncService := syncapp.NewService(syncRepo)
			syncService.SetSelfMetrics(self)
			syncService.SetDefaultRetentionDaysProvider(retentionService.DefaultDays)
			syncService.SetExecutionService(executionService)
			executionProviders.Register("sync", syncService)
			executionProviders.Register("sync_analysis", syncService.AnalysisCancellationProvider())
			syncService.ReconcileInterruptedAnalyses(context.Background(), time.Now())
			syncEngineClient := syncapp.NewSeaTunnelEngineClient()
			syncService.SetEngineClient(syncEngineClient)
			syncService.SetApplicationClusterProvider(clusterService)
			syncService.SetK8sClientManager(k8sClientManager)
			syncService.RegisterApplicationBackend(syncapp.NewK8sApplicationBackend(k8sClientManager, syncEngineClient))
			k8sResourceCollector.SetAppJobResourceRecorder(func(recCtx context.Context, sample monitoringapp.K8sAppJobResourceSample) {
				pods := make([]syncapp.K8sAppPodUsage, 0, len(sample.Pods))
				for _, pod := range sample.Pods {
					pods = append(pods, syncapp.K8sAppPodUsage{
						Key:         pod.Key,
						Role:        pod.Role,
						CPUCores:    pod.CPUCores,
						MemoryBytes: pod.MemoryBytes,
					})
				}
				syncService.RecordK8sAppResourcePeak(
					recCtx,
					sample.TemplateClusterID,
					sample.Namespace,
					sample.ApplicationID,
					sample.ActivePods,
					sample.TotalCPUCores,
					sample.TotalMemoryBytes,
					sample.MaxPodMemoryRatio,
					sample.OOMKilled,
					pods,
					sample.SampledAt,
				)
			})
			syncRuntimeResolver := syncapp.NewDefaultClusterRuntimeResolver(clusterRepo, hostRepo)
			syncRuntimeResolver.SetK8sClientManager(k8sClientManager)
			syncService.SetRuntimeResolver(syncRuntimeResolver)
			syncService.SetExecutionTargetResolver(syncapp.NewDefaultExecutionTargetResolver(clusterRepo, hostRepo))
			syncService.SetClusterLogProvider(clusterService)
			syncService.SetClusterVersionProvider(clusterService)
			syncService.SetClusterK8sCallbackProvider(clusterService)
			syncService.SetControlPlaneCallbackBaseURLProvider(func(ctx context.Context, isK8s bool) string {
				if isK8s {
					return config.GetExternalURL()
				}
				return hostService.ResolveVMCallbackBaseURL(ctx)
			})
			syncService.SetClusterDiscoveryProvider(clusterService)
			syncService.SetConfigToolClient(syncapp.NewDefaultConfigToolClient())
			configToolResolver := syncapp.NewDefaultConfigToolResolver(clusterService)
			configToolResolver.SetK8sManager(k8sClientManager)
			syncService.SetConfigToolResolver(configToolResolver)
			if agentManager != nil {
				syncService.SetAgentCommandSender(&agentCommandSenderAdapter{manager: agentManager, auditRepo: auditRepo})
			}

			syncAlertHub := monitoringService.NewSyncAlertHub()
			syncAlertHub.Start(ctx)
			syncService.SetAlertReporter(syncAlertHub)
			syncService.SetTaskAlertPolicyStore(monitoringService)
			monitoringService.SetSyncTaskNameResolver(syncService)
			syncService.SetAppJobFailureHook(k8sErrorCollector.CaptureAppJobFailure)

			go syncService.BackfillJobDimensions(ctx)
			syncService.StartPreviewRuntime(ctx)
			syncService.StartTaskScheduleRuntime(ctx)
			syncService.StartJobReconciler(ctx)
			syncService.StartJobObservabilityCollector(ctx)
			syncService.StartEngineEventRuntime(ctx)
			syncService.StartJobCleanupRuntime(ctx)

			syncapp.StartJobMetricsExporter(ctx)
			syncHandler := syncapp.NewHandler(syncService)
			syncHandler.SetAuditRepository(auditRepo)

			homeHandler := dashboard.NewHomeHandler(dashboard.NewHomeService(syncService, monitoringService))
			homeRouter := apiV1Router.Group("/dashboard/home")
			homeRouter.Use(auth.LoginRequired())
			homeRouter.GET("/summary", homeHandler.GetHomeSummary)

			clusterDashboardService := dashboard.NewClusterDashboardService(monitoringService, clusterService, syncService)
			clusterDashboardHandler := dashboard.NewClusterDashboardHandler(clusterDashboardService)
			homeRouter.GET("/clusters", clusterDashboardHandler.GetClusterDashboard)

			clusterDetailHandler := dashboard.NewClusterDetailHandler(clusterDashboardService)
			homeRouter.GET("/clusters/detail", clusterDetailHandler.GetClusterDetail)

			jobDashboardHandler := dashboard.NewJobDashboardHandler(dashboard.NewJobDashboardService(syncService))
			homeRouter.GET("/jobs", jobDashboardHandler.GetJobDashboard)

			volumeHandler := dashboard.NewVolumeHandler(dashboard.NewVolumeService(syncService, clusterService))
			homeRouter.GET("/volume", volumeHandler.GetVolume)

			hostsHandler := dashboard.NewHostDashboardHandler(dashboard.NewHostDashboardService(hostService, clusterService))
			homeRouter.GET("/hosts", hostsHandler.GetHostDashboard)

			apiV1Router.POST("/sync/preview/collect", syncHandler.CollectPreview)

			apiV1Router.POST("/sync/engine-events/:cluster_id", syncHandler.IngestEngineEvents)

			syncRouter := apiV1Router.Group("/sync")
			syncRouter.Use(auth.LoginRequired())
			{
				syncRouter.GET("/tree", syncHandler.GetTaskTree)
				syncRouter.POST("/bundles/export", syncHandler.ExportBundle)
				syncRouter.POST("/bundles/preflight", syncHandler.PreflightBundle)
				syncRouter.POST("/bundles/import", syncHandler.ImportBundle)

				syncTaskRouter := syncRouter.Group("/tasks")
				{
					syncTaskRouter.POST("", syncHandler.CreateTask)
					syncTaskRouter.GET("", syncHandler.ListTasks)
					syncTaskRouter.POST("/batch", syncHandler.BatchTasks)
					syncTaskRouter.GET("/:id", syncHandler.GetTask)
					syncTaskRouter.GET("/:id/permissions", syncHandler.GetTaskPermissions)
					syncTaskRouter.PUT("/:id/permissions", syncHandler.UpdateTaskPermissions)
					syncTaskRouter.GET("/:id/alert", syncHandler.GetTaskAlert)
					syncTaskRouter.PUT("/:id/alert", syncHandler.UpdateTaskAlert)
					syncTaskRouter.DELETE("/:id/alert", syncHandler.DeleteTaskAlert)
					syncTaskRouter.PUT("/:id", syncHandler.UpdateTask)
					syncTaskRouter.DELETE("/:id", syncHandler.DeleteTask)
					syncTaskRouter.POST("/:id/publish", syncHandler.PublishTask)
					syncTaskRouter.GET("/:id/versions", syncHandler.ListTaskVersions)
					syncTaskRouter.POST("/:id/versions/:versionId/rollback", syncHandler.RollbackTaskVersion)
					syncTaskRouter.DELETE("/:id/versions/:versionId", syncHandler.DeleteTaskVersion)
					syncTaskRouter.POST("/:id/validate", syncHandler.ValidateTask)
					syncTaskRouter.POST("/:id/test-connections", syncHandler.TestTaskConnections)
					syncTaskRouter.POST("/:id/connection-tests", syncHandler.StartTaskConnectionTest)
					syncTaskRouter.POST("/:id/dag-analyses", syncHandler.StartTaskDAGAnalysis)
					syncTaskRouter.POST("/:id/sink-savemode-analyses", syncHandler.StartTaskSinkSaveModeAnalysis)
					syncTaskRouter.POST("/:id/dag", syncHandler.GetTaskDAG)
					syncTaskRouter.POST("/:id/preview", syncHandler.PreviewTask)
					syncTaskRouter.POST("/:id/preview/sink-savemode", syncHandler.PreviewSinkSaveMode)
					syncTaskRouter.POST("/:id/submit", syncHandler.SubmitTask)
					syncTaskRouter.GET("/:id/dolphin", syncHandler.GetDolphinTaskStatus)
					syncTaskRouter.GET("/:id/dolphin/script", syncHandler.GetDolphinScript)
					syncTaskRouter.POST("/:id/dolphin/push", syncHandler.PushDolphin)
					syncTaskRouter.POST("/:id/dolphin/unbind", syncHandler.UnbindDolphin)
				}

				syncRouter.GET("/analyses/:analysisId", syncHandler.GetAnalysis)
				syncRouter.GET("/analyses/:analysisId/events/stream", syncHandler.StreamAnalysisEvents)
				syncRouter.POST("/analyses/:analysisId/cancel", syncHandler.CancelAnalysis)
				syncSchedulerRouter := syncRouter.Group("/scheduler-connections")
				{
					syncSchedulerRouter.GET("", syncHandler.ListSchedulerConnections)
					syncSchedulerRouter.POST("", syncHandler.CreateSchedulerConnection)
					syncSchedulerRouter.POST("/test", syncHandler.TestSchedulerConnection)
					syncSchedulerRouter.PUT("/:id", syncHandler.UpdateSchedulerConnection)
					syncSchedulerRouter.DELETE("/:id", syncHandler.DeleteSchedulerConnection)
					syncSchedulerRouter.GET("/:id/projects", syncHandler.ListDolphinProjects)
					syncSchedulerRouter.GET("/:id/tenants", syncHandler.ListDolphinTenants)
					syncSchedulerRouter.GET("/:id/projects/:projectCode/workflows", syncHandler.ListDolphinWorkflows)
					syncSchedulerRouter.GET("/:id/projects/:projectCode/workflows/:workflowCode", syncHandler.GetDolphinWorkflow)
				}

				syncGlobalVarRouter := syncRouter.Group("/global-variables")
				{
					syncGlobalVarRouter.GET("", syncHandler.ListGlobalVariables)
					syncGlobalVarRouter.POST("", syncHandler.CreateGlobalVariable)
					syncGlobalVarRouter.POST("/replace", syncHandler.ReplaceSharedVariable)
					syncGlobalVarRouter.PUT("/:id", syncHandler.UpdateGlobalVariable)
					syncGlobalVarRouter.DELETE("/:id", syncHandler.DeleteGlobalVariable)
				}

				syncCuratedRouter := syncRouter.Group("/curated-templates")
				{
					syncCuratedRouter.POST("/list", syncHandler.ListCuratedTemplates)
					syncCuratedRouter.POST("", syncHandler.CreateCuratedTemplate)
					syncCuratedRouter.PUT("/:id", syncHandler.UpdateCuratedTemplate)
					syncCuratedRouter.DELETE("/:id", syncHandler.DeleteCuratedTemplate)
					syncCuratedRouter.POST("/fork", syncHandler.ForkCuratedTemplate)
					syncCuratedRouter.POST("/parse-combo", syncHandler.ParseCuratedCombo)
					syncCuratedRouter.POST("/render", syncHandler.RenderCuratedTemplate)
				}

				syncPluginRouter := syncRouter.Group("/plugins")
				{
					syncPluginRouter.POST("/list", syncHandler.ListPluginFactories)
					syncPluginRouter.POST("/options", syncHandler.GetPluginOptions)
					syncPluginRouter.POST("/template", syncHandler.RenderPluginTemplate)
					syncPluginRouter.POST("/enum-values", syncHandler.ListPluginEnumValues)
					syncPluginRouter.POST("/enum-catalog", syncHandler.ListPluginEnumCatalog)
				}

				syncEventChannelRouter := syncRouter.Group("/event-channels")
				{
					syncEventChannelRouter.GET("/:cluster_id", syncHandler.GetEventChannel)
					syncEventChannelRouter.PUT("/:cluster_id", syncHandler.UpdateEventChannel)
				}

				syncRouter.GET("/job-cleanup-settings", syncHandler.GetJobCleanupSettings)
				syncRouter.PUT("/job-cleanup-settings", syncHandler.PutJobCleanupSettings)
				syncRouter.POST("/job-cleanup/run", syncHandler.RunJobCleanup)
				syncJobRouter := syncRouter.Group("/jobs")
				{
					syncJobRouter.POST("/cancel-by-ref", syncHandler.CancelJobByRef)
					syncJobRouter.GET("", syncHandler.ListJobs)

					syncJobRouter.GET("/sparklines", syncHandler.GetJobSparklines)
					syncJobRouter.POST("/batch-delete", syncHandler.DeleteJobs)
					syncJobRouter.GET("/:id", syncHandler.GetJob)
					syncJobRouter.GET("/:id/wait", syncHandler.WaitJob)
					syncJobRouter.GET("/:id/preview", syncHandler.GetPreviewSnapshot)
					syncJobRouter.GET("/:id/checkpoint", syncHandler.GetJobCheckpointSnapshot)
					syncJobRouter.GET("/:id/logs", syncHandler.GetJobLogs)
					syncJobRouter.GET("/:id/logs/download", syncHandler.DownloadJobLogs)
					syncJobRouter.GET("/:id/realtime", syncHandler.GetJobRealtime)
					syncJobRouter.GET("/:id/plan-dag", syncHandler.GetJobPlanDAG)
					syncJobRouter.GET("/:id/source-metadata", syncHandler.GetJobSourceMetadata)
					syncJobRouter.GET("/:id/timeseries", syncHandler.GetJobTimeseries)
					syncJobRouter.GET("/:id/events", syncHandler.ListJobEvents)
					syncJobRouter.GET("/:id/k8s-events", syncHandler.GetJobK8sEvents)
					syncJobRouter.POST("/:id/recover", syncHandler.RecoverJob)
					syncJobRouter.POST("/:id/cancel", syncHandler.CancelJob)
					syncJobRouter.POST("/:id/force-stop", syncHandler.ForceStopJob)
				}
			}

			pluginRepo := plugin.NewRepository(db.GetDB(context.Background()))
			pluginService := plugin.NewService(pluginRepo)

			syncService.SetInstalledPluginProvider(pluginService)

			pluginService.SetClusterGetter(clusterService)

			if agentManager != nil {
				pluginService.SetAgentCommandSender(&pluginAgentCommandSenderAdapter{manager: agentManager, auditRepo: auditRepo})
				pluginService.SetClusterNodeGetter(&clusterNodeGetterAdapter{clusterService: clusterService})
				pluginService.SetHostInfoGetter(&hostInfoGetterAdapter{hostService: hostService})
				installerService.SetPluginTransferer(pluginService)
				installerService.SetNodeStatusUpdater(clusterService)
				installerService.SetNodeStarter(clusterService)
				installerService.SetClusterNodeAddressesResolver(clusterService)
				installerService.SetClusterHostOwnedPortsResolver(clusterService)
				logger.Debug(ctx, "agent adapters wired into plugin and installer services")
			}

			pluginHandler := plugin.NewHandler(pluginService, auditRepo)

			pluginRouter := apiV1Router.Group("/plugins")
			pluginRouter.Use(auth.LoginRequired())
			{

				pluginRouter.GET("", pluginHandler.ListAvailablePlugins)

				pluginRouter.POST("/refresh", pluginHandler.RefreshAvailablePlugins)

				pluginRouter.GET("/local", pluginHandler.ListLocalPlugins)

				pluginRouter.GET("/downloads", pluginHandler.ListActiveDownloads)

				pluginRouter.POST("/download-all", pluginHandler.DownloadAllPlugins)

				pluginRouter.GET("/:name", pluginHandler.GetPluginInfo)

				pluginRouter.POST("/:name/download", pluginHandler.DownloadPlugin)

				pluginRouter.GET("/:name/download/status", pluginHandler.GetDownloadStatus)

				pluginRouter.DELETE("/:name/local", pluginHandler.DeleteLocalPlugin)

				pluginRouter.GET("/:name/dependencies", pluginHandler.ListDependencies)

				pluginRouter.POST("/:name/dependencies/upload", pluginHandler.UploadDependency)

				pluginRouter.POST("/:name/dependencies/disables", pluginHandler.DisableDependency)

				pluginRouter.DELETE("/:name/dependencies/disables/:disableId", pluginHandler.EnableDependency)

				pluginRouter.GET("/:name/official-dependencies", pluginHandler.GetOfficialDependencies)

				pluginRouter.POST("/:name/official-dependencies/analyze", pluginHandler.AnalyzeOfficialDependencies)

				pluginRouter.POST("/:name/dependencies", pluginHandler.AddDependency)

				pluginRouter.DELETE("/:name/dependencies/:depId", pluginHandler.DeleteDependency)
			}

			clusterRouter.GET("/:id/plugins", pluginHandler.ListInstalledPlugins)

			clusterRouter.POST("/:id/plugins", pluginHandler.InstallPlugin)

			clusterRouter.DELETE("/:id/plugins/:name", pluginHandler.UninstallPlugin)

			clusterRouter.PUT("/:id/plugins/:name/enable", pluginHandler.EnablePlugin)

			clusterRouter.PUT("/:id/plugins/:name/disable", pluginHandler.DisablePlugin)

			clusterRouter.GET("/:id/plugins/:name/progress", pluginHandler.GetInstallProgress)

			configRepo := appconfig.NewRepository(db.GetDB(context.Background()))
			configAgentClient := &configAgentClientAdapter{manager: agentManager, hostService: hostService}
			configNodeInfoProvider := &configNodeInfoProviderAdapter{clusterService: clusterService}
			configService := appconfig.NewService(configRepo, &configHostProviderAdapter{hostService: hostService}, configNodeInfoProvider, configAgentClient)
			configService.SetPortMetadataUpdater(&configPortMetadataUpdaterAdapter{clusterRepo: clusterRepo})
			clusterService.SetRuntimeConfigStore(configService)

			grpcServer.RegisterAgentReadyHook(clusterService.EnsureSTXJavaProxyOnHost)
			grpcServer.RegisterAgentReadyHook(func(ctx context.Context, hostID uint) {
				if committed, err := configService.RetryPendingPushes(ctx, hostID); err != nil {
					logger.Warn(ctx, "retry pending config pushes failed", zap.Uint("host_id", hostID), zap.Error(err))
				} else if committed > 0 {
					logger.Info(ctx, "re-pushed pending configs after agent reconnect", zap.Uint("host_id", hostID), zap.Int("count", committed))
				}
			})
			configService.SetK8sConfigMapSource(clusterService)
			configHandler := appconfig.NewHandler(configService)
			configHandler.SetExecutionService(executionService)
			configHandler.SetRepairer(clusterService)

			syncService.SetEventReportConfigApplier(&syncEventReportConfigAdapter{configService: configService})

			scaleService.SetConfigManager(configService)
			scaleService.SetInstaller(installerService)
			scaleService.SetPluginReplayer(pluginService)
			scaleService.SetRunningJobsProvider(&clusterRunningJobsAdapter{syncService: syncService})
			scaleService.SetProcessDiscoverer(&clusterProcessDiscovererAdapter{discoveryService: discoveryService})
			installerService.SetClusterMemberListReconciler(scaleService)
			clusterService.SetMemberListReconciler(scaleService)
			if grpcSrv != nil {
				scaleService.SetMonitorPusher(grpcSrv)
				clusterService.SetMonitorPusher(grpcSrv)
				installerService.SetMonitorPusher(grpcSrv)
			}

			clusterService.SetOnNodeRecordRemoved(func(ctx context.Context, clusterID uint, node *cluster.ClusterNode) {
				scaleService.CleanupAfterRecordRemoval(ctx, clusterID, node)
			})
			hostService.SetOnHostDeleted(func(ctx context.Context, hostID uint) {
				if deleted, err := configService.DeleteConfigsByHost(ctx, hostID); err != nil {
					logger.Warn(ctx, "delete configs of deleted host failed", zap.Uint("host_id", hostID), zap.Error(err))
				} else if deleted > 0 {
					logger.Info(ctx, "deleted config records of deleted host", zap.Uint("host_id", hostID), zap.Int("deleted", deleted))
				}
			})

			installerService.SetConfigInitializer(configService)
			installerService.SetEventChannelEnabler(syncService)
			clusterService.SetK8sEventChannelEnabler(syncService)
			logger.Debug(ctx, "config initializer wired into installer service")

			appconfig.RegisterRoutes(apiV1Router, configHandler)

			stUpgradeRepo := stupgrade.NewRepository(db.GetDB(context.Background()))
			stUpgradeService := stupgrade.NewService(stUpgradeRepo)
			stUpgradeService.SetExecutionService(executionService)
			executionProviders.Register("stupgrade", stUpgradeService)
			stUpgradeService.SetClusterProvider(clusterService)
			stUpgradeService.SetHostProvider(hostService)
			stUpgradeService.SetPackageProvider(installerService)
			stUpgradeService.SetPluginProvider(pluginService)
			stUpgradeService.SetConfigProvider(configService)
			stUpgradeService.SetClusterOperator(clusterService)
			stUpgradeService.SetPackageTransferer(installerService)
			if agentManager != nil {
				stUpgradeService.SetAgentCommandSender(&installerAgentManagerAdapter{
					manager:     agentManager,
					hostService: hostService,
				})
			}
			stUpgradeHandler := stupgrade.NewHandler(stUpgradeService)

			stUpgradeRouter := apiV1Router.Group("/st-upgrade")
			stUpgradeRouter.Use(auth.LoginRequired())
			{
				stUpgradeRouter.POST("/precheck", stUpgradeHandler.RunPrecheck)
				stUpgradeRouter.POST("/plan", stUpgradeHandler.CreatePlan)
				stUpgradeRouter.GET("/plans/:id", stUpgradeHandler.GetPlan)
				stUpgradeRouter.POST("/execute", stUpgradeHandler.ExecutePlan)
				stUpgradeRouter.GET("/tasks", stUpgradeHandler.ListTasks)
				stUpgradeRouter.GET("/tasks/:id", stUpgradeHandler.GetTask)
				stUpgradeRouter.GET("/tasks/:id/steps", stUpgradeHandler.ListTaskSteps)
				stUpgradeRouter.GET("/tasks/:id/logs", stUpgradeHandler.ListTaskLogs)
				stUpgradeRouter.GET("/tasks/:id/events/stream", stUpgradeHandler.StreamTaskEvents)
			}

			selfUpgradeService := selfupgrade.NewService("./data")
			selfUpgradeService.SetK8sProxyReconciler(func(recCtx context.Context) (int, int, int, error) {
				u1, s1, f1, err1 := clusterService.ReconcileManagedK8sJavaProxies(recCtx)
				u2, s2, f2, err2 := clusterService.ReconcileManagedK8sPreviewSinks(recCtx)
				if err1 != nil {
					return u1 + u2, s1 + s2, f1 + f2, err1
				}
				return u1 + u2, s1 + s2, f1 + f2, err2
			})
			if agentManager != nil {

				selfUpgradeService.SetAgentFleet(&selfUpgradeFleetAdapter{manager: agentManager, hostService: hostService, installDirs: clusterInstallDirsLookup(clusterService)})
				grpcServer.RegisterAgentReadyHook(selfUpgradeService.HandleAgentReady)
			}
			selfUpgradeHandler := selfupgrade.NewHandler(selfUpgradeService)
			selfUpgradeRouter := apiV1Router.Group("/self-upgrade")
			selfUpgradeRouter.Use(auth.LoginRequired(), admin.LoginAdminRequired())
			{
				selfUpgradeRouter.GET("/status", selfUpgradeHandler.GetStatus)
				selfUpgradeRouter.POST("/check", selfUpgradeHandler.Check)
				selfUpgradeRouter.POST("/stage/download", selfUpgradeHandler.StartDownload)
				selfUpgradeRouter.POST("/stage/import", selfUpgradeHandler.ImportOffline)
				selfUpgradeRouter.POST("/stage/scan", selfUpgradeHandler.ScanOfflineStage)
				selfUpgradeRouter.GET("/stage", selfUpgradeHandler.GetStage)
				selfUpgradeRouter.POST("/stage/cancel", selfUpgradeHandler.CancelStage)
				selfUpgradeRouter.POST("/execute", selfUpgradeHandler.Execute)
				selfUpgradeRouter.POST("/agents/rollout", selfUpgradeHandler.RolloutAgents)
				selfUpgradeRouter.GET("/tasks/:id", selfUpgradeHandler.GetTask)
				selfUpgradeRouter.POST("/tasks/:id/cancel", selfUpgradeHandler.CancelTask)
				selfUpgradeRouter.GET("/history", selfUpgradeHandler.GetHistory)
			}

			hostRouter.GET("/:id/java-runtimes", installerHandler.ListJavaRuntimes)
			hostRouter.POST("/:id/precheck", installerHandler.RunPrecheck)
			apiV1Router.POST("/installer/runtime-storage/validate", auth.LoginRequired(), installerHandler.ValidateRuntimeStorage)

			hostRouter.POST("/:id/install", installerHandler.StartInstallation)

			hostRouter.GET("/:id/install/status", installerHandler.GetInstallationStatus)

			hostRouter.POST("/:id/install/retry", installerHandler.RetryStep)

			hostRouter.POST("/:id/install/cancel", installerHandler.CancelInstallation)

		}
	}

	if err := debugpprof.Start(ctx, debugpprof.Options{
		Enabled: config.Config.App.Pprof.Enabled,
		Addr:    config.Config.App.Pprof.Addr,
	}); err != nil {
		logger.Warn(ctx, "local pprof listen failed, HTTP API continues", zap.Error(err))
	}
	defer debugpprof.Stop()

	logger.Info(ctx, "HTTP server starting", zap.String("addr", config.Config.App.Addr))
	shutdownCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	httpServer := &http.Server{Addr: config.Config.App.Addr, Handler: r}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-shutdownCtx.Done()
		cancelRoot()
		logger.Info(ctx, "HTTP server shutting down")
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(cleanupCtx); err != nil {
			logger.Error(ctx, "HTTP server shutdown failed", zap.Error(err))
		}
	}()
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error(ctx, "HTTP server failed", zap.Error(err))
		_ = logger.Sync()
		os.Exit(1)
	}
	stop()
	<-shutdownDone
}

func debugPprofHandler(c *gin.Context) {
	if config.Config == nil || !config.Config.App.Pprof.Enabled {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error_msg": "pprof is disabled"})
		return
	}
	if debugpprof.ListenAddr() == "" {
		if err := debugpprof.ListenError(); err != nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error_msg": err.Error()})
			return
		}
	}
	name := strings.TrimSpace(c.Param("name"))
	if name == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error_msg": "profile name is required"})
		return
	}
	debugpprof.ServeNamed(c.Writer, c.Request, name)
}

func initGRPCServer(ctx context.Context, self *selfmetrics.Metrics) (*grpcServer.Server, *agent.Manager) {
	grpcConfig := config.GetGRPCConfig()
	grpcLogger := logger.Named("grpc")

	agentManager := agent.NewManager(&agent.ManagerConfig{
		HeartbeatInterval: time.Duration(grpcConfig.HeartbeatInterval) * time.Second,
		HeartbeatTimeout:  time.Duration(grpcConfig.HeartbeatTimeout) * time.Second,
		CheckInterval:     5 * time.Second,
	})

	hostRepo := host.NewRepository(db.GetDB(ctx))
	clusterRepo := cluster.NewRepository(db.GetDB(ctx))
	hostService := host.NewService(hostRepo, clusterRepo, &host.ServiceConfig{
		HeartbeatTimeout: time.Duration(grpcConfig.HeartbeatTimeout) * time.Second,
		ControlPlaneAddr: config.GetExternalURL(),
		PublicURL:        config.GetPublicURL(),
	})

	agentManager.SetHostUpdater(&hostStatusUpdaterAdapter{hostService: hostService})

	agentManager.SetCommandParamEnricher(newNodeJavaHomeEnricher(hostRepo, clusterRepo))

	auditRepo := audit.NewRepository(db.GetDB(ctx))

	serverConfig := &grpcServer.ServerConfig{
		Port:              grpcConfig.Port,
		TLSEnabled:        grpcConfig.TLSEnabled,
		CertFile:          grpcConfig.CertFile,
		KeyFile:           grpcConfig.KeyFile,
		CAFile:            grpcConfig.CAFile,
		MaxRecvMsgSize:    grpcConfig.MaxRecvMsgSize * 1024 * 1024,
		MaxSendMsgSize:    grpcConfig.MaxSendMsgSize * 1024 * 1024,
		HeartbeatInterval: grpcConfig.HeartbeatInterval,
	}

	srv := grpcServer.NewServer(serverConfig, agentManager, hostService, auditRepo, grpcLogger)

	if self != nil {
		srv.SetMetricsInterceptors(self.UnaryServerInterceptor, self.StreamServerInterceptor)
	}

	clusterService := cluster.NewService(clusterRepo, hostService, &cluster.ServiceConfig{
		HeartbeatTimeout:     time.Duration(grpcConfig.HeartbeatTimeout) * time.Second,
		AssetBaseURLProvider: hostService.ResolveAgentAssetBaseURL,
	})
	bindEngineLocationLookup(clusterService)
	monitorRepo := monitor.NewRepository(db.GetDB(ctx))
	monitorService := monitor.NewService(monitorRepo)
	monitoringRepo := monitoringapp.NewRepository(db.GetDB(ctx))
	monitoringService := monitoringapp.NewService(clusterService, monitorService, monitoringRepo)
	monitoringService.SetSelfMetrics(self)
	monitorService.SetOnEventRecorded(monitoringService.DispatchAlertPolicyEvent)
	grpcServer.SetClusterNodeProvider(&grpcClusterNodeProviderAdapter{
		clusterService: clusterService,
		monitorService: monitorService,
	})

	grpcServer.SetMonitorService(monitorService)
	diagnosticsService := diagnostics.NewService(clusterService, monitorService, monitoringService)
	diagnosticsService.SetDefaultRetentionDaysProvider(retention.NewService(db.GetDB(context.Background())).DefaultDays)
	diagnosticsService.SetHostReader(hostService)
	diagnosticsService.SetAuditRepository(auditRepo)
	diagnosticsService.SetAgentCommandSender(&agentCommandSenderAdapter{manager: agentManager, auditRepo: auditRepo})
	grpcServer.SetDiagnosticsService(diagnosticsService)
	logger.Debug(ctx, "gRPC handler dependencies configured")

	if err := srv.Start(ctx); err != nil {
		logger.Error(ctx, "failed to start gRPC server", zap.Int("port", grpcConfig.Port), zap.Error(err))
		return nil, nil
	}

	logger.Info(ctx, "gRPC server started", zap.Int("port", grpcConfig.Port), zap.Bool("tls", grpcConfig.TLSEnabled))

	if err := agentManager.Start(ctx); err != nil {
		logger.Error(ctx, "failed to start agent manager", zap.Error(err))
	}

	return srv, agentManager
}

func bindEngineLocationLookup(clusterService *cluster.Service) {
	if clusterService == nil {
		return
	}
	timex.SetEngineLocationLookup(func(ctx context.Context, clusterID uint) *time.Location {
		return clusterService.EngineLocation(ctx, clusterID)
	})
}

type hostStatusUpdaterAdapter struct {
	hostService *host.Service
}

func (a *hostStatusUpdaterAdapter) UpdateAgentStatus(ctx context.Context, hostID uint, ipAddress string, agentID string, version string, systemInfo *agent.SystemInfo, hostname string, localIPs []string) (uint, error) {
	var sysInfo *host.SystemInfo
	if systemInfo != nil {
		sysInfo = &host.SystemInfo{
			OSType:      systemInfo.OSType,
			Arch:        systemInfo.Arch,
			CPUCores:    systemInfo.CPUCores,
			TotalMemory: systemInfo.TotalMemory,
			TotalDisk:   systemInfo.TotalDisk,
		}
	}

	h, err := a.hostService.UpdateAgentStatus(ctx, hostID, ipAddress, agentID, version, sysInfo, hostname, localIPs)
	if err != nil {
		return 0, err
	}
	return h.ID, nil
}

func (a *hostStatusUpdaterAdapter) UpdateHeartbeat(ctx context.Context, agentID string, cpuUsage, memoryUsage, diskUsage float64, timezone string) error {
	return a.hostService.UpdateHeartbeatWithTimezone(ctx, agentID, cpuUsage, memoryUsage, diskUsage, timezone)
}

func (a *hostStatusUpdaterAdapter) MarkHostOffline(ctx context.Context, agentID string) error {
	h, err := a.hostService.GetByAgentID(ctx, agentID)
	if err != nil {
		return err
	}

	host.MarkHostMetricsStale(ctx, h.ID)
	return a.hostService.UpdateAgentStatusByID(ctx, h.ID, host.AgentStatusOffline, agentID, h.AgentVersion)
}

type agentCommandSenderAdapter struct {
	manager   *agent.Manager
	auditRepo *audit.Repository
}

func (a *agentCommandSenderAdapter) SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {

	cmdType := a.stringToCommandType(commandType)

	timeout := 30 * time.Second
	switch commandType {
	case "get_logs", "thread_dump":
		timeout = 2 * time.Minute
	case "thread_cpu", "gc_stat", "vm_info":
		timeout = 3 * time.Minute
	case "jvm_dump":
		timeout = 10 * time.Minute
	case "pull_config":
		timeout = 1 * time.Minute
	case "start", "stop", "restart":

		timeout = 90 * time.Second
	}

	startedAt := time.Now()
	commandID := uuid.NewString()
	if params == nil {
		params = map[string]string{}
	} else {
		clone := make(map[string]string, len(params)+1)
		for k, v := range params {
			clone[k] = v
		}
		params = clone
	}
	if cmdType == pb.CommandType_PRECHECK && params["sub_command"] == "" {
		params["sub_command"] = commandType
	}
	if strings.TrimSpace(params["request_id"]) == "" {
		if requestID := strings.TrimSpace(audit.CommandMetadataFromContext(ctx).RequestID); requestID != "" {
			params["request_id"] = requestID
		}
	}
	a.recordPendingCommandLog(ctx, commandID, agentID, commandType, params, startedAt)
	resp, err := a.manager.SendCommandWithID(ctx, commandID, agentID, cmdType, params, timeout)
	if err != nil {
		a.recordFailedCommandLog(ctx, commandID, agentID, commandType, params, startedAt, err)
		return false, "", err
	}
	if commandType == "stx_java_proxy_inspect_checkpoint_source_state" || commandType == "stx_java_proxy_inspect_checkpoint" {
		a.recordCommandLog(ctx, agentID, commandType, params, startedAt, &pb.CommandResponse{CommandId: resp.CommandId, Status: resp.Status, Progress: resp.Progress})
	} else {
		a.recordCommandLog(ctx, agentID, commandType, params, startedAt, resp)
	}

	success := resp.Status == pb.CommandStatus_SUCCESS
	message := resp.Output
	if resp.Error != "" {
		message = resp.Error
	}

	return success, message, nil
}

func (a *agentCommandSenderAdapter) recordCommandLog(ctx context.Context, agentID, commandType string, params map[string]string, startedAt time.Time, resp *pb.CommandResponse) {
	if a.auditRepo == nil || resp == nil || strings.TrimSpace(resp.CommandId) == "" {
		return
	}
	metadata := audit.CommandMetadataFromContext(ctx)
	safeParams := sanitizeAgentCommandParameters(commandType, params)
	parameters := make(audit.CommandParameters, len(safeParams))
	for key, value := range safeParams {
		parameters[key] = value
	}
	var createdBy *uint
	if metadata.OwnerUserID > 0 {
		ownerUserID := metadata.OwnerUserID
		createdBy = &ownerUserID
	}
	finishedAt := time.Now()
	commandLog := &audit.CommandLog{
		CommandID:      resp.CommandId,
		RequestID:      strings.TrimSpace(metadata.RequestID),
		ExecutionID:    strings.TrimSpace(metadata.ExecutionID),
		AgentID:        agentID,
		CommandType:    commandType,
		ClientType:     strings.TrimSpace(metadata.ClientType),
		DisplayCommand: buildAgentDisplayCommand(commandType, safeParams, resp.Output),
		Parameters:     parameters,
		Status:         commandStatusFromAgentResponse(resp.Status),
		Progress:       int(resp.Progress),
		Output:         resp.Output,
		Error:          resp.Error,
		StartedAt:      &startedAt,
		FinishedAt:     &finishedAt,
		CreatedBy:      createdBy,
	}

	if commandType == "transfer_plugin" && resp.Status == pb.CommandStatus_RUNNING {
		commandLog.Status = audit.CommandStatusSuccess
	}
	if audit.ShouldSkipVolatileProbeCommandLog(commandLog) {
		return
	}
	existing, lookupErr := a.auditRepo.GetCommandLogByCommandID(ctx, resp.CommandId)
	var commandLogErr error
	if lookupErr == nil {
		commandLog.ID = existing.ID
		commandLog.CreatedAt = existing.CreatedAt
		commandLogErr = a.auditRepo.UpdateCommandLog(ctx, commandLog)
	} else if errors.Is(lookupErr, audit.ErrCommandLogNotFound) {
		commandLogErr = a.auditRepo.CreateCommandLog(ctx, commandLog)
	} else {
		commandLogErr = lookupErr
	}
	if commandLogErr != nil && !errors.Is(commandLogErr, audit.ErrCommandIDDuplicate) {
		logger.Warn(ctx, "failed to save agent command log", zap.String("command_id", resp.CommandId), zap.Error(commandLogErr))
	}

}

func (a *agentCommandSenderAdapter) recordPendingCommandLog(ctx context.Context, commandID, agentID, commandType string, params map[string]string, startedAt time.Time) {
	if a.auditRepo == nil {
		return
	}
	metadata := audit.CommandMetadataFromContext(ctx)
	safeParams := sanitizeAgentCommandParameters(commandType, params)
	parameters := make(audit.CommandParameters, len(safeParams))
	for key, value := range safeParams {
		parameters[key] = value
	}
	var createdBy *uint
	if metadata.OwnerUserID > 0 {
		ownerUserID := metadata.OwnerUserID
		createdBy = &ownerUserID
	}
	commandLog := &audit.CommandLog{
		CommandID:      commandID,
		RequestID:      strings.TrimSpace(metadata.RequestID),
		ExecutionID:    strings.TrimSpace(metadata.ExecutionID),
		AgentID:        agentID,
		CommandType:    commandType,
		ClientType:     strings.TrimSpace(metadata.ClientType),
		DisplayCommand: buildAgentDisplayCommand(commandType, safeParams, ""),
		Parameters:     parameters,
		Status:         audit.CommandStatusPending,
		Progress:       0,
		StartedAt:      &startedAt,
		CreatedBy:      createdBy,
	}
	if audit.ShouldSkipVolatileProbeCommandLog(commandLog) {
		return
	}
	if err := a.auditRepo.CreateCommandLog(ctx, commandLog); err != nil && !errors.Is(err, audit.ErrCommandIDDuplicate) {
		logger.Warn(ctx, "failed to save pending agent command log", zap.String("command_id", commandID), zap.Error(err))
	}
}

func sanitizeAgentCommandParameters(commandType string, params map[string]string) map[string]string {
	if commandType == "stx_java_proxy_inspect_checkpoint_source_state" || commandType == "stx_java_proxy_inspect_checkpoint" {
		return map[string]string{"sub_command": commandType}
	}
	safeParams := make(map[string]string, len(params)+1)
	for key, value := range params {
		if commandType == "transfer_plugin" && key == "chunk" {
			continue
		}
		safeParams[key] = value
	}
	if commandType == "transfer_plugin" {
		if chunk := params["chunk"]; chunk != "" {
			safeParams["chunk_bytes"] = strconv.Itoa(base64PayloadSize(chunk))
		}
	}
	return safeParams
}

func base64PayloadSize(value string) int {
	size := base64.StdEncoding.DecodedLen(len(value))
	if strings.HasSuffix(value, "==") {
		return size - 2
	}
	if strings.HasSuffix(value, "=") {
		return size - 1
	}
	return size
}

func (a *agentCommandSenderAdapter) recordFailedCommandLog(ctx context.Context, commandID, agentID, commandType string, params map[string]string, startedAt time.Time, commandErr error) {
	if a.auditRepo == nil || strings.TrimSpace(commandID) == "" {
		return
	}
	finishedAt := time.Now()
	item, err := a.auditRepo.GetCommandLogByCommandID(ctx, commandID)
	if err != nil {
		if !errors.Is(err, audit.ErrCommandLogNotFound) {
			return
		}
		metadata := audit.CommandMetadataFromContext(ctx)
		safeParams := sanitizeAgentCommandParameters(commandType, params)
		parameters := make(audit.CommandParameters, len(safeParams))
		for key, value := range safeParams {
			parameters[key] = value
		}
		var createdBy *uint
		if metadata.OwnerUserID > 0 {
			ownerUserID := metadata.OwnerUserID
			createdBy = &ownerUserID
		}
		item = &audit.CommandLog{
			CommandID:      commandID,
			RequestID:      strings.TrimSpace(metadata.RequestID),
			ExecutionID:    strings.TrimSpace(metadata.ExecutionID),
			AgentID:        agentID,
			CommandType:    commandType,
			ClientType:     strings.TrimSpace(metadata.ClientType),
			DisplayCommand: buildAgentDisplayCommand(commandType, safeParams, ""),
			Parameters:     parameters,
			Status:         audit.CommandStatusFailed,
			Error:          commandErr.Error(),
			StartedAt:      &startedAt,
			FinishedAt:     &finishedAt,
			CreatedBy:      createdBy,
		}
		if createErr := a.auditRepo.CreateCommandLog(ctx, item); createErr != nil && !errors.Is(createErr, audit.ErrCommandIDDuplicate) {
			logger.Warn(ctx, "failed to create failed agent command log", zap.String("command_id", commandID), zap.Error(createErr))
		}
		return
	}
	item.Status = audit.CommandStatusFailed
	item.Error = commandErr.Error()
	item.FinishedAt = &finishedAt
	if err := a.auditRepo.UpdateCommandLog(ctx, item); err != nil {
		logger.Warn(ctx, "failed to update failed agent command log", zap.String("command_id", commandID), zap.Error(err))
	}
}

func buildAgentDisplayCommand(commandType string, params map[string]string, output string) string {
	var result struct {
		Tool       string `json:"tool"`
		PID        int    `json:"pid"`
		OutputPath string `json:"output_path"`
	}
	_ = json.Unmarshal([]byte(output), &result)
	if result.PID > 0 {
		switch commandType {
		case "thread_dump":
			if result.Tool == "jcmd" {
				return fmt.Sprintf("jcmd %d Thread.print -l", result.PID)
			}
			if result.Tool == "jstack" {
				return fmt.Sprintf("jstack -l %d", result.PID)
			}
		case "jvm_dump":
			if result.Tool == "jcmd" {
				return fmt.Sprintf("jcmd %d GC.heap_dump %q", result.PID, result.OutputPath)
			}
			if result.Tool == "jmap" {
				return fmt.Sprintf("jmap -dump:live,format=b,file=%q %d", result.OutputPath, result.PID)
			}
		}
	}
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys)+1)
	parts = append(parts, "agent:"+commandType)
	for _, key := range keys {
		parts = append(parts, key+"="+strconv.Quote(params[key]))
	}
	return strings.Join(parts, " ")
}

func commandStatusFromAgentResponse(status pb.CommandStatus) audit.CommandStatus {
	switch status {
	case pb.CommandStatus_RUNNING:
		return audit.CommandStatusRunning
	case pb.CommandStatus_SUCCESS:
		return audit.CommandStatusSuccess
	case pb.CommandStatus_FAILED:
		return audit.CommandStatusFailed
	case pb.CommandStatus_CANCELLED:
		return audit.CommandStatusCancelled
	default:
		return audit.CommandStatusPending
	}
}

func (a *agentCommandSenderAdapter) stringToCommandType(cmdType string) pb.CommandType {
	switch cmdType {
	case "check_port", "check_directory", "check_http", "check_process", "check_cluster_members", "check_engine_health", "check_java", "list_java_homes", "check_tcp", "check_path_ready", "stat_path", "cleanup_path", "stx_java_proxy_probe", "stx_java_proxy_stat", "stx_java_proxy_list", "stx_java_proxy_preview", "stx_java_proxy_inspect_checkpoint", "stx_java_proxy_inspect_checkpoint_source_state", "stx_java_proxy_inspect_imap_wal", "sync_local_run", "sync_local_status", "sync_local_stop", "sync_local_logs", "sync_job_logs", "full":
		return pb.CommandType_PRECHECK
	case "install":
		return pb.CommandType_INSTALL
	case "uninstall":
		return pb.CommandType_UNINSTALL
	case "upgrade":
		return pb.CommandType_UPGRADE
	case "start":
		return pb.CommandType_START
	case "stop":
		return pb.CommandType_STOP
	case "restart":
		return pb.CommandType_RESTART
	case "status":
		return pb.CommandType_STATUS
	case "get_logs":
		return pb.CommandType_COLLECT_LOGS
	case "thread_dump":
		return pb.CommandType_THREAD_DUMP
	case "thread_cpu":
		return pb.CommandType_THREAD_CPU
	case "gc_stat":
		return pb.CommandType_GC_STAT
	case "vm_info":
		return pb.CommandType_VM_INFO
	case "jvm_dump":
		return pb.CommandType_JVM_DUMP
	case "pull_config":
		return pb.CommandType_PULL_CONFIG
	case "remove_install_dir":
		return pb.CommandType_REMOVE_INSTALL_DIR
	default:
		return pb.CommandType_PRECHECK
	}
}

type pluginAgentCommandSenderAdapter struct {
	manager   *agent.Manager
	auditRepo *audit.Repository
}

func (a *pluginAgentCommandSenderAdapter) SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {

	cmdType := a.stringToCommandType(commandType)

	timeout := 5 * time.Minute
	skipAudit := false
	switch commandType {
	case "install_plugin":
		timeout = 2 * time.Minute
	case "list_plugins":

		timeout = 8 * time.Second
		skipAudit = true
	}

	startedAt := time.Now()
	commandID := uuid.NewString()
	var resp *pb.CommandResponse
	var err error
	if skipAudit {
		resp, err = a.manager.SendCommandWithID(ctx, commandID, agentID, cmdType, params, timeout)
	} else {

		auditSender := &agentCommandSenderAdapter{manager: a.manager, auditRepo: a.auditRepo}
		auditSender.recordPendingCommandLog(ctx, commandID, agentID, commandType, params, startedAt)
		resp, err = a.manager.SendCommandWithID(ctx, commandID, agentID, cmdType, params, timeout)
		if err != nil {
			auditSender.recordFailedCommandLog(ctx, commandID, agentID, commandType, params, startedAt, err)
			return false, "", err
		}
		auditSender.recordCommandLog(ctx, agentID, commandType, params, startedAt, resp)
	}
	if err != nil {
		return false, "", err
	}

	success := resp.Status == pb.CommandStatus_SUCCESS
	if commandType == "transfer_plugin" {

		success = resp.Status == pb.CommandStatus_SUCCESS || resp.Status == pb.CommandStatus_RUNNING
	}

	message := resp.Output
	if resp.Error != "" {
		message = resp.Error
	}

	return success, message, nil
}

func (a *pluginAgentCommandSenderAdapter) stringToCommandType(cmdType string) pb.CommandType {
	switch cmdType {
	case "transfer_plugin":
		return pb.CommandType_TRANSFER_PLUGIN
	case "install_plugin":
		return pb.CommandType_INSTALL_PLUGIN
	case "uninstall_plugin":
		return pb.CommandType_UNINSTALL_PLUGIN
	case "list_plugins":
		return pb.CommandType_LIST_PLUGINS
	default:
		return pb.CommandType_TRANSFER_PLUGIN
	}
}

type clusterNodeGetterAdapter struct {
	clusterService *cluster.Service
}

func (a *clusterNodeGetterAdapter) GetClusterNodes(ctx context.Context, clusterID uint) ([]plugin.ClusterNodeInfo, error) {
	nodes, err := a.clusterService.GetNodes(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	result := make([]plugin.ClusterNodeInfo, len(nodes))
	for i, node := range nodes {
		result[i] = plugin.ClusterNodeInfo{
			NodeID:     node.ID,
			HostID:     node.HostID,
			InstallDir: node.InstallDir,
			Role:       string(node.Role),
			IsOnline:   node.IsOnline,
		}
	}
	return result, nil
}

type hostInfoGetterAdapter struct {
	hostService *host.Service
}

func (a *hostInfoGetterAdapter) GetHostAgentID(ctx context.Context, hostID uint) (string, error) {
	h, err := a.hostService.Get(ctx, hostID)
	if err != nil {
		return "", err
	}
	return h.AgentID, nil
}

type hostProviderAdapter struct {
	hostService *host.Service
}

func (a *hostProviderAdapter) GetHostByID(ctx context.Context, hostID uint) (*installer.HostInfo, error) {
	h, err := a.hostService.Get(ctx, hostID)
	if err != nil {
		return nil, err
	}

	return &installer.HostInfo{
		ID:          h.ID,
		Name:        h.Name,
		AgentID:     h.AgentID,
		AgentStatus: string(h.AgentStatus),
		IPAddress:   h.IPAddress,
		LastSeen:    h.LastHeartbeat,
	}, nil
}

type installerAgentManagerAdapter struct {
	manager     *agent.Manager
	hostService *host.Service
}

func (a *installerAgentManagerAdapter) GetAgentByHostID(hostID uint) (agentID string, connected bool) {

	ctx := context.Background()
	h, err := a.hostService.Get(ctx, hostID)
	if err != nil || h == nil {
		return "", false
	}

	if h.AgentID == "" {
		return "", false
	}

	conn, ok := a.manager.GetAgent(h.AgentID)
	if !ok || conn == nil {
		return "", false
	}

	if conn.GetStatus() != agent.AgentStatusConnected {
		return "", false
	}

	return h.AgentID, true
}

func (a *installerAgentManagerAdapter) SendInstallCommand(ctx context.Context, agentID string, params map[string]string) (commandID string, err error) {

	return a.manager.SendCommandAsync(agentID, pb.CommandType_INSTALL, params, 30*time.Minute)
}

func (a *installerAgentManagerAdapter) GetCommandStatus(commandID string) (status string, progress int, message string, err error) {
	return a.manager.GetCommandStatus(commandID)
}

func (a *installerAgentManagerAdapter) SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (success bool, output string, err error) {

	cmdType := a.stringToCommandType(commandType)

	if cmdType == pb.CommandType_PRECHECK && params["sub_command"] == "" {
		params["sub_command"] = commandType
	}

	resp, err := a.manager.SendCommand(ctx, agentID, cmdType, params, 30*time.Second)
	if err != nil {
		return false, "", err
	}

	success = resp.Status == pb.CommandStatus_SUCCESS
	message := resp.Output
	if resp.Error != "" {
		message = resp.Error
	}

	return success, message, nil
}

func (a *installerAgentManagerAdapter) stringToCommandType(cmdType string) pb.CommandType {
	switch cmdType {
	case "check_port", "check_directory", "check_http", "check_process", "check_cluster_members", "check_engine_health", "check_java", "list_java_homes", "check_tcp", "check_path_ready", "stat_path", "cleanup_path", "stx_java_proxy_probe", "stx_java_proxy_stat", "stx_java_proxy_list", "stx_java_proxy_preview", "stx_java_proxy_inspect_checkpoint", "stx_java_proxy_inspect_checkpoint_source_state", "stx_java_proxy_inspect_imap_wal", "sync_local_run", "sync_local_status", "sync_local_stop", "full":
		return pb.CommandType_PRECHECK
	case "install":
		return pb.CommandType_INSTALL
	case "uninstall":
		return pb.CommandType_UNINSTALL
	case "upgrade":
		return pb.CommandType_UPGRADE
	case "start":
		return pb.CommandType_START
	case "stop":
		return pb.CommandType_STOP
	case "restart":
		return pb.CommandType_RESTART
	case "status":
		return pb.CommandType_STATUS
	case "get_logs":
		return pb.CommandType_COLLECT_LOGS
	case "transfer_package":
		return pb.CommandType_TRANSFER_PACKAGE
	default:
		return pb.CommandType_PRECHECK
	}
}

func (a *installerAgentManagerAdapter) TransferPackageFile(ctx context.Context, agentID string, version string, localPath string, checksum string, cachedRemotePath string, onProgress func(sent, total int64)) (string, bool, error) {
	res, err := a.manager.TransferPackage(ctx, agentID, version, localPath, checksum, agent.PackagePullOptions{OnProgress: onProgress, CachedRemotePath: cachedRemotePath})
	return res.LocalPath, res.Reused, err
}

type configHostProviderAdapter struct {
	hostService *host.Service
}

func (a *configHostProviderAdapter) GetHostByID(ctx context.Context, hostID uint) (*appconfig.HostInfo, error) {
	h, err := a.hostService.Get(ctx, hostID)
	if err != nil {
		return nil, err
	}

	return &appconfig.HostInfo{
		ID:        h.ID,
		Name:      h.Name,
		IPAddress: h.IPAddress,
	}, nil
}

type configAgentClientAdapter struct {
	manager     *agent.Manager
	hostService *host.Service
}

func (a *configAgentClientAdapter) PullConfig(ctx context.Context, hostID uint, installDir string, configType appconfig.ConfigType) (string, error) {

	h, err := a.hostService.Get(ctx, hostID)
	if err != nil {
		return "", fmt.Errorf("failed to get host: %w", err)
	}

	if h.AgentID == "" {
		return "", fmt.Errorf("host %d has no agent", hostID)
	}

	params := map[string]string{
		"install_dir": installDir,
		"config_type": string(configType),
	}

	resp, err := a.manager.SendCommand(ctx, h.AgentID, pb.CommandType_PULL_CONFIG, params, 30*time.Second)
	if err != nil {
		return "", fmt.Errorf("failed to send pull config command: %w", err)
	}

	if resp.Status != pb.CommandStatus_SUCCESS {
		return "", fmt.Errorf("pull config failed: %s", resp.Error)
	}

	var result struct {
		Success    bool   `json:"success"`
		Message    string `json:"message"`
		ConfigType string `json:"config_type"`
		Content    string `json:"content"`
	}
	if err := json.Unmarshal([]byte(resp.Output), &result); err != nil {
		return "", fmt.Errorf("failed to parse pull config response: %w", err)
	}

	if !result.Success {
		return "", fmt.Errorf("pull config failed: %s", result.Message)
	}

	return result.Content, nil
}

func (a *configAgentClientAdapter) PushConfig(ctx context.Context, hostID uint, installDir string, configType appconfig.ConfigType, content string) error {

	h, err := a.hostService.Get(ctx, hostID)
	if err != nil {
		return fmt.Errorf("failed to get host: %w", err)
	}

	if h.AgentID == "" {
		return fmt.Errorf("host %d has no agent", hostID)
	}

	params := map[string]string{
		"install_dir": installDir,
		"config_type": string(configType),
		"content":     content,
		"backup":      "true",
	}

	resp, err := a.manager.SendCommand(ctx, h.AgentID, pb.CommandType_UPDATE_CONFIG, params, 30*time.Second)
	if err != nil {
		return fmt.Errorf("failed to send update config command: %w", err)
	}

	if resp.Status != pb.CommandStatus_SUCCESS {
		return fmt.Errorf("update config failed: %s", resp.Error)
	}

	return nil
}

type configNodeInfoProviderAdapter struct {
	clusterService *cluster.Service
}

func (a *configNodeInfoProviderAdapter) GetNodeInstallDir(ctx context.Context, clusterID uint, hostID uint) (string, error) {
	return a.clusterService.GetNodeInstallDir(ctx, clusterID, hostID)
}

func (a *configNodeInfoProviderAdapter) GetNodeInstallDirs(ctx context.Context, clusterID uint, hostID uint) ([]string, error) {
	return a.clusterService.GetNodeInstallDirs(ctx, clusterID, hostID)
}

func (a *configNodeInfoProviderAdapter) GetNodePorts(ctx context.Context, clusterID uint, hostID uint) ([]appconfig.NodePortInfo, error) {
	return a.clusterService.GetNodePorts(ctx, clusterID, hostID)
}

func (a *configNodeInfoProviderAdapter) GetDeploymentMode(ctx context.Context, clusterID uint) (string, error) {
	return a.clusterService.GetDeploymentMode(ctx, clusterID)
}

type configPortMetadataUpdaterAdapter struct {
	clusterRepo *cluster.Repository
}

func (a *configPortMetadataUpdaterAdapter) UpdateSeatunnelAPIPortByHost(ctx context.Context, clusterID uint, hostID uint, port int) error {
	if a == nil || a.clusterRepo == nil {
		return nil
	}
	nodes, err := a.clusterRepo.GetNodesByHostID(ctx, hostID)
	if err != nil {
		return err
	}
	for _, node := range nodes {
		if node == nil || node.ClusterID != clusterID || node.Role == cluster.NodeRoleWorker {
			continue
		}
		if node.APIPort == port {
			continue
		}
		node.APIPort = port
		if err := a.clusterRepo.UpdateNode(ctx, node); err != nil {
			return err
		}
	}
	return nil
}

func (a *configPortMetadataUpdaterAdapter) UpdateHazelcastPortByHost(ctx context.Context, clusterID uint, hostID uint, configType appconfig.ConfigType, port int) error {
	if a == nil || a.clusterRepo == nil {
		return nil
	}
	nodes, err := a.clusterRepo.GetNodesByHostID(ctx, hostID)
	if err != nil {
		return err
	}
	var clusterObj *cluster.Cluster
	if configType == appconfig.ConfigTypeHazelcast {
		if clusterObj, _ = a.clusterRepo.GetByID(ctx, clusterID, false); clusterObj != nil &&
			clusterObj.DeploymentMode == cluster.DeploymentModeSeparated {
			return nil
		}
	}
	for _, node := range nodes {
		if node == nil || node.ClusterID != clusterID {
			continue
		}
		shouldUpdate := false
		switch configType {
		case appconfig.ConfigTypeHazelcast:
			shouldUpdate = node.Role == cluster.NodeRoleMasterWorker || node.Role == cluster.NodeRoleMaster
		case appconfig.ConfigTypeHazelcastMaster:
			shouldUpdate = node.Role == cluster.NodeRoleMaster
		case appconfig.ConfigTypeHazelcastWorker:
			shouldUpdate = node.Role == cluster.NodeRoleWorker
		}
		if !shouldUpdate || node.HazelcastPort == port {
			continue
		}
		node.HazelcastPort = port
		if err := a.clusterRepo.UpdateNode(ctx, node); err != nil {
			return err
		}
		if clusterObj == nil {
			clusterObj, _ = a.clusterRepo.GetByID(ctx, clusterID, false)
		}
	}
	if clusterObj != nil {
		if clusterObj.Config == nil {
			clusterObj.Config = cluster.ClusterConfig{}
		}
		portsMap := ensureClusterConfigPath(clusterObj.Config, "ports")
		switch configType {
		case appconfig.ConfigTypeHazelcast, appconfig.ConfigTypeHazelcastMaster:
			if !validPort(portsMap["master_hazelcast_port"]) {
				portsMap["master_hazelcast_port"] = port
			}
		case appconfig.ConfigTypeHazelcastWorker:
			if !validPort(portsMap["worker_port"]) {
				portsMap["worker_port"] = port
			}
		}
		if err := a.clusterRepo.Update(ctx, clusterObj); err != nil {
			return err
		}
	}
	return nil
}

func (a *configPortMetadataUpdaterAdapter) UpdateClusterJobLogMode(ctx context.Context, clusterID uint, mode string) error {
	if a == nil || a.clusterRepo == nil || strings.TrimSpace(mode) == "" {
		return nil
	}
	clusterObj, err := a.clusterRepo.GetByID(ctx, clusterID, false)
	if err != nil {
		return err
	}
	if clusterObj.Config == nil {
		clusterObj.Config = cluster.ClusterConfig{}
	}
	ensureClusterConfigPath(clusterObj.Config, "runtime")["job_log_mode"] = mode
	return a.clusterRepo.Update(ctx, clusterObj)
}

func validPort(v interface{}) bool {
	var n float64
	switch t := v.(type) {
	case float64:
		n = t
	case int:
		n = float64(t)
	case int64:
		n = float64(t)
	default:
		return false
	}
	return n >= 1 && n <= 65535
}

func ensureClusterConfigPath(cfg cluster.ClusterConfig, key string) map[string]interface{} {
	current, ok := cfg[key].(map[string]interface{})
	if !ok || current == nil {
		current = map[string]interface{}{}
		cfg[key] = current
	}
	return current
}

type discoveryHostProviderAdapter struct {
	hostService *host.Service
}

func (a *discoveryHostProviderAdapter) GetHostByID(ctx context.Context, hostID uint) (*discovery.HostInfo, error) {
	h, err := a.hostService.Get(ctx, hostID)
	if err != nil {
		return nil, err
	}

	return &discovery.HostInfo{
		ID:          h.ID,
		Name:        h.Name,
		IPAddress:   h.IPAddress,
		AgentID:     h.AgentID,
		AgentStatus: string(h.AgentStatus),
		Environment: h.Environment,
	}, nil
}

func (a *discoveryHostProviderAdapter) GetHostByAgentID(ctx context.Context, agentID string) (*discovery.HostInfo, error) {
	h, err := a.hostService.GetByAgentID(ctx, agentID)
	if err != nil {
		return nil, err
	}

	return &discovery.HostInfo{
		ID:          h.ID,
		Name:        h.Name,
		IPAddress:   h.IPAddress,
		AgentID:     h.AgentID,
		AgentStatus: string(h.AgentStatus),
		Environment: h.Environment,
	}, nil
}

type discoveryAgentDiscovererAdapter struct {
	manager *agent.Manager
}

func (a *discoveryAgentDiscovererAdapter) TriggerDiscovery(ctx context.Context, agentID string) ([]*discovery.DiscoveredCluster, error) {

	processes, err := a.DiscoverProcesses(ctx, agentID)
	if err != nil {
		return nil, err
	}
	return discovery.BuildClustersFromProcesses(processes), nil
}

func (a *discoveryAgentDiscovererAdapter) DiscoverProcesses(ctx context.Context, agentID string) ([]*discovery.DiscoveredProcess, error) {

	resp, err := a.manager.SendCommand(ctx, agentID, pb.CommandType_DISCOVER_CLUSTERS, nil, 60*time.Second)
	if err != nil {
		return nil, fmt.Errorf("failed to send discover processes command: %w", err)
	}

	if resp.Status != pb.CommandStatus_SUCCESS {
		return nil, fmt.Errorf("discover processes failed: %s", resp.Error)
	}

	return parseDiscoveredProcessesJSON(resp.Output)
}

func parseDiscoveredProcessesJSON(output string) ([]*discovery.DiscoveredProcess, error) {

	type DiscoveryResult struct {
		Success   bool                          `json:"success"`
		Message   string                        `json:"message"`
		Processes []discovery.DiscoveredProcess `json:"processes"`
	}

	var result DiscoveryResult
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		logger.Debug(context.Background(), "discovery JSON parse failed, falling back to text parse", zap.Error(err))
		return parseDiscoveredProcessesText(output), nil
	}

	if !result.Success {
		return nil, fmt.Errorf("discovery failed: %s", result.Message)
	}

	processes := make([]*discovery.DiscoveredProcess, 0, len(result.Processes))
	for _, p := range result.Processes {
		processes = append(processes, &p)
	}

	return processes, nil
}

func parseDiscoveredProcessesText(output string) []*discovery.DiscoveredProcess {
	var processes []*discovery.DiscoveredProcess

	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- PID:") {
			continue
		}

		var pid int
		var role, installDir string

		if pidStart := strings.Index(line, "PID:"); pidStart != -1 {
			pidStr := line[pidStart+4:]
			if commaIdx := strings.Index(pidStr, ","); commaIdx != -1 {
				pidStr = strings.TrimSpace(pidStr[:commaIdx])
			}
			fmt.Sscanf(pidStr, "%d", &pid)
		}

		if roleStart := strings.Index(line, "Role:"); roleStart != -1 {
			roleStr := line[roleStart+5:]
			if commaIdx := strings.Index(roleStr, ","); commaIdx != -1 {
				role = strings.TrimSpace(roleStr[:commaIdx])
			}
		}

		if dirStart := strings.Index(line, "InstallDir:"); dirStart != -1 {
			installDir = strings.TrimSpace(line[dirStart+11:])
		}

		if pid > 0 && role != "" && installDir != "" {
			processes = append(processes, &discovery.DiscoveredProcess{
				PID:        pid,
				Role:       role,
				InstallDir: installDir,
			})
		}
	}

	return processes
}

type monitorClusterNodeProviderAdapter struct {
	clusterService *cluster.Service
	hostService    *host.Service
}

func (a *monitorClusterNodeProviderAdapter) GetNodesByClusterID(ctx context.Context, clusterID uint) ([]*monitor.NodeInfoForMonitor, error) {
	nodes, err := a.clusterService.GetNodes(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	result := make([]*monitor.NodeInfoForMonitor, 0, len(nodes))
	for _, node := range nodes {

		agentID := ""
		h, err := a.hostService.Get(ctx, node.HostID)
		if err == nil && h != nil {
			agentID = h.AgentID
		}

		result = append(result, &monitor.NodeInfoForMonitor{
			HostID:     node.HostID,
			AgentID:    agentID,
			InstallDir: node.InstallDir,
			Role:       string(node.Role),
			ProcessPID: node.ProcessPID,
		})
	}

	return result, nil
}

type monitorAgentConfigSenderAdapter struct {
	manager *agent.Manager
}

func (a *monitorAgentConfigSenderAdapter) SendMonitorConfig(ctx context.Context, agentID string, config *monitor.MonitorConfig, processes []*monitor.TrackedProcessInfo) error {

	params := map[string]string{
		"cluster_id":       fmt.Sprintf("%d", config.ClusterID),
		"config_version":   fmt.Sprintf("%d", config.ConfigVersion),
		"auto_monitor":     fmt.Sprintf("%t", config.AutoMonitor),
		"auto_restart":     fmt.Sprintf("%t", config.AutoRestart),
		"monitor_interval": fmt.Sprintf("%d", config.MonitorInterval),
		"restart_delay":    fmt.Sprintf("%d", config.RestartDelay),
		"max_restarts":     fmt.Sprintf("%d", config.MaxRestarts),
		"time_window":      fmt.Sprintf("%d", config.TimeWindow),
		"cooldown_period":  fmt.Sprintf("%d", config.CooldownPeriod),
	}

	if len(processes) > 0 {
		processesJSON, err := json.Marshal(processes)
		if err != nil {
			logger.Warn(ctx, "failed to marshal tracked processes", zap.Error(err))
		} else {
			params["tracked_processes"] = string(processesJSON)
		}
	}

	_, err := a.manager.SendCommand(ctx, agentID, pb.CommandType_UPDATE_MONITOR_CONFIG, params, 30*time.Second)
	return err
}

type grpcClusterNodeProviderAdapter struct {
	clusterService *cluster.Service
	monitorService *monitor.Service
}

func (a *grpcClusterNodeProviderAdapter) GetNodeByHostAndInstallDirAndRole(ctx context.Context, hostID uint, installDir, role string) (clusterID, nodeID uint, found bool, err error) {
	return a.clusterService.GetNodeByHostAndInstallDirAndRole(ctx, hostID, installDir, role)
}

func (a *grpcClusterNodeProviderAdapter) GetNodesForHeartbeatByHostID(ctx context.Context, hostID uint) ([]*grpcServer.NodeWithMonitorConfig, error) {
	nodes, err := a.clusterService.GetNodesByHostID(ctx, hostID)
	if err != nil {
		return nil, err
	}

	result := make([]*grpcServer.NodeWithMonitorConfig, 0, len(nodes))
	for _, node := range nodes {
		result = append(result, &grpcServer.NodeWithMonitorConfig{
			ClusterID:  node.ClusterID,
			NodeID:     node.ID,
			InstallDir: node.InstallDir,
			Role:       string(node.Role),
			ProcessPID: node.ProcessPID,
			Status:     string(node.Status),
			JavaHome:   node.JavaHome,
		})
	}
	return result, nil
}

func (a *grpcClusterNodeProviderAdapter) GetNodesByHostID(ctx context.Context, hostID uint) ([]*grpcServer.NodeWithMonitorConfig, error) {
	nodes, err := a.clusterService.GetNodesByHostID(ctx, hostID)
	if err != nil {
		return nil, err
	}

	result := make([]*grpcServer.NodeWithMonitorConfig, 0, len(nodes))
	configCache := make(map[uint]*monitor.MonitorConfig)

	for _, node := range nodes {

		config, ok := configCache[node.ClusterID]
		if !ok {
			config, _ = a.monitorService.GetOrCreateConfig(ctx, node.ClusterID)
			configCache[node.ClusterID] = config
		}

		result = append(result, &grpcServer.NodeWithMonitorConfig{
			ClusterID:     node.ClusterID,
			NodeID:        node.ID,
			InstallDir:    node.InstallDir,
			Role:          string(node.Role),
			ProcessPID:    node.ProcessPID,
			Status:        string(node.Status),
			MonitorConfig: config,
			JavaHome:      node.JavaHome,
		})
	}

	return result, nil
}

func (a *grpcClusterNodeProviderAdapter) UpdateNodeProcessStatus(ctx context.Context, nodeID uint, pid int, status string) error {
	return a.clusterService.UpdateNodeProcessStatus(ctx, nodeID, pid, status)
}

func (a *grpcClusterNodeProviderAdapter) RefreshClusterStatusFromNodes(ctx context.Context, clusterID uint) {
	a.clusterService.RefreshClusterStatusFromNodes(ctx, clusterID)
}

func (a *grpcClusterNodeProviderAdapter) GetClusterNodeDisplayInfo(ctx context.Context, clusterID, nodeID uint) (clusterName, nodeDisplay string) {
	return a.clusterService.GetClusterNodeDisplayInfo(ctx, clusterID, nodeID)
}

type clusterRunningJobsAdapter struct {
	syncService *syncapp.Service
}

func (a *clusterRunningJobsAdapter) ListClusterRunningJobs(ctx context.Context, clusterID uint) ([]cluster.ScaleRunningJob, error) {
	jobs := make([]cluster.ScaleRunningJob, 0)
	if a == nil || a.syncService == nil {
		return jobs, syncapp.ErrClusterEngineUnavailable
	}
	items, err := a.syncService.ListClusterRunningJobs(ctx, clusterID)
	if err != nil {
		return jobs, err
	}
	for _, item := range items {
		if item == nil {
			continue
		}
		jobs = append(jobs, cluster.ScaleRunningJob{JobID: item.JobID, JobName: item.JobName})
	}
	return jobs, nil
}

type clusterProcessDiscovererAdapter struct {
	discoveryService *discovery.Service
}

func (a *clusterProcessDiscovererAdapter) DiscoverSeaTunnelProcesses(ctx context.Context, hostID uint) ([]cluster.ScaleDiscoveredProcess, error) {
	processes := make([]cluster.ScaleDiscoveredProcess, 0)
	if a == nil || a.discoveryService == nil {
		return processes, nil
	}
	result, err := a.discoveryService.DiscoverProcesses(ctx, hostID)
	if err != nil {
		return processes, err
	}
	if result == nil {
		return processes, nil
	}
	for _, process := range result.Processes {
		if process == nil {
			continue
		}
		processes = append(processes, cluster.ScaleDiscoveredProcess{
			PID:           process.PID,
			Role:          process.Role,
			InstallDir:    process.InstallDir,
			Version:       process.Version,
			HazelcastPort: process.HazelcastPort,
			APIPort:       process.APIPort,
			ClusterName:   process.ClusterName,
			JavaHome:      process.JavaHome,
		})
	}
	return processes, nil
}

type syncEventReportConfigAdapter struct {
	configService *appconfig.Service
}

func (a *syncEventReportConfigAdapter) ApplyEventReportConfig(ctx context.Context, clusterID uint, settings *syncapp.EngineEventReportSettings, userID uint) ([]syncapp.EngineEventReportNodeResult, error) {
	if a == nil || a.configService == nil {
		return nil, syncapp.ErrEventChannelApplierMissing
	}
	var converted *appconfig.EventReportSettings
	if settings != nil {
		converted = &appconfig.EventReportSettings{URL: settings.URL, Headers: settings.Headers, ReportNonTerminal: settings.ReportNonTerminal}
	}
	result, err := a.configService.ApplyEventReportConfig(ctx, clusterID, converted, userID)
	if err != nil {
		return nil, err
	}
	out := make([]syncapp.EngineEventReportNodeResult, 0, len(result.Configs))
	for _, item := range result.Configs {
		out = append(out, syncapp.EngineEventReportNodeResult{
			ConfigID: item.ConfigID,
			HostID:   item.HostID,
			Template: item.Template,
			Changed:  item.Changed,
			Pushed:   item.Pushed,
			Pending:  item.Pending,
			Error:    item.Error,
		})
	}
	return out, nil
}

func newNodeJavaHomeEnricher(hostRepo *host.Repository, clusterRepo *cluster.Repository) agent.CommandParamEnricher {
	lookup := func(ctx context.Context, agentID, installDir string) ([]string, error) {
		hostRecord, err := hostRepo.GetByAgentID(ctx, agentID)
		if err != nil || hostRecord == nil {
			return nil, err
		}
		nodes, err := clusterRepo.GetNodesByHostID(ctx, hostRecord.ID)
		if err != nil {
			return nil, err
		}
		homes := make([]string, 0, len(nodes))
		for _, node := range nodes {
			if node != nil && javaruntime.Normalize(node.InstallDir) == installDir {
				homes = append(homes, node.JavaHome)
			}
		}
		return homes, nil
	}
	return func(ctx context.Context, agentID string, _ pb.CommandType, params map[string]string) map[string]string {
		return javaruntime.EnrichParams(ctx, agentID, params, lookup)
	}
}
