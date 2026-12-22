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

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"gorm.io/gorm"
)

func migrateVariableEnvironment(database *gorm.DB) error {
	model := &syncapp.GlobalVariable{}
	m := database.Migrator()
	if !m.HasIndex(model, "uidx_sync_variable_key_env") {
		return errors.New("missing variable environment unique index")
	}
	old := database.NamingStrategy.IndexName(model.TableName(), "key")
	if m.HasIndex(model, old) {
		if err := m.DropIndex(model, old); err != nil {
			return err
		}
		if m.HasIndex(model, old) {
			return errors.New("legacy variable key index still exists")
		}
	}
	return nil
}
