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

package auth

import (
	"net/http"
	"net/mail"
	"strings"

	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

const (
	SessionKeyUserID   = "user_id"
	SessionKeyUsername = "username"
)

const (
	ErrMsgInvalidCredentials = "用户名或密码错误"
	ErrMsgEmptyCredentials   = "用户名和密码不能为空"
	ErrMsgUserInactive       = "用户账户已禁用"
	ErrMsgSessionError       = "会话错误"
	ErrMsgInternalError      = "内部服务器错误"
	ErrMsgCLIHeaderRequired  = "缺少 CLI 请求标识"
	ErrMsgCLITokenInvalid    = "CLI 令牌无效或已过期"
)

type LoginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

type LoginResponse struct {
	ErrorMsg string      `json:"error_msg"`
	Data     interface{} `json:"data"`
}

type UserInfoResponse struct {
	ErrorMsg string    `json:"error_msg"`
	Data     *UserInfo `json:"data"`
}

type LogoutResponse struct {
	ErrorMsg string      `json:"error_msg"`
	Data     interface{} `json:"data"`
}

type UpdateProfileRequest struct {
	Email    string  `json:"email" binding:"omitempty,max=255"`
	Language string  `json:"language" binding:"omitempty,oneof=zh en"`
	Timezone *string `json:"timezone"`
}

type UpdateProfileResponse struct {
	ErrorMsg string    `json:"error_msg"`
	Data     *UserInfo `json:"data"`
}

// @Tags auth
// @Accept json
// @Produce json
// @Param request body LoginRequest true "登录请求"
// @Success 200 {object} LoginResponse
// @Router /api/v1/auth/login [post]
func Login(c *gin.Context) {
	var req LoginRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, LoginResponse{ErrorMsg: ErrMsgEmptyCredentials})
		return
	}

	username := strings.TrimSpace(req.Username)
	password := req.Password

	if username == "" || password == "" {
		c.JSON(http.StatusBadRequest, LoginResponse{ErrorMsg: ErrMsgEmptyCredentials})
		return
	}

	user, err := FindByUsername(db.GetDB(c.Request.Context()), username)
	if err != nil {
		logger.InfoF(c.Request.Context(), "[Auth] 登录失败 - 用户不存在: %s", username)
		c.JSON(http.StatusUnauthorized, LoginResponse{ErrorMsg: ErrMsgInvalidCredentials})
		return
	}

	if !user.CheckPassword(password) {
		logger.InfoF(c.Request.Context(), "[Auth] 登录失败 - 密码错误: %s", username)
		c.JSON(http.StatusUnauthorized, LoginResponse{ErrorMsg: ErrMsgInvalidCredentials})
		return
	}

	if !user.IsActive {
		logger.InfoF(c.Request.Context(), "[Auth] 登录失败 - 用户已禁用: %s", username)
		c.JSON(http.StatusForbidden, LoginResponse{ErrorMsg: ErrMsgUserInactive})
		return
	}

	if err := user.UpdateLastLogin(db.GetDB(c.Request.Context())); err != nil {
		logger.ErrorF(c.Request.Context(), "[Auth] 更新最后登录时间失败: %v", err)
	}

	session := sessions.Default(c)
	session.Set(SessionKeyUserID, user.ID)
	session.Set(SessionKeyUsername, user.Username)
	if err := session.Save(); err != nil {
		logger.ErrorF(c.Request.Context(), "[Auth] 保存会话失败: %v", err)
		c.JSON(http.StatusInternalServerError, LoginResponse{ErrorMsg: ErrMsgSessionError})
		return
	}

	logger.InfoF(c.Request.Context(), "[Auth] 登录成功: %d %s", user.ID, user.Username)
	c.JSON(http.StatusOK, LoginResponse{Data: user.ToUserInfo()})
}

// @Tags auth
// @Produce json
// @Success 200 {object} LogoutResponse
// @Router /api/v1/auth/logout [post]
func Logout(c *gin.Context) {
	session := sessions.Default(c)

	userID := session.Get(SessionKeyUserID)
	username := session.Get(SessionKeyUsername)

	session.Clear()
	if err := session.Save(); err != nil {
		logger.ErrorF(c.Request.Context(), "[Auth] 清除会话失败: %v", err)
		c.JSON(http.StatusInternalServerError, LogoutResponse{ErrorMsg: ErrMsgSessionError})
		return
	}

	logger.InfoF(c.Request.Context(), "[Auth] 登出成功: %v %v", userID, username)
	c.JSON(http.StatusOK, LogoutResponse{})
}

