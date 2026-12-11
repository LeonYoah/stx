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

package cluster

import (
	"context"
	"errors"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

type localizedMaskedSecretRestoreError struct {
	ctx   context.Context
	cause error
}

func (e *localizedMaskedSecretRestoreError) Error() string {
	return locale.Pick(e.ctx,
		"配置中的掩码密钥无法按当前配置还原，请显式填写新密钥",
		"masked secrets in the configuration cannot be restored from the current configuration; provide the new secret explicitly")
}

func (e *localizedMaskedSecretRestoreError) Unwrap() error {
	return e.cause
}

var ErrInvalidEncryptedSecretInput = errors.New("invalid encrypted secret input")

type invalidEncryptedSecretInputError struct {
	ctx   context.Context
	path  string
	cause error
}

func (e *invalidEncryptedSecretInputError) Error() string {
	return locale.Pick(e.ctx,
		"密钥不能使用无法解密的密文格式",
		"secret values cannot use ciphertext that cannot be decrypted") + ": " + e.path
}

func (e *invalidEncryptedSecretInputError) Unwrap() error {
	return e.cause
}

func newInvalidEncryptedSecretInputError(ctx context.Context, path string) error {
	return &invalidEncryptedSecretInputError{ctx: ctx, path: path, cause: ErrInvalidEncryptedSecretInput}
}

func localizeMaskedSecretRestoreError(ctx context.Context, err error) error {
	if err == nil || !errors.Is(err, audit.ErrMaskedSecretCannotBeRestored) {
		return err
	}
	return &localizedMaskedSecretRestoreError{ctx: ctx, cause: err}
}
