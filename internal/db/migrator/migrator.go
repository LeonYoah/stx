/*
 * MIT License
 *
 * Copyright (c) 2025 linux.do
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

package migrator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	"github.com/LeonYoah/stx/internal/apps/diagnostics"
	"github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/LeonYoah/stx/internal/apps/plugin"
	"github.com/LeonYoah/stx/internal/apps/retention"
	"github.com/LeonYoah/stx/internal/apps/stupgrade"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	appLogger "github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	mysqlScriptTextColumnsMigrationName = "mysql_script_text_columns_v1"
)

func Migrate() {
	ctx := context.Background()
	if err := db.InitDatabase(); err != nil {
		appLogger.Error(ctx, "database initialization failed", zap.Error(err))
		_ = appLogger.Sync()
		os.Exit(1)
	}

	if !db.IsDatabaseInitialized() {
		appLogger.Info(ctx, "database disabled, skipping migration")
		return
	}

	if err := MigrateWithDB(db.GetDB(ctx), db.GetDatabaseType()); err != nil {
		appLogger.Error(ctx, "auto migrate failed", zap.Error(err))
		_ = appLogger.Sync()
		os.Exit(1)
	}
	appLogger.Info(ctx, "auto migrate succeeded")
}

func MigrateWithDB(database *gorm.DB, dbType string) error {
	if database == nil {
		return errors.New("database connection is nil")
	}
	ctx := context.Background()

	if database.Migrator().HasTable(&auth.User{}) {
		if database.Migrator().HasColumn(&auth.User{}, "o_auth_id") && !database.Migrator().HasColumn(&auth.User{}, "oauth_id") {
			if err := database.Migrator().RenameColumn(&auth.User{}, "o_auth_id", "oauth_id"); err != nil {
				appLogger.Warn(ctx, "failed to rename o_auth_id to oauth_id", zap.Error(err))
			}
		}
	}

	if err := ensureSyncJobRunTypeIndex(database.WithContext(ctx)); err != nil {
		return fmt.Errorf("ensure sync job run_type index failed: %w", err)
	}

	models := managedModels()
	if err := database.AutoMigrate(models...); err != nil {
		return fmt.Errorf("auto migrate failed: %w", err)
	}

	if err := migrateVariableEnvironment(database.WithContext(ctx)); err != nil {
		return fmt.Errorf("migrate variable environment: %w", err)
	}
	if err := database.AutoMigrate(&SchemaFlag{}); err != nil {
		return fmt.Errorf("auto migrate schema flags failed: %w", err)
	}

	if err := migrateClusterEnvironment(database.WithContext(ctx)); err != nil {
		return fmt.Errorf("migrate cluster environment: %w", err)
	}
	if err := migrateResourceEnvironmentDefaultDev(database.WithContext(ctx)); err != nil {
		return fmt.Errorf("migrate resource environment default dev: %w", err)
	}
	if err := migrateSQLiteUnixTimes(database.WithContext(ctx), models); err != nil {
		return fmt.Errorf("migrate SQLite Unix timestamps failed: %w", err)
	}

	if err := ensureCLITokenExpiresAtNullable(database); err != nil {
		appLogger.Warn(ctx, "failed to allow null CLI token expires_at", zap.Error(err))
	}

	if database.Migrator().HasTable("container_images") {
		if err := database.Migrator().DropTable("container_images"); err != nil {
			appLogger.Warn(ctx, "failed to drop legacy container_images", zap.Error(err))
		}
	}
	seedContainerRegistries(ctx, database)

	if err := MigrateTimeColumnsToUTC(database, dbType, models, config.GetDatabaseLegacyTimezone()); err != nil {
		return fmt.Errorf("migrate time columns to utc failed: %w", err)
	}

	if err := ensureMySQLScriptTextColumns(database); err != nil {
		appLogger.Warn(ctx, "ensure MySQL script text columns failed", zap.Error(err))
	}

	if err := migrateStartupUniqueIndexes(database); err != nil {
		return fmt.Errorf("migrate startup unique indexes failed: %w", err)
	}

	if err := backfillSyncJobSortAndSearchColumns(database); err != nil {
		return fmt.Errorf("backfill sync job sort and search columns failed: %w", err)
	}
	if err := backfillSyncJobTables(database); err != nil {
		return fmt.Errorf("backfill sync job tables failed: %w", err)
	}

	ensureCompositeIndexes(ctx, database)

	if err := dropRedundantSyncJobIndexes(ctx, database); err != nil {
		return fmt.Errorf("drop redundant sync job indexes failed: %w", err)
	}

	if err := deleteLegacyCustomPromQLAlertPolicies(database); err != nil {
		return fmt.Errorf("delete legacy custom_promql alert policies failed: %w", err)
	}

	if err := MigrateLegacyRemoteAlerts(database); err != nil {
		return fmt.Errorf("migrate legacy remote alerts failed: %w", err)
	}

	if err := backfillDiagnosticsReportAutoPolicyIDs(database); err != nil {
		return fmt.Errorf("backfill diagnostics report auto policy ids failed: %w", err)
	}

	if err := backfillDiagnosticsTaskInspectionReportIDs(database); err != nil {
		return fmt.Errorf("backfill diagnostics task inspection report ids failed: %w", err)
	}

	if err := MigrateAlertRuleCatalog(database); err != nil {
		return fmt.Errorf("migrate alert rule catalog failed: %w", err)
	}

	if err := InitDefaultAdminUserWithDB(database); err != nil {
		appLogger.Warn(ctx, "failed to initialize default admin user", zap.Error(err))
	}

	troubleshootingRepo := diagnostics.NewTroubleshootingRepository(database)
	if err := troubleshootingRepo.SeedPresetMemories(ctx); err != nil {
		appLogger.Warn(ctx, "failed to seed preset troubleshooting memories", zap.Error(err))
	}

	return nil
}

func ensureCompositeIndexes(ctx context.Context, database *gorm.DB) {
	type indexTarget struct {
		model interface{}
		name  string
	}
	targets := []indexTarget{
		{model: &diagnostics.SeatunnelErrorEvent{}, name: "idx_diagnostics_error_events_cluster_error_group"},
		{model: &diagnostics.SeatunnelErrorEvent{}, name: "idx_diag_err_events_cluster_occurred"},
		{model: &diagnostics.SeatunnelErrorEvent{}, name: "idx_diag_err_events_group_occurred"},
		{model: &diagnostics.ClusterInspectionReport{}, name: "idx_diag_insp_reports_cluster_created"},
		{model: &diagnostics.ClusterInspectionReport{}, name: "idx_diag_insp_reports_cluster_req_created"},
		{model: &diagnostics.ClusterInspectionReport{}, name: "idx_diag_insp_reports_policy_created"},
		{model: &diagnostics.ClusterInspectionReport{}, name: "idx_diag_insp_reports_status_created"},
		{model: &diagnostics.ClusterInspectionFinding{}, name: "idx_diag_insp_findings_report_sev"},
		{model: &diagnostics.ClusterInspectionFinding{}, name: "idx_diag_insp_findings_sev_report"},
		{model: &diagnostics.DiagnosticTask{}, name: "idx_diag_tasks_cluster_created"},
		{model: &diagnostics.DiagnosticStepLog{}, name: "idx_diag_task_logs_task_created"},
		{model: &diagnostics.InspectionAutoPolicy{}, name: "idx_diag_auto_policies_enabled_cluster"},
		{model: &monitor.ProcessEvent{}, name: "idx_process_events_node_type_created"},
		{model: &monitor.ProcessEvent{}, name: "idx_process_events_cluster_type_created"},
		{model: &monitor.ProcessEvent{}, name: "idx_process_events_cluster_created"},
		{model: &monitor.ProcessEvent{}, name: "idx_process_events_node_created"},
		{model: &stupgrade.UpgradeStepLog{}, name: "idx_upgrade_step_logs_task_created"},
		{model: &stupgrade.UpgradeTaskStep{}, name: "idx_st_upgrade_steps_task_seq"},
		{model: &syncapp.Task{}, name: "idx_sync_tasks_parent_name"},
		{model: &syncapp.TaskVersion{}, name: "idx_sync_task_versions_task_ver"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_status_updated"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_status_finished"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_task_status_id"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_task_run_created"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_extref_status"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_cluster_status_run"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_sort_started_id"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_task_sort_started_id"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_status_sort_started_id"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_cluster_sort_started_id"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_read_total_id"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_write_total_id"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_read_rate_id"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_write_rate_id"},
		{model: &syncapp.JobInstance{}, name: "idx_sync_jobs_source_job_name_id"},
		{model: &syncapp.JobTombstone{}, name: "idx_sync_job_tombstones_instance"},
		{model: &syncapp.JobTable{}, name: "idx_sync_job_tables_job_side"},
		{model: &syncapp.JobTable{}, name: "idx_sync_job_tables_side_table_job"},
		{model: &syncapp.JobTable{}, name: "idx_sync_job_tables_side_path_job"},
		{model: &syncapp.JobTable{}, name: "idx_sync_job_tables_cluster_side_path"},
		{model: &syncapp.JobTable{}, name: "idx_sync_job_tables_task_side_job"},
		{model: &syncapp.EngineEvent{}, name: "idx_sync_engine_events_job_time"},
		{model: &syncapp.EngineEvent{}, name: "idx_sync_engine_events_cluster_engjob"},
		{model: &syncapp.EngineEvent{}, name: "idx_sync_engine_events_cluster_type_time"},
		{model: &syncapp.PreviewTable{}, name: "idx_sync_preview_tables_session_path"},
		{model: &syncapp.PreviewRow{}, name: "idx_sync_preview_rows_table_row"},
		{model: &syncapp.CuratedTemplate{}, name: "idx_sync_curated_owner_builtin"},
		{model: &syncapp.CuratedTemplate{}, name: "idx_sync_curated_owner_updated"},
		{model: &monitoringapp.NotificationDelivery{}, name: "idx_monitoring_delivery_status_type"},
		{model: &monitoringapp.RemoteAlertRecord{}, name: "idx_monitoring_remote_cluster_status_starts"},
		{model: &monitoringapp.SyncAlertEpisode{}, name: "idx_sync_alert_ep_cluster_status_occ"},
		{model: &monitoringapp.SyncAlertEpisode{}, name: "idx_sync_alert_ep_task_status"},
		{model: &monitoringapp.AlertPolicy{}, name: "idx_monitoring_policies_type_task"},
		{model: &host.Host{}, name: "idx_hosts_agent_status_hb"},
		{model: &cluster.ClusterNode{}, name: "idx_cluster_nodes_cluster_host_role"},
		{model: &cluster.ClusterNode{}, name: "idx_cluster_nodes_host_dir_role"},
		{model: &appconfig.Config{}, name: "idx_configs_cluster_type_host"},
		{model: &appconfig.Config{}, name: "idx_configs_cluster_updated"},
		{model: &appconfig.Config{}, name: "idx_configs_host_sync"},
		{model: &appconfig.ConfigVersion{}, name: "idx_config_versions_cfg_ver"},
		{model: &plugin.InstalledPlugin{}, name: "idx_installed_plugins_cluster_name"},
		{model: &plugin.InstalledPlugin{}, name: "idx_installed_plugins_cluster_installed"},
		{model: &audit.CommandLog{}, name: "idx_command_logs_creator_created"},
		{model: &audit.CommandLog{}, name: "idx_command_logs_status_created"},
		{model: &audit.AuditLog{}, name: "idx_audit_logs_user_created"},
		{model: &execution.Execution{}, name: "idx_executions_status_finished"},
	}
	upgradeMigrator := database.Migrator()
	for _, target := range targets {
		if upgradeMigrator.HasTable(target.model) && !upgradeMigrator.HasIndex(target.model, target.name) {
			if err := upgradeMigrator.CreateIndex(target.model, target.name); err != nil {
				appLogger.Warn(ctx, "failed to create composite index", zap.String("index", target.name), zap.Error(err))
			}
		}
	}
}

func InitDefaultAdminUserWithDB(database *gorm.DB) error {
	if database == nil {
		return errors.New("database connection is nil")
	}
	ctx := context.Background()
	authConfig := config.GetAuthConfig()

	var count int64
	if err := database.Model(&auth.User{}).Count(&count).Error; err != nil {
		return err
	}

	if count > 0 {
		return nil
	}

	var existingUser auth.User
	err := database.Where("username = ?", authConfig.DefaultAdminUsername).Take(&existingUser).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	now := timex.Now()
	adminUser := &auth.User{
		Username:    authConfig.DefaultAdminUsername,
		Nickname:    "系统管理员",
		IsActive:    true,
		IsAdmin:     true,
		LastLoginAt: &now,
	}

	if err := adminUser.SetPassword(authConfig.DefaultAdminPassword, authConfig.BcryptCost); err != nil {
		return err
	}

	if err := adminUser.Create(database); err != nil {
		return err
	}

	appLogger.Info(ctx, "created default admin user", zap.String("username", authConfig.DefaultAdminUsername))
	return nil
}

func initDefaultAdminUser() error {
	return InitDefaultAdminUserWithDB(db.GetDB(context.Background()))
}

func ensureMySQLScriptTextColumns(database *gorm.DB) error {
	if database == nil || database.Dialector == nil {
		return nil
	}
	if !strings.EqualFold(database.Dialector.Name(), "mysql") {
		return nil
	}

	applied, err := schemaMigrationApplied(database, mysqlScriptTextColumnsMigrationName)
	if err != nil || applied {
		return err
	}

	type scriptColumn struct {
		table  string
		column string
	}
	columns := []scriptColumn{
		{table: "sync_tasks", column: "content"},
		{table: "sync_task_versions", column: "content_snapshot"},
		{table: "sync_curated_templates", column: "content"},
		{table: "configs", column: "content"},
		{table: "config_versions", column: "content"},
	}

	migrator := database.Migrator()
	for _, item := range columns {
		if !migrator.HasTable(item.table) || !migrator.HasColumn(item.table, item.column) {
			continue
		}

		stmt := fmt.Sprintf("ALTER TABLE `%s` MODIFY COLUMN `%s` MEDIUMTEXT", item.table, item.column)
		if err := database.Exec(stmt).Error; err != nil {
			return fmt.Errorf("upgrade %s.%s to MEDIUMTEXT: %w", item.table, item.column, err)
		}
	}
	return markSchemaMigrationApplied(database, mysqlScriptTextColumnsMigrationName, "ensure script text columns use MEDIUMTEXT on MySQL")
}

func ensureCLITokenExpiresAtNullable(database *gorm.DB) error {
	if database == nil || !database.Migrator().HasTable(&auth.CLIToken{}) {
		return nil
	}
	columnTypes, err := database.Migrator().ColumnTypes(&auth.CLIToken{})
	if err != nil {
		return err
	}
	for _, column := range columnTypes {
		if !strings.EqualFold(column.Name(), "expires_at") {
			continue
		}
		nullable, ok := column.Nullable()
		if ok && nullable {
			return nil
		}
		break
	}
	return database.Migrator().AlterColumn(&auth.CLIToken{}, "ExpiresAt")
}

func deleteLegacyCustomPromQLAlertPolicies(database *gorm.DB) error {
	if database == nil || !database.Migrator().HasTable(&monitoringapp.AlertPolicy{}) {
		return nil
	}
	return database.Where("policy_type = ?", "custom_promql").Delete(&monitoringapp.AlertPolicy{}).Error
}

func managedModels() []interface{} {
	return []interface{}{
		&auth.User{},
		&auth.CLIToken{},
		&host.Host{},
		&host.AgentEndpointSetting{},
		&installer.ContainerRegistry{},
		&cluster.Cluster{},
		&cluster.ClusterNode{},
		&cluster.ClusterScaleOperation{},
		&audit.CommandLog{},
		&audit.AuditLog{},
		&execution.Execution{},
		&execution.Confirmation{},
		&plugin.InstalledPlugin{},
		&plugin.PluginDependencyConfig{},
		&plugin.PluginDependencyDisable{},
		&plugin.PluginCatalogEntry{},
		&plugin.PluginDependencyProfile{},
		&plugin.PluginDependencyProfileItem{},
		&appconfig.Config{},
		&appconfig.ConfigVersion{},
		&monitor.MonitorConfig{},
		&monitor.ProcessEvent{},
		&monitoringapp.AlertRule{},
		&monitoringapp.AlertPolicy{},
		&monitoringapp.AlertEventState{},
		&monitoringapp.AlertState{},
		&monitoringapp.NotificationChannel{},
		&monitoringapp.NotificationRoute{},
		&monitoringapp.NotificationDelivery{},
		&monitoringapp.RemoteAlertRecord{},
		&monitoringapp.SyncAlertEpisode{},
		&monitoringapp.ClusterRuleConfig{},
		&monitoringapp.ClusterRuleOverride{},
		&monitoringapp.ClusterRuleEnvironmentOverride{},
		&monitoringapp.AlertNotificationDefaults{},
		&diagnostics.SeatunnelErrorGroup{},
		&diagnostics.SeatunnelErrorEvent{},
		&diagnostics.SeatunnelLogCursor{},
		&diagnostics.ClusterInspectionReport{},
		&diagnostics.ClusterInspectionFinding{},
		&diagnostics.DiagnosticTask{},
		&diagnostics.DiagnosticTaskStep{},
		&diagnostics.DiagnosticNodeExecution{},
		&diagnostics.DiagnosticStepLog{},
		&diagnostics.InspectionAutoPolicy{},
		&diagnostics.InspectionCleanupSettings{},
		&retention.Setting{},
		&diagnostics.TroubleshootingMemory{},
		&stupgrade.UpgradePlanRecord{},
		&stupgrade.UpgradeTask{},
		&stupgrade.UpgradeTaskStep{},
		&stupgrade.UpgradeNodeExecution{},
		&stupgrade.UpgradeStepLog{},
		&syncapp.Task{},
		&syncapp.TaskVersion{},
		&syncapp.JobInstance{},
		&syncapp.JobTable{},
		&syncapp.JobTombstone{},
		&syncapp.JobCleanupSettings{},
		&syncapp.EngineEventChannel{},
		&syncapp.EngineEvent{},
		&syncapp.GlobalVariable{},
		&syncapp.CuratedTemplate{},
		&syncapp.PreviewSession{},
		&syncapp.PreviewTable{},
		&syncapp.PreviewRow{},
		&syncapp.PreviewSchemaEvent{},
		&syncapp.SchedulerConnection{},
		&syncapp.TaskSchedulerBinding{},
		&syncapp.SyncClusterReconcileLease{},
	}
}

func seedContainerRegistries(ctx context.Context, database *gorm.DB) {
	if database == nil {
		return
	}
	var existing installer.ContainerRegistry
	err := database.Where("host = ?", installer.DockerHubRegistryHost).Take(&existing).Error
	if err == nil {
		if existing.IsSystem && strings.TrimSpace(existing.DefaultRepo) == "" {
			if upErr := database.Model(&existing).Update("default_repo", installer.DockerHubOfficialRepo).Error; upErr != nil {
				appLogger.Warn(ctx, "failed to backfill docker.io default_repo", zap.Error(upErr))
			}
		}
		return
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		appLogger.Warn(ctx, "failed to check container registry seed", zap.Error(err))
		return
	}
	row := &installer.ContainerRegistry{
		Host:        installer.DockerHubRegistryHost,
		DefaultRepo: installer.DockerHubOfficialRepo,
		IsSystem:    true,
		ProbeStatus: "public",
		ProbeScheme: "https",
	}
	if err := database.Create(row).Error; err != nil {
		appLogger.Warn(ctx, "failed to seed docker.io registry", zap.Error(err))
	}
}
