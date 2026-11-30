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
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"gorm.io/gorm"
)

func schemaMigrationApplied(database *gorm.DB, name string) (bool, error) {
	var count int64
	if err := database.Model(&SchemaFlag{}).Where("name = ?", name).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func markSchemaMigrationApplied(database *gorm.DB, name, detail string) error {
	return database.Create(&SchemaFlag{Name: name, Detail: detail, AppliedAt: timex.Now()}).Error
}
