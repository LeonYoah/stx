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
	"github.com/LeonYoah/stx/internal/apps/retention"
	"log"
	"os"
	"strings"
	"time"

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
	"github.com/LeonYoah/stx/internal/apps/stupgrade"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"gorm.io/gorm"
)

func Migrate() {

	if err := db.InitDatabase(); err != nil {
		log.Fatalf("[Database] 初始化数据库失败: %v\n", err)
	}

	if !db.IsDatabaseInitialized() {
		log.Println("[Database] 数据库未启用，跳过迁移")
		return
	}

	if err := MigrateWithDB(db.GetDB(context.Background()), db.GetDatabaseType()); err != nil {
		log.Fatalf("[Database] auto migrate failed: %v\n", err)
	}
	log.Printf("[Database] auto migrate success\n")
}

func MigrateWithDB(database *gorm.DB, dbType string) error {
	if database == nil {
		return errors.New("database connection is nil")
	}

	if database.Migrator().HasTable(&auth.User{}) {
		if database.Migrator().HasColumn(&auth.User{}, "o_auth_id") && !database.Migrator().HasColumn(&auth.User{}, "oauth_id") {
			if err := database.Migrator().RenameColumn(&auth.User{}, "o_auth_id", "oauth_id"); err != nil {
				log.Printf("[Database] failed to rename o_auth_id to oauth_id: %v\n", err)
			}
		}
	}

	if err := database.AutoMigrate(managedModels()...); err != nil {
		return fmt.Errorf("auto migrate failed: %w", err)
	}
	log.Printf("[Database] auto migrate success\n")

	if err := ensureCLITokenExpiresAtNullable(database); err != nil {
		log.Printf("[Database] failed to allow null CLI token expires_at: %v\n", err)
	}

	if database.Migrator().HasTable("container_images") {
		if err := database.Migrator().DropTable("container_images"); err != nil {
			log.Printf("[Database] failed to drop legacy container_images: %v\n", err)
		}
	}
	seedContainerRegistries(database)

	if err := MigrateTimeColumnsToUTC(database, dbType, managedModels(), config.GetDatabaseLegacyTimezone()); err != nil {
		return fmt.Errorf("migrate time columns to utc failed: %w", err)
	}

	if err := ensureMySQLScriptTextColumns(database); err != nil {
		log.Printf("[Database] ensure MySQL script text columns failed: %v\n", err)
	}

	if err := migrateStartupUniqueIndexes(database); err != nil {
		return fmt.Errorf("migrate startup unique indexes failed: %w", err)
	}

	upgradeMigrator := database.Migrator()

	if upgradeMigrator.HasTable(&diagnostics.SeatunnelErrorEvent{}) && !upgradeMigrator.HasIndex(&diagnostics.SeatunnelErrorEvent{}, "idx_diagnostics_error_events_cluster_error_group") {
		if err := upgradeMigrator.CreateIndex(&diagnostics.SeatunnelErrorEvent{}, "idx_diagnostics_error_events_cluster_error_group"); err != nil {
			log.Printf("[Database] failed to create idx_diagnostics_error_events_cluster_error_group: %v\n", err)
		}
	}

	if upgradeMigrator.HasTable(&monitor.ProcessEvent{}) && !upgradeMigrator.HasIndex(&monitor.ProcessEvent{}, "idx_process_events_node_type_created") {
		if err := upgradeMigrator.CreateIndex(&monitor.ProcessEvent{}, "idx_process_events_node_type_created"); err != nil {
			log.Printf("[Database] failed to create idx_process_events_node_type_created: %v\n", err)
		}
	}

	if upgradeMigrator.HasTable(&diagnostics.DiagnosticStepLog{}) && !upgradeMigrator.HasIndex(&diagnostics.DiagnosticStepLog{}, "idx_diag_task_logs_task_created") {
		if err := upgradeMigrator.CreateIndex(&diagnostics.DiagnosticStepLog{}, "idx_diag_task_logs_task_created"); err != nil {
			log.Printf("[Database] failed to create idx_diag_task_logs_task_created: %v\n", err)
		}
	}

	if upgradeMigrator.HasTable(&stupgrade.UpgradeStepLog{}) && !upgradeMigrator.HasIndex(&stupgrade.UpgradeStepLog{}, "idx_upgrade_step_logs_task_created") {
		if err := upgradeMigrator.CreateIndex(&stupgrade.UpgradeStepLog{}, "idx_upgrade_step_logs_task_created"); err != nil {
			log.Printf("[Database] failed to create idx_upgrade_step_logs_task_created: %v\n", err)
		}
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

	if err := MigrateAlertRuleCatalog(database); err != nil {
		return fmt.Errorf("migrate alert rule catalog failed: %w", err)
	}

	if err := InitDefaultAdminUserWithDB(database); err != nil {
		log.Printf("[Database] 初始化默认管理员用户失败: %v\n", err)
	}

	troubleshootingRepo := diagnostics.NewTroubleshootingRepository(database)
	if err := troubleshootingRepo.SeedPresetMemories(context.Background()); err != nil {
		log.Printf("Failed to seed preset troubleshooting memories: %v\n", err)
	}

	if dbType == "mysql" {
		if err := createStoredProceduresWithDB(database); err != nil {
			log.Printf("[Database] create stored procedures failed (may not be supported): %v\n", err)
		}
	} else {
		log.Printf("[Database] 跳过存储过程创建（当前数据库类型: %s）\n", dbType)
	}

	return nil
}

func InitDefaultAdminUserWithDB(database *gorm.DB) error {
	if database == nil {
		return errors.New("database connection is nil")
	}

	authConfig := config.GetAuthConfig()

	var count int64
	if err := database.Model(&auth.User{}).Count(&count).Error; err != nil {
		return err
	}

	if count > 0 {
		log.Println("[Database] 用户表已有数据，跳过默认管理员初始化")
		return nil
	}

	var existingUser auth.User
	err := database.Where("username = ?", authConfig.DefaultAdminUsername).First(&existingUser).Error
	if err == nil {
		log.Printf("[Database] 管理员用户 '%s' 已存在，跳过创建\n", authConfig.DefaultAdminUsername)
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	now := time.Now()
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

	log.Printf("[Database] 成功创建默认管理员用户: %s\n", authConfig.DefaultAdminUsername)
	return nil
}

func initDefaultAdminUser() error {
	return InitDefaultAdminUserWithDB(db.GetDB(context.Background()))
}

func createStoredProceduresWithDB(database *gorm.DB) error {
	if database == nil {
		return errors.New("database instance is nil")
	}

	sqlFile := "support-files/sql/create_dashboard_proc.sql"
	if _, err := os.Stat(sqlFile); os.IsNotExist(err) {

		return nil
	}
	content, err := os.ReadFile(sqlFile)
	if err != nil {
		return err
	}

	sqlContent := string(content)

	sqlContent = strings.Replace(sqlContent, "DELIMITER $$", "", -1)
	sqlContent = strings.Replace(sqlContent, "DELIMITER ;", "", -1)
	sqlContent = strings.Replace(sqlContent, "$$", ";", -1)

	return database.Exec(sqlContent).Error
}

func ensureMySQLScriptTextColumns(database *gorm.DB) error {
	if database == nil || database.Dialector == nil {
		return nil
	}
	if !strings.EqualFold(database.Dialector.Name(), "mysql") {
		return nil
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
	return nil
}

func createStoredProcedures() error {
	return createStoredProceduresWithDB(db.GetDB(context.Background()))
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
		&syncapp.JobTombstone{},
		&syncapp.JobCleanupSettings{},
		&syncapp.EngineEventChannel{},
		&syncapp.EngineEvent{},
		&syncapp.GlobalVariable{},
		&syncapp.CuratedTemplate{},
		&syncapp.PreviewSession{},
		&syncapp.PreviewTable{},
		&syncapp.PreviewRow{},
		&syncapp.SchedulerConnection{},
		&syncapp.TaskSchedulerBinding{},
	}
}

func seedContainerRegistries(database *gorm.DB) {
	if database == nil {
		return
	}
	var existing installer.ContainerRegistry
	err := database.Where("host = ?", installer.DockerHubRegistryHost).First(&existing).Error
	if err == nil {
		if existing.IsSystem && strings.TrimSpace(existing.DefaultRepo) == "" {
			if upErr := database.Model(&existing).Update("default_repo", installer.DockerHubOfficialRepo).Error; upErr != nil {
				log.Printf("[Database] failed to backfill docker.io default_repo: %v\n", upErr)
			}
		}
		return
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("[Database] failed to check container registry seed: %v\n", err)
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
		log.Printf("[Database] failed to seed docker.io registry: %v\n", err)
	}
}
