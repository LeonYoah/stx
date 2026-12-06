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

package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type GetLoginURLResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     string `json:"data"`
}

func loadOAuthPendingStates(ginSession sessions.Session) map[string]int64 {
	rawValue, ok := ginSession.Get(OAuthPendingStatesSessionKey).(string)
	if !ok || strings.TrimSpace(rawValue) == "" {
		return map[string]int64{}
	}

	var states map[string]int64
	if err := json.Unmarshal([]byte(rawValue), &states); err != nil {
		return map[string]int64{}
	}
	if states == nil {
		return map[string]int64{}
	}
	return states
}

func pruneOAuthPendingStates(states map[string]int64, now time.Time) map[string]int64 {
	if len(states) == 0 {
		return map[string]int64{}
	}

	cleaned := make(map[string]int64, len(states))
	currentUnix := now.Unix()
	for state, expiresAt := range states {
		if expiresAt > currentUnix {
			cleaned[state] = expiresAt
		}
	}
	return cleaned
}

func writeOAuthPendingStates(ginSession sessions.Session, states map[string]int64) error {
	if len(states) == 0 {
		ginSession.Delete(OAuthPendingStatesSessionKey)
		return nil
	}

	payload, err := json.Marshal(states)
	if err != nil {
		return err
	}
	ginSession.Set(OAuthPendingStatesSessionKey, string(payload))
	return nil
}

// @Tags oauth
// @Param provider query string false "OAuth provider (github, google)"
// @Produce json
// @Success 200 {object} GetLoginURLResponse
// @Router /api/v1/oauth/login [get]
func GetLoginURL(c *gin.Context) {
	providerStr := c.Query("provider")
	if providerStr == "" {
		providerStr = "github"
	}

	provider := OAuthProvider(strings.ToLower(providerStr))

	if !IsProviderEnabled(provider) {
		c.JSON(http.StatusBadRequest, GetLoginURLResponse{
			ErrorMsg: fmt.Sprintf("OAuth provider '%s' is not enabled", provider),
		})
		return
	}

	oauthConfig, err := GetProvider(provider)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetLoginURLResponse{ErrorMsg: err.Error()})
		return
	}

	state := fmt.Sprintf("%s:%s", provider, uuid.NewString())

	ginSession := sessions.Default(c)
	now := time.Now()
	pendingStates := pruneOAuthPendingStates(loadOAuthPendingStates(ginSession), now)
	pendingStates[state] = now.Add(OAuthStateCacheKeyExpiration).Unix()
	if err := writeOAuthPendingStates(ginSession, pendingStates); err != nil {
		c.JSON(http.StatusInternalServerError, GetLoginURLResponse{ErrorMsg: err.Error()})
		return
	}
	if err := ginSession.Save(); err != nil {
		c.JSON(http.StatusInternalServerError, GetLoginURLResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, GetLoginURLResponse{Data: oauthConfig.AuthCodeURL(state)})
}

type CallbackRequest struct {
	State string `json:"state"`
	Code  string `json:"code"`
}

type CallbackResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     any    `json:"data"`
}

