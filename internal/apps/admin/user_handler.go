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

package admin

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type ListUsersRequest struct {
	Current  int    `json:"current" form:"current" binding:"min=1"`
	Size     int    `json:"size" form:"size" binding:"min=1,max=100"`
	Username string `json:"username" form:"username"`
	IsActive *bool  `json:"is_active" form:"is_active"`
	IsAdmin  *bool  `json:"is_admin" form:"is_admin"`
}

type ListUsersResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     *struct {
		Total int64            `json:"total"`
		Users []*auth.UserInfo `json:"users"`
	} `json:"data"`
}

// @Tags admin
// @Param request query ListUsersRequest true "request query"
// @Produce json
// @Success 200 {object} ListUsersResponse
// @Router /api/v1/admin/users [get]
func ListUsersHandler(c *gin.Context) {
	req := &ListUsersRequest{}
	if err := c.ShouldBindQuery(req); err != nil {
		c.JSON(http.StatusBadRequest, ListUsersResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	offset := (req.Current - 1) * req.Size
	database := db.GetDB(c.Request.Context())
	if database == nil {
		c.JSON(http.StatusInternalServerError, ListUsersResponse{ErrorMsg: "database not initialized"})
		return
	}
	query := database.Model(&auth.User{})

	if req.Username != "" {
		query = query.Where("LOWER(username) LIKE LOWER(?)", req.Username+"%")
	}
	if req.IsActive != nil {
		query = query.Where("is_active = ?", *req.IsActive)
	}
	if req.IsAdmin != nil {
		query = query.Where("is_admin = ?", *req.IsAdmin)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, ListUsersResponse{ErrorMsg: err.Error()})
		return
	}

	var users []auth.User
	if err := query.Order("created_at DESC").Offset(offset).Limit(req.Size).Find(&users).Error; err != nil {
		c.JSON(http.StatusInternalServerError, ListUsersResponse{ErrorMsg: err.Error()})
		return
	}

	userInfos := make([]*auth.UserInfo, len(users))
	for i, u := range users {
		userInfos[i] = u.ToUserInfo()
	}

	c.JSON(http.StatusOK, ListUsersResponse{
		Data: &struct {
			Total int64            `json:"total"`
			Users []*auth.UserInfo `json:"users"`
		}{
			Total: total,
			Users: userInfos,
		},
	})
}

type CreateUserRequest struct {
	Username string `json:"username" binding:"required,min=3,max=50"`
	Password string `json:"password" binding:"required,min=6,max=100"`
	Nickname string `json:"nickname" binding:"max=100"`
	Email    string `json:"email" binding:"omitempty,max=255,email"`
	IsAdmin  bool   `json:"is_admin"`
}

type CreateUserResponse struct {
	ErrorMsg string         `json:"error_msg"`
	Data     *auth.UserInfo `json:"data"`
}

// @Tags admin
// @Accept json
// @Produce json
// @Param request body CreateUserRequest true "创建用户请求"
// @Success 200 {object} CreateUserResponse
// @Router /api/v1/admin/users [post]
func CreateUserHandler(c *gin.Context) {
	var req CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CreateUserResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	database := db.GetDB(c.Request.Context())
	_, err := auth.FindByUsername(database, req.Username)
	if err == nil {
		c.JSON(http.StatusBadRequest, CreateUserResponse{ErrorMsg: "用户名已存在"})
		return
	}

	user := &auth.User{
		Username: req.Username,
		Nickname: strings.TrimSpace(req.Nickname),
		Email:    strings.TrimSpace(req.Email),
		IsActive: true,
		IsAdmin:  req.IsAdmin,
	}

	if err := user.SetPassword(req.Password, config.GetAuthConfig().BcryptCost); err != nil {
		c.JSON(http.StatusBadRequest, CreateUserResponse{ErrorMsg: err.Error()})
		return
	}

	if err := user.Create(database); err != nil {
		c.JSON(http.StatusInternalServerError, CreateUserResponse{ErrorMsg: err.Error()})
		return
	}

	auditRepo := audit.NewRepository(database)
	_ = audit.RecordFromGin(c, auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"create", "user", strconv.FormatUint(uint64(user.ID), 10), user.Username, audit.AuditDetails{"trigger": "manual"})
	logger.InfoF(c.Request.Context(), "[Admin] 创建用户成功: %s", user.Username)
	c.JSON(http.StatusOK, CreateUserResponse{Data: user.ToUserInfo()})
}

type UpdateUserRequest struct {
	Nickname string  `json:"nickname" binding:"max=100"`
	Password string  `json:"password" binding:"omitempty,min=6,max=100"`
	Email    *string `json:"email" binding:"omitempty,max=255,email"`
	IsActive *bool   `json:"is_active"`
	IsAdmin  *bool   `json:"is_admin"`
}

var (
	ErrCannotDeactivateSelf = errors.New("不能停用当前登录用户")
	ErrCannotRevokeOwnAdmin = errors.New("不能取消当前登录用户的管理员权限")
)

func ValidateSelfUpdate(actorID, targetID uint64, req *UpdateUserRequest) error {
	if req == nil || actorID == 0 || actorID != targetID {
		return nil
	}
	if req.IsActive != nil && !*req.IsActive {
		return ErrCannotDeactivateSelf
	}
	if req.IsAdmin != nil && !*req.IsAdmin {
		return ErrCannotRevokeOwnAdmin
	}
	return nil
}

type UpdateUserResponse struct {
	ErrorMsg string         `json:"error_msg"`
	Data     *auth.UserInfo `json:"data"`
}

// @Tags admin
// @Accept json
// @Produce json
// @Param id path int true "用户ID"
// @Param request body UpdateUserRequest true "更新用户请求"
// @Success 200 {object} UpdateUserResponse
// @Router /api/v1/admin/users/{id} [put]
func UpdateUserHandler(c *gin.Context) {
	userID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, UpdateUserResponse{ErrorMsg: "无效的用户 ID"})
		return
	}

	var req UpdateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, UpdateUserResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if err := ValidateSelfUpdate(auth.GetUserIDFromContext(c), userID, &req); err != nil {
		c.JSON(http.StatusBadRequest, UpdateUserResponse{ErrorMsg: err.Error()})
		return
	}

	database := db.GetDB(c.Request.Context())
	user, statusCode, errMsg := findAdminTargetUser(c.Request.Context(), userID)
	if errMsg != "" {
		c.JSON(statusCode, UpdateUserResponse{ErrorMsg: errMsg})
		return
	}

	updates := make(map[string]interface{})
	if req.Nickname != "" {
		updates["nickname"] = strings.TrimSpace(req.Nickname)
	}
	if req.Email != nil {
		updates["email"] = strings.TrimSpace(*req.Email)
	}
	if req.IsActive != nil {
		updates["is_active"] = *req.IsActive
	}
	if req.IsAdmin != nil {
		updates["is_admin"] = *req.IsAdmin
	}

	if req.Password != "" {
		if err := user.SetPassword(req.Password, config.GetAuthConfig().BcryptCost); err != nil {
			c.JSON(http.StatusBadRequest, UpdateUserResponse{ErrorMsg: err.Error()})
			return
		}
		updates["password_hash"] = user.PasswordHash
	}

	if len(updates) > 0 {
		if err := database.Model(user).Updates(updates).Error; err != nil {
			c.JSON(http.StatusInternalServerError, UpdateUserResponse{ErrorMsg: err.Error()})
			return
		}
	}

	user, statusCode, errMsg = findAdminTargetUser(c.Request.Context(), userID)
	if errMsg != "" {
		c.JSON(statusCode, UpdateUserResponse{ErrorMsg: errMsg})
		return
	}

	auditRepo := audit.NewRepository(database)
	_ = audit.RecordFromGin(c, auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"update", "user", strconv.FormatUint(userID, 10), user.Username, audit.AuditDetails{"trigger": "manual"})
	logger.InfoF(c.Request.Context(), "[Admin] 更新用户成功: %s", user.Username)
	c.JSON(http.StatusOK, UpdateUserResponse{Data: user.ToUserInfo()})
}

type DeleteUserResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     any    `json:"data"`
}

// @Tags admin
// @Produce json
// @Param id path int true "用户ID"
// @Success 200 {object} DeleteUserResponse
// @Router /api/v1/admin/users/{id} [delete]
func DeleteUserHandler(c *gin.Context) {
	userID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, DeleteUserResponse{ErrorMsg: "无效的用户 ID"})
		return
	}

	database := db.GetDB(c.Request.Context())
	user, statusCode, errMsg := findAdminTargetUser(c.Request.Context(), userID)
	if errMsg != "" {
		c.JSON(statusCode, DeleteUserResponse{ErrorMsg: errMsg})
		return
	}

	currentUserID := auth.GetUserIDFromContext(c)
	if userID == currentUserID {
		c.JSON(http.StatusBadRequest, DeleteUserResponse{ErrorMsg: "不能删除当前登录用户"})
		return
	}

	if err := auth.DeleteUserCascade(database, user); err != nil {
		c.JSON(http.StatusInternalServerError, DeleteUserResponse{ErrorMsg: err.Error()})
		return
	}

	auditRepo := audit.NewRepository(database)
	_ = audit.RecordFromGin(c, auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"delete", "user", strconv.FormatUint(userID, 10), user.Username, audit.AuditDetails{"trigger": "manual"})
	logger.InfoF(c.Request.Context(), "[Admin] 删除用户成功: %s", user.Username)
	c.JSON(http.StatusOK, DeleteUserResponse{})
}

type GetUserResponse struct {
	ErrorMsg string         `json:"error_msg"`
	Data     *auth.UserInfo `json:"data"`
}

// @Tags admin
// @Produce json
// @Param id path int true "用户ID"
// @Success 200 {object} GetUserResponse
// @Router /api/v1/admin/users/{id} [get]
func GetUserHandler(c *gin.Context) {
	userID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetUserResponse{ErrorMsg: "无效的用户 ID"})
		return
	}

	user, statusCode, errMsg := findAdminTargetUser(c.Request.Context(), userID)
	if errMsg != "" {
		c.JSON(statusCode, GetUserResponse{ErrorMsg: errMsg})
		return
	}

	c.JSON(http.StatusOK, GetUserResponse{Data: user.ToUserInfo()})
}

func findAdminTargetUser(ctx context.Context, userID uint64) (*auth.User, int, string) {
	user, err := auth.FindByID(db.GetDB(ctx), userID)
	if err == nil {
		return user, 0, ""
	}
	if errors.Is(err, auth.ErrUserNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, http.StatusNotFound, "用户不存在"
	}
	logger.Error(ctx, "failed to load target user",
		zap.Uint64("user_id", userID),
		zap.Error(err),
	)
	return nil, http.StatusInternalServerError, auth.ErrMsgInternalError
}
