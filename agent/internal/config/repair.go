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

package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
)

func (m *Manager) backupBytes(root *os.Root, name string, data []byte) (string, error) {
	if err := root.MkdirAll(m.backupDir, 0700); err != nil {
		return "", err
	}
	info, err := root.Lstat(m.backupDir)
	if err != nil || !info.IsDir() {
		return "", precheck.ErrUnsafe
	}
	path := filepath.Join(m.backupDir, fmt.Sprintf("%s.%s.%s.bak", name, time.Now().Format("20060102_150405"), rand.Text()))
	if err := createFile(root, path, data, nil); err != nil {
		return "", err
	}
	return filepath.Join(root.Name(), path), nil
}

func createFile(root *os.Root, path string, data []byte, original os.FileInfo) error {
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			_ = f.Close()
			_ = root.Remove(path)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if original != nil {
		if err = preserveOwner(f, original); err != nil {
			return err
		}
		if err = f.Chmod(original.Mode().Perm()); err != nil {
			return err
		}
	}
	if err = f.Sync(); err != nil {
		return err
	}
	err = f.Close()
	complete = err == nil
	return err
}

type RepairTarget struct {
	Dir, Path, Kind, Version string
	PID                      int
}

func (m *Manager) RepairConfig(target RepairTarget, expected string) (string, error) {
	if !m.writeMu.TryLock() {
		return "", precheck.ErrUnsafe
	}
	defer m.writeMu.Unlock()
	dir := target.Dir
	name := filepath.Base(target.Path)
	if target.PID <= 0 || !filepath.IsAbs(dir) || dir != filepath.Clean(dir) || target.Path != filepath.Join(dir, "config", name) || (!strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml")) || (target.Kind == precheck.Engine) != (name == precheck.EngineFile) {
		return "", precheck.ErrUnsafe
	}
	install, err := os.Lstat(dir)
	if err != nil || !install.IsDir() {
		return "", precheck.ErrUnsafe
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	configDir, err := root.Lstat("config")
	if err != nil || !configDir.IsDir() {
		return "", precheck.ErrUnsafe
	}
	path := filepath.Join("config", name)
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0222 == 0 || info.Mode().Perm()&0444 == 0 || info.Size() > precheck.MaxSize {
		return "", precheck.ErrUnsafe
	}
	original, err := root.ReadFile(path)
	if err != nil {
		return "", err
	}
	updated, err := precheck.Repair(target.Kind, target.Version, original)
	if err != nil {
		return "", err
	}
	revision := fmt.Sprintf("%x", sha256.Sum256(append(fmt.Appendf(nil, "%q:%d:%q:", target.Path, target.PID, target.Version), original...)))
	if expected == "" {
		return revision, nil
	}
	if revision != expected {
		return "", precheck.ErrUnsafe
	}
	if bytes.Equal(original, updated) {
		return "unchanged", nil
	}
	if _, err = m.backupBytes(root, name, original); err != nil {
		return "", err
	}
	temp := filepath.Join("config", ".stx-"+rand.Text())
	if err = createFile(root, temp, updated, info); err != nil {
		return "", err
	}
	defer func() {
		if temp != "" {
			_ = root.Remove(temp)
		}
	}()
	latest, err := root.Lstat(path)
	if err != nil || !os.SameFile(info, latest) || latest.Mode() != info.Mode() || !latest.ModTime().Equal(info.ModTime()) {
		return "", precheck.ErrUnsafe
	}
	current, err := root.ReadFile(path)
	if err != nil || !bytes.Equal(original, current) {
		return "", precheck.ErrUnsafe
	}
	if err = root.Rename(temp, path); err != nil {
		return "", err
	}
	temp = ""
	return "updated", nil
}
