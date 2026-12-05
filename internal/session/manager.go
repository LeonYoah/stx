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

package session

import (
	"context"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"go.uber.org/zap"
)

var Store SessionStore

var GinStore sessions.Store

type StoreType string

const (
	StoreTypeMemory StoreType = "memory"
)

func InitSessionStore() error {
	appConfig := config.Config.App
	logger.Debug(context.Background(), "session store initialized", zap.String("store", string(StoreTypeMemory)))
	return initMemoryStore(appConfig)
}

func initMemoryStore(appConfig config.AppConfig) error {
	Store = NewMemoryStore()

	ginStore := cookie.NewStore([]byte(appConfig.SessionSecret))
	ginStore.Options(sessions.Options{
		Path:     "/",
		Domain:   appConfig.SessionDomain,
		MaxAge:   appConfig.SessionAge,
		HttpOnly: appConfig.SessionHttpOnly,
		Secure:   appConfig.SessionSecure,
	})

	GinStore = ginStore
	return nil
}

func GetStoreType() StoreType {
	return StoreTypeMemory
}
