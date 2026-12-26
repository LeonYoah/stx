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

package migrator

import (
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/environment"
)

func migrateClusterEnvironment(database *gorm.DB) error {
	const flag = "cluster_environment_v1"
	return database.Transaction(func(tx *gorm.DB) error {
		applied, err := schemaMigrationApplied(tx, flag)
		if err != nil || applied {
			return err
		}
		var rows []struct {
			ID     uint
			Config []byte
		}
		if err := tx.Model(&cluster.Cluster{}).Select("id", "config").Where("environment = ? AND config IS NOT NULL", "").Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			var cfg cluster.ClusterConfig
			if err := cfg.Scan(row.Config); err != nil {
				continue
			}
			if env := environment.Legacy(cfg); env != "" {
				if err := tx.Model(&cluster.Cluster{}).Where("id = ? AND environment = ?", row.ID, "").UpdateColumn("environment", env).Error; err != nil {
					return err
				}
			}
		}
		return markSchemaMigrationApplied(tx, flag, "Backfill cluster environment once")
	})
}

func migrateResourceEnvironmentDefaultDev(database *gorm.DB) error {
	const flag = "resource_environment_default_dev_v1"
	return database.Transaction(func(tx *gorm.DB) error {
		applied, err := schemaMigrationApplied(tx, flag)
		if err != nil || applied {
			return err
		}
		for _, table := range []string{"clusters", "hosts", "sync_scheduler_connections"} {
			if !tx.Migrator().HasTable(table) || !tx.Migrator().HasColumn(table, "environment") {
				continue
			}
			if err := tx.Table(table).Where("environment = ? OR environment IS NULL", "").Update("environment", environment.Default).Error; err != nil {
				return err
			}
		}
		return markSchemaMigrationApplied(tx, flag, "Default empty resource environments to dev once")
	})
}
