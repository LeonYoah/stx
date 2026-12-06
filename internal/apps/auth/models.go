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
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/pkg/timex"
)

var (
	ErrUserNotFound           = errors.New("auth: 用户不存在")
	ErrInvalidPassword        = errors.New("auth: 密码错误")
	ErrUserInactive           = errors.New("auth: 用户已禁用")
	ErrEmptyCredentials       = errors.New("auth: 用户名或密码不能为空")
	ErrPasswordTooShort       = errors.New("auth: 密码长度不能少于6位")
	ErrUserAlreadyExists      = errors.New("auth: 用户名已存在")
	ErrDatabaseNotInitialized = errors.New("database not initialized")
)

const DefaultBcryptCost = 10

const DefaultLanguage = "zh"

func NormalizeLanguage(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "en":
		return "en"
	default:
		return DefaultLanguage
	}
}

type User struct {
	ID           uint64 `json:"id" gorm:"primaryKey;autoIncrement"`
	Username     string `json:"username" gorm:"size:255;unique;not null"`
	PasswordHash string `json:"-" gorm:"column:password_hash;size:255"`
	Nickname     string `json:"nickname" gorm:"size:255"`
	Email        string `json:"email" gorm:"size:255;index"`
	Language     string `json:"language" gorm:"size:8;default:zh"`

	Timezone    string     `json:"timezone" gorm:"size:64;default:''"`
	AvatarURL   string     `json:"avatar_url" gorm:"column:avatar_url;size:255"`
	OAuthID     string     `json:"oauth_id" gorm:"column:oauth_id;size:255;index"`
	IsActive    bool       `json:"is_active" gorm:"not null"`
	IsAdmin     bool       `json:"is_admin" gorm:"default:false"`
	LastLoginAt *time.Time `json:"last_login_at"`
	CreatedAt   time.Time  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt   time.Time  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (User) TableName() string {
	return "auth_users"
}

func (u *User) SetPassword(password string, cost int) error {
	if password == "" {
		return ErrEmptyCredentials
	}
	if len(password) < 6 {
		return ErrPasswordTooShort
	}

	if cost <= 0 {
		cost = DefaultBcryptCost
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		return err
	}

	u.PasswordHash = string(hash)
	return nil
}

func (u *User) CheckPassword(password string) bool {
	if password == "" || u.PasswordHash == "" {
		return false
	}

	err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password))
	return err == nil
}

func (u *User) IsValidBcryptHash() bool {
	if u.PasswordHash == "" {
		return false
	}

	if len(u.PasswordHash) < 4 {
		return false
	}
	prefix := u.PasswordHash[:4]
	return prefix == "$2a$" || prefix == "$2b$" || prefix == "$2y$"
}

func FindByUsername(db *gorm.DB, username string) (*User, error) {
	if db == nil {
		return nil, ErrDatabaseNotInitialized
	}
	var user User
	if err := db.Where("username = ?", username).Take(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	return &user, nil
}

func FindByID(db *gorm.DB, id uint64) (*User, error) {
	if db == nil {
		return nil, ErrDatabaseNotInitialized
	}
	var user User
	if err := db.First(&user, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	return &user, nil
}

func (u *User) Create(db *gorm.DB) error {
	if db == nil {
		return ErrDatabaseNotInitialized
	}
	return db.Create(u).Error
}

func DeleteUserCascade(db *gorm.DB, user *User) error {
	if db == nil {
		return ErrDatabaseNotInitialized
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", user.ID).Delete(&CLIToken{}).Error; err != nil {
			return err
		}
		return tx.Delete(user).Error
	})
}
func (u *User) UpdateLastLogin(db *gorm.DB) error {
	if db == nil {
		return ErrDatabaseNotInitialized
	}
	now := time.Now()
	u.LastLoginAt = &now
	return db.Model(u).Update("last_login_at", u.LastLoginAt).Error
}

type UserInfo struct {
	ID       uint64 `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Email    string `json:"email"`
	Language string `json:"language"`
	Timezone string `json:"timezone"`

	SystemTimezone string     `json:"system_timezone"`
	AvatarURL      string     `json:"avatar_url"`
	IsActive       bool       `json:"is_active"`
	IsAdmin        bool       `json:"is_admin"`
	LastLoginAt    *time.Time `json:"last_login_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

func (u *User) ToUserInfo() *UserInfo {
	return &UserInfo{
		ID:             u.ID,
		Username:       u.Username,
		Nickname:       u.Nickname,
		Email:          u.Email,
		Language:       NormalizeLanguage(u.Language),
		Timezone:       u.Timezone,
		SystemTimezone: timex.DisplayTimezone(),
		AvatarURL:      u.AvatarURL,
		IsActive:       u.IsActive,
		IsAdmin:        u.IsAdmin,
		LastLoginAt:    u.LastLoginAt,
		CreatedAt:      u.CreatedAt,
	}
}

func FindByOAuthID(db *gorm.DB, oauthID string) (*User, error) {
	var user User
	err := db.Where("oauth_id = ?", oauthID).Order("id ASC").Take(&user).Error
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "oauth_id") {
		err = db.Where("o_auth_id = ?", oauthID).Order("id ASC").Take(&user).Error
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	return &user, nil
}

func NormalizeTimezone(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", true
	}
	if len(value) > 64 || strings.EqualFold(value, "local") {
		return "", false
	}
	if _, err := time.LoadLocation(value); err != nil {
		return "", false
	}
	return value, true
}
