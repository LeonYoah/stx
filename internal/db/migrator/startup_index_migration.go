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
	"errors"
	"log"

	"github.com/LeonYoah/stx/internal/apps/plugin"
	"github.com/LeonYoah/stx/internal/apps/stupgrade"
	"gorm.io/gorm"
)

const startupUniqueIndexRebuildMigrationName = "startup_unique_index_rebuild_v1"

type startupUniqueIndexTarget struct {
	model interface{}
	name  string
}

func migrateStartupUniqueIndexes(database *gorm.DB) error {
	if database == nil {
		return nil
	}
	if err := database.AutoMigrate(&SchemaFlag{}); err != nil {
		return err
	}
	applied, err := schemaMigrationApplied(database, startupUniqueIndexRebuildMigrationName)
	if err != nil || applied {
		return err
	}

	targets := []startupUniqueIndexTarget{
		{model: &stupgrade.UpgradeTaskStep{}, name: "idx_st_upgrade_task_step_code"},
		{model: &plugin.PluginDependencyConfig{}, name: "idx_plugin_dep"},
		{model: &plugin.PluginDependencyDisable{}, name: "idx_plugin_dep_disable"},
	}
	succeeded := true
	for _, target := range targets {
		if err := rebuildStartupUniqueIndex(database, target.model, target.name); err != nil {
			succeeded = false
			log.Printf("[Database] failed to rebuild %s: %v\n", target.name, err)
		}
	}
	if !succeeded {
		return nil
	}
	return markSchemaMigrationApplied(database, startupUniqueIndexRebuildMigrationName, "rebuild legacy startup unique indexes once")
}

func rebuildStartupUniqueIndex(database *gorm.DB, model interface{}, name string) error {
	migrator := database.Migrator()
	var dropErr error
	if migrator.HasIndex(model, name) {
		dropErr = migrator.DropIndex(model, name)
	}
	createErr := migrator.CreateIndex(model, name)
	return errors.Join(dropErr, createErr)
}
