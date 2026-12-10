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

package monitoring

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/LeonYoah/stx/internal/utils/secretbox"
)

func normalizeNotificationChannelConfig(channelType NotificationChannelType, config *NotificationChannelConfig) (*NotificationChannelConfig, error) {
	if channelType != NotificationChannelTypeEmail {
		return nil, nil
	}
	if config == nil || config.Email == nil {
		return nil, fmt.Errorf("email config is required")
	}
	normalizedEmail := config.Email.Normalize()
	if err := normalizedEmail.Validate(); err != nil {
		return nil, err
	}
	return &NotificationChannelConfig{Email: normalizedEmail}, nil
}

func marshalNotificationChannelConfig(channelType NotificationChannelType, config *NotificationChannelConfig) (string, error) {
	normalized, err := normalizeNotificationChannelConfig(channelType, config)
	if err != nil {
		return "", err
	}
	if normalized == nil {
		return "", nil
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

func unmarshalNotificationChannelConfig(channelType NotificationChannelType, raw string) *NotificationChannelConfig {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || channelType != NotificationChannelTypeEmail {
		return nil
	}

	var config NotificationChannelConfig
	if err := json.Unmarshal([]byte(trimmed), &config); err != nil {
		return nil
	}
	if config.Email == nil {
		return nil
	}
	normalized := config.Email.Normalize()
	_ = decryptNotificationEmailPassword(normalized)
	return &NotificationChannelConfig{Email: normalized}
}

func encryptNotificationChannelForStorage(channel *NotificationChannel) error {
	if channel == nil {
		return nil
	}
	if strings.TrimSpace(channel.Secret) != "" {
		encrypted, err := secretbox.Encrypt(channel.Secret)
		if err != nil {
			return err
		}
		channel.Secret = encrypted
	}
	config := unmarshalNotificationChannelConfig(channel.Type, channel.ConfigJSON)
	if config == nil || config.Email == nil || strings.TrimSpace(config.Email.Password) == "" {
		return nil
	}
	encrypted, err := secretbox.Encrypt(config.Email.Password)
	if err != nil {
		return err
	}
	config.Email.Password = encrypted
	payload, err := json.Marshal(config)
	if err != nil {
		return err
	}
	channel.ConfigJSON = string(payload)
	return nil
}

func decryptNotificationEmailPassword(email *NotificationChannelEmailConfig) error {
	if email == nil {
		return nil
	}
	decrypted, err := secretbox.Decrypt(email.Password)
	if err != nil {
		return err
	}
	email.Password = decrypted
	return nil
}

func decryptNotificationChannelSecrets(channel *NotificationChannel) error {
	if channel == nil {
		return nil
	}
	decrypted, err := secretbox.Decrypt(channel.Secret)
	if err != nil {
		return err
	}
	channel.Secret = decrypted
	config := unmarshalNotificationChannelConfig(channel.Type, channel.ConfigJSON)
	if config == nil {
		return nil
	}
	if err := decryptNotificationEmailPassword(config.Email); err != nil {
		return err
	}
	payload, err := json.Marshal(config)
	if err != nil {
		return err
	}
	channel.ConfigJSON = string(payload)
	return nil
}

func deriveNotificationChannelEndpoint(channelType NotificationChannelType, endpoint string, config *NotificationChannelConfig) string {
	if channelType != NotificationChannelTypeEmail {
		return strings.TrimSpace(endpoint)
	}
	if config == nil || config.Email == nil {
		return strings.TrimSpace(endpoint)
	}
	return fmt.Sprintf("%s:%d", config.Email.Host, config.Email.Port)
}

func buildNotificationChannelFromUpsertRequest(req *UpsertNotificationChannelRequest) (*NotificationChannel, error) {
	if req == nil {
		return nil, fmt.Errorf("notification channel request is required")
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	channel := &NotificationChannel{
		Name:        strings.TrimSpace(req.Name),
		Type:        req.Type,
		Enabled:     enabled,
		Description: strings.TrimSpace(req.Description),
	}
	if channel.Type == NotificationChannelTypeEmail {
		configJSON, err := marshalNotificationChannelConfig(channel.Type, req.Config)
		if err != nil {
			return nil, err
		}
		channel.ConfigJSON = configJSON
		channel.Endpoint = deriveNotificationChannelEndpoint(channel.Type, req.Endpoint, req.Config)
		channel.Secret = ""
		return channel, nil
	}

	channel.Endpoint = strings.TrimSpace(req.Endpoint)
	channel.Secret = strings.TrimSpace(req.Secret)
	channel.ConfigJSON = ""
	return channel, nil
}