// @Tags oauth
// @Param request body CallbackRequest true "request body"
// @Produce json
// @Success 200 {object} CallbackResponse
// @Router /api/v1/oauth/callback [post]
func Callback(c *gin.Context) {
	var req CallbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CallbackResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	ginSession := sessions.Default(c)
	now := time.Now()
	pendingStates := pruneOAuthPendingStates(loadOAuthPendingStates(ginSession), now)
	if expiresAt, ok := pendingStates[req.State]; !ok || expiresAt <= now.Unix() {
		c.JSON(http.StatusBadRequest, CallbackResponse{ErrorMsg: InvalidState})
		return
	}

	delete(pendingStates, req.State)
	if err := writeOAuthPendingStates(ginSession, pendingStates); err != nil {
		c.JSON(http.StatusInternalServerError, CallbackResponse{ErrorMsg: err.Error()})
		return
	}
	if err := ginSession.Save(); err != nil {
		c.JSON(http.StatusInternalServerError, CallbackResponse{ErrorMsg: err.Error()})
		return
	}

	parts := strings.SplitN(req.State, ":", 2)
	if len(parts) != 2 {
		c.JSON(http.StatusBadRequest, CallbackResponse{ErrorMsg: "Invalid state format"})
		return
	}
	provider := OAuthProvider(parts[0])

	oauthConfig, err := GetProvider(provider)
	if err != nil {
		c.JSON(http.StatusBadRequest, CallbackResponse{ErrorMsg: err.Error()})
		return
	}

	token, err := oauthConfig.Exchange(c.Request.Context(), req.Code)
	if err != nil {
		c.JSON(http.StatusInternalServerError, CallbackResponse{
			ErrorMsg: fmt.Sprintf("Failed to exchange token: %v", err),
		})
		return
	}

	userInfo, err := FetchUserInfo(c.Request.Context(), provider, token)
	if err != nil {
		c.JSON(http.StatusInternalServerError, CallbackResponse{
			ErrorMsg: fmt.Sprintf("Failed to fetch user info: %v", err),
		})
		return
	}

	user, err := findOrCreateOAuthUser(c.Request.Context(), userInfo)
	if err != nil {
		c.JSON(http.StatusInternalServerError, CallbackResponse{ErrorMsg: err.Error()})
		return
	}

	ginSession.Set(UserIDKey, user.ID)
	ginSession.Set(UserNameKey, user.Username)
	if err := ginSession.Save(); err != nil {
		c.JSON(http.StatusInternalServerError, CallbackResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, CallbackResponse{})
	logger.InfoF(c.Request.Context(), "[OAuthCallback] provider=%s user_id=%d username=%s", provider, user.ID, user.Username)
}

func findOrCreateOAuthUser(ctx context.Context, info *OAuthUserInfo) (*auth.User, error) {
	database := db.GetDB(ctx)
	if database == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var user auth.User
	oauthID := fmt.Sprintf("%s:%s", info.Provider, info.ID)
	tx := database.Where("oauth_id = ?", oauthID).Order("id ASC").Take(&user)
	if tx.Error != nil && strings.Contains(strings.ToLower(tx.Error.Error()), "oauth_id") {
		tx = database.Where("o_auth_id = ?", oauthID).Order("id ASC").Take(&user)
	}

	if tx.Error == nil {
		updates := map[string]any{
			"avatar_url": info.AvatarURL,
		}
		user.AvatarURL = info.AvatarURL
		if info.Name != "" {
			user.Nickname = info.Name
			updates["nickname"] = info.Name
		}
		if trimmedEmail := strings.TrimSpace(info.Email); trimmedEmail != "" {
			user.Email = trimmedEmail
			updates["email"] = trimmedEmail
		}
		if err := database.Model(&user).Updates(updates).Error; err != nil {
			return nil, fmt.Errorf("failed to update user: %w", err)
		}
		return &user, nil
	}
	if !errors.Is(tx.Error, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to query user: %w", tx.Error)
	}

	username := buildOAuthUsername(ctx, database, info)
	user = auth.User{
		Username:  username,
		Nickname:  info.Name,
		Email:     strings.TrimSpace(info.Email),
		OAuthID:   oauthID,
		AvatarURL: info.AvatarURL,
		IsActive:  true,
	}

	if err := database.Create(&user).Error; err != nil {
		return nil, fmt.Errorf("failed to create user: %w", err)
	}

	return &user, nil
}

func buildOAuthUsername(ctx context.Context, database *gorm.DB, info *OAuthUserInfo) string {
	base := strings.TrimSpace(info.Username)
	if base == "" {
		base = fmt.Sprintf("%s_user", info.Provider)
	}

	var count int64
	tx := database.WithContext(ctx).Model(&auth.User{}).Where("username = ?", base).Count(&count)
	if tx.Error != nil || count == 0 {
		return base
	}

	suffix := strings.NewReplacer(":", "_", "@", "_", " ", "_").Replace(fmt.Sprintf("%s_%s", info.Provider, info.ID))
	candidate := fmt.Sprintf("%s_%s", base, suffix)

	tx = database.WithContext(ctx).Model(&auth.User{}).Where("username = ?", candidate).Count(&count)
	if tx.Error != nil || count == 0 {
		return candidate
	}

	return fmt.Sprintf("%s_%d", candidate, time.Now().UnixNano())
}

// @Tags oauth
// @Produce json
// @Success 200 {object} map[string]any
// @Router /api/v1/oauth/providers [get]
func GetEnabledProvidersHandler(c *gin.Context) {
	providers := GetEnabledProviders()
	providerNames := make([]string, len(providers))
	for i, p := range providers {
		providerNames[i] = string(p)
	}
	c.JSON(http.StatusOK, gin.H{
		"error_msg": "",
		"data":      providerNames,
	})
}