// @Tags auth
// @Produce json
// @Success 200 {object} UserInfoResponse
// @Router /api/v1/auth/user-info [get]
func GetUserInfo(c *gin.Context) {
	userID := GetUserIDFromContext(c)
	if userID == 0 {
		c.JSON(http.StatusUnauthorized, UserInfoResponse{ErrorMsg: "未登录"})
		return
	}

	user, err := FindByID(db.GetDB(c.Request.Context()), userID)
	if err != nil {
		logger.ErrorF(c.Request.Context(), "[Auth] 获取用户信息失败: %v", err)
		c.JSON(http.StatusInternalServerError, UserInfoResponse{ErrorMsg: ErrMsgInternalError})
		return
	}

	c.JSON(http.StatusOK, UserInfoResponse{Data: user.ToUserInfo()})
}

// @Tags auth
// @Accept json
// @Produce json
// @Param request body UpdateProfileRequest true "更新个人信息请求"
// @Success 200 {object} UpdateProfileResponse
// @Router /api/v1/auth/profile [put]
func UpdateProfile(c *gin.Context) {
	userID := GetUserIDFromContext(c)
	if userID == 0 {
		c.JSON(http.StatusUnauthorized, UpdateProfileResponse{ErrorMsg: "未登录"})
		return
	}

	var req UpdateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, UpdateProfileResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	email := strings.TrimSpace(req.Email)
	language := NormalizeLanguage(req.Language)
	hasEmail := email != ""
	hasLanguage := strings.TrimSpace(req.Language) != ""
	hasTimezone := req.Timezone != nil
	timezone := ""
	if hasTimezone {
		normalized, ok := NormalizeTimezone(*req.Timezone)
		if !ok {
			c.JSON(http.StatusBadRequest, UpdateProfileResponse{ErrorMsg: locale.Pick(c.Request.Context(), "时区不合法", "Invalid timezone")})
			return
		}
		timezone = normalized
	}
	if !hasEmail && !hasLanguage && !hasTimezone {
		c.JSON(http.StatusBadRequest, UpdateProfileResponse{ErrorMsg: locale.Pick(c.Request.Context(), "至少提供一个可更新字段", "At least one field is required")})
		return
	}
	if hasEmail {
		if _, err := mail.ParseAddress(email); err != nil {
			c.JSON(http.StatusBadRequest, UpdateProfileResponse{ErrorMsg: locale.Pick(c.Request.Context(), "邮箱格式不正确", "Invalid email format")})
			return
		}
	}
	if hasLanguage && language == "" {
		c.JSON(http.StatusBadRequest, UpdateProfileResponse{ErrorMsg: locale.Pick(c.Request.Context(), "语言不合法", "Invalid language")})
		return
	}

	user, err := FindByID(db.GetDB(c.Request.Context()), userID)
	if err != nil {
		logger.ErrorF(c.Request.Context(), "[Auth] 更新个人信息失败，用户不存在: %d, %v", userID, err)
		c.JSON(http.StatusNotFound, UpdateProfileResponse{ErrorMsg: "用户不存在"})
		return
	}

	updates := make(map[string]interface{}, 3)
	if hasEmail {
		updates["email"] = email
	}
	if hasLanguage {
		updates["language"] = language
	}
	if hasTimezone {
		updates["timezone"] = timezone
	}

	database := db.GetDB(c.Request.Context())
	if database == nil {
		c.JSON(http.StatusInternalServerError, UpdateProfileResponse{ErrorMsg: ErrMsgInternalError})
		return
	}
	if err := database.
		Model(user).
		Updates(updates).Error; err != nil {
		logger.ErrorF(c.Request.Context(), "[Auth] 更新个人信息失败: user_id=%d err=%v", userID, err)
		c.JSON(http.StatusInternalServerError, UpdateProfileResponse{ErrorMsg: ErrMsgInternalError})
		return
	}

	if hasEmail {
		user.Email = email
	}
	if hasLanguage {
		user.Language = language
	}
	if hasTimezone {
		user.Timezone = timezone
	}
	logger.InfoF(c.Request.Context(), "[Auth] 更新个人信息成功: user_id=%d email_updated=%t language_updated=%t timezone_updated=%t", userID, hasEmail, hasLanguage, hasTimezone)
	c.JSON(http.StatusOK, UpdateProfileResponse{Data: user.ToUserInfo()})
}

func GetUserIDFromContext(c *gin.Context) uint64 {
	if user := GetUserFromContext(c); user != nil {
		return user.ID
	}
	session := sessions.Default(c)
	userID := session.Get(SessionKeyUserID)
	if userID == nil {
		return 0
	}

	switch v := userID.(type) {
	case uint64:
		return v
	case int64:
		return uint64(v)
	case int:
		return uint64(v)
	case float64:
		return uint64(v)
	default:
		return 0
	}
}

func GetUsernameFromContext(c *gin.Context) string {
	if user := GetUserFromContext(c); user != nil {
		return user.Username
	}
	session := sessions.Default(c)
	username := session.Get(SessionKeyUsername)
	if username == nil {
		return ""
	}
	if s, ok := username.(string); ok {
		return s
	}
	return ""
}
