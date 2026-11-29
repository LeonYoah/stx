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

package installer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/agent/internal/javaenv"
	processmanager "github.com/LeonYoah/stx/agent/internal/process"
)

// stxJavaProxyMainClass 是 stx-java-proxy 的入口类，与 scripts/stx-java-proxy.sh 的 APP_MAIN 一致。
// stxJavaProxyMainClass is the proxy entry class, identical to APP_MAIN in scripts/stx-java-proxy.sh.
const stxJavaProxyMainClass = "io.github.leonyoah.stx.proxy.StxJavaProxyApplication"

const (
	stxJavaProxyExtraClasspathEnvVar = "EXTRA_PROXY_CLASSPATH"
	stxJavaProxyConfDirEnvVar        = "STX_JAVA_PROXY_CONF_DIR"
	stxJavaProxyEnvFileName          = "stx-java-proxy-env.sh"
	stxJavaProxyXmxAliasPrefix       = "-Dstx.java.proxy.xmx="
	stxJavaProxyEnvFileLoadTimeout   = 10 * time.Second
)

type stxJavaProxyLaunchSettings struct {
	JvmOpts        string
	ExtraClasspath string
	Env            []string
}

func stxJavaProxyClasspath(installDir, jarPath, extraClasspath string) string {
	classpath := strings.Join([]string{
		filepath.Join(installDir, "lib", "*"),
		filepath.Join(installDir, "starter", "seatunnel-starter.jar"),
		jarPath,
	}, string(os.PathListSeparator))
	if extra := strings.TrimSpace(extraClasspath); extra != "" {
		classpath += string(os.PathListSeparator) + extra
	}
	return classpath
}

func stxJavaProxyJVMArgs(jvmOpts string) []string {
	args := strings.Fields(jvmOpts)
	customXmx := ""
	for _, arg := range args {
		if strings.HasPrefix(arg, "-Xmx") {
			return args
		}
		if customXmx == "" && strings.HasPrefix(arg, stxJavaProxyXmxAliasPrefix) {
			customXmx = strings.TrimPrefix(arg, stxJavaProxyXmxAliasPrefix)
		}
	}
	if customXmx != "" {
		return append(args, "-Xmx"+customXmx)
	}
	return append([]string{"-Xms64m", "-Xmx512m"}, args...)
}

func buildSTXJavaProxyJavaArgv(installDir, jarPath string, port int, settings stxJavaProxyLaunchSettings) []string {
	argv := stxJavaProxyJVMArgs(settings.JvmOpts)
	argv = append(argv,
		fmt.Sprintf("-Dstx.java.proxy.port=%d", port),
		"-DSEATUNNEL_HOME="+installDir,
		"-Dstx.java.proxy.seatunnel.home="+installDir,
		"-cp", stxJavaProxyClasspath(installDir, jarPath, settings.ExtraClasspath),
		stxJavaProxyMainClass,
	)
	return argv
}

func stxJavaProxyHasEnvFiles(installDir, proxyHome string) bool {
	candidates := []string{
		filepath.Join(installDir, "config", "seatunnel-env.sh"),
		filepath.Join(proxyHome, "conf", stxJavaProxyEnvFileName),
		filepath.Join(proxyHome, "config", stxJavaProxyEnvFileName),
		filepath.Join(installDir, "config", stxJavaProxyEnvFileName),
	}
	if confDir := strings.TrimSpace(os.Getenv(stxJavaProxyConfDirEnvVar)); confDir != "" {
		candidates = append(candidates, filepath.Join(confDir, stxJavaProxyEnvFileName))
	}
	for _, candidate := range candidates {
		if fileExists(candidate) {
			return true
		}
	}
	return false
}

const stxJavaProxyEnvFileLoaderScript = `install_dir="$1"; proxy_home="$2"
if [ -f "${install_dir}/config/seatunnel-env.sh" ]; then
  . "${install_dir}/config/seatunnel-env.sh" >/dev/null 2>&1 || exit 1
fi
proxy_env=""
if [ -n "${STX_JAVA_PROXY_CONF_DIR:-}" ] && [ -f "${STX_JAVA_PROXY_CONF_DIR}/stx-java-proxy-env.sh" ]; then
  proxy_env="${STX_JAVA_PROXY_CONF_DIR}/stx-java-proxy-env.sh"
elif [ -f "${proxy_home}/conf/stx-java-proxy-env.sh" ]; then
  proxy_env="${proxy_home}/conf/stx-java-proxy-env.sh"
elif [ -f "${proxy_home}/config/stx-java-proxy-env.sh" ]; then
  proxy_env="${proxy_home}/config/stx-java-proxy-env.sh"
elif [ -f "${install_dir}/config/stx-java-proxy-env.sh" ]; then
  proxy_env="${install_dir}/config/stx-java-proxy-env.sh"
fi
if [ -n "${proxy_env}" ]; then
  . "${proxy_env}" >/dev/null 2>&1 || exit 1
fi
printf '%s\0%s\0%s\0' "${STX_JAVA_PROXY_JVM_OPTS:-}" "${JAVA_OPTS:-}" "${EXTRA_PROXY_CLASSPATH:-}"
command -p env -0`

func resolveSTXJavaProxyLaunchSettings(ctx context.Context, installDir string, pinnedEnv []string, jvmOpts string) (stxJavaProxyLaunchSettings, error) {
	settings := stxJavaProxyLaunchSettings{
		JvmOpts:        strings.TrimSpace(jvmOpts),
		ExtraClasspath: strings.TrimSpace(os.Getenv(stxJavaProxyExtraClasspathEnvVar)),
	}
	proxyHome := resolveSTXJavaProxyHome(installDir)
	if !stxJavaProxyHasEnvFiles(installDir, proxyHome) {
		return settings, nil
	}
	loadCtx, cancel := context.WithTimeout(ctx, stxJavaProxyEnvFileLoadTimeout)
	defer cancel()
	cmd := exec.CommandContext(loadCtx, "bash", "-c", stxJavaProxyEnvFileLoaderScript, "stx-java-proxy-env", installDir, proxyHome)
	env := make([]string, 0, len(os.Environ())+len(pinnedEnv))
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "JAVA_OPTS=") && !strings.HasPrefix(kv, stxJavaProxyJvmOptsEnvVar+"=") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, pinnedEnv...)
	out, err := cmd.Output()
	if err != nil {
		return settings, fmt.Errorf("load stx-java-proxy env files for %s: %w", installDir, err)
	}
	fields := strings.Split(string(out), "\x00")
	if len(fields) < 4 {
		return settings, fmt.Errorf("load stx-java-proxy env files for %s: unexpected output", installDir)
	}
	if settings.JvmOpts == "" {
		settings.JvmOpts = firstNonBlank(strings.TrimSpace(fields[0]), strings.TrimSpace(fields[1]))
	}
	settings.ExtraClasspath = strings.TrimSpace(fields[2])
	for _, kv := range fields[3:] {
		if strings.Contains(kv, "=") {
			settings.Env = append(settings.Env, kv)
		}
	}
	return settings, nil
}

func startSTXJavaProxyServiceDirect(
	ctx context.Context,
	installDir string,
	jarPath string,
	stateDir string,
	port int,
	jvmOpts string,
	seatunnelVersion string,
) (string, error) {
	installDir = strings.TrimSpace(installDir)
	if installDir == "" {
		return "", fmt.Errorf("stx-java-proxy install dir is empty")
	}
	starterJar := filepath.Join(installDir, "starter", "seatunnel-starter.jar")
	if !fileExists(starterJar) {
		return "", fmt.Errorf("seatunnel-starter.jar not found under %s/starter", installDir)
	}
	if strings.TrimSpace(jarPath) == "" || !fileExists(jarPath) {
		return "", fmt.Errorf("stx-java-proxy jar is unavailable: %s", jarPath)
	}
	rt, err := javaenv.Resolve(javaenv.HomeFromContext(ctx))
	if err != nil || rt == nil || strings.TrimSpace(rt.JavaBin) == "" {
		if err == nil {
			err = fmt.Errorf("no java runtime resolved")
		}
		return "", fmt.Errorf("resolve java for stx-java-proxy: %w", err)
	}
	// 自定义 JDK 的 JavaBin 即 <java_home>/bin/java；自动探测时是 PATH 上解析到的 java。
	// For a custom JDK JavaBin is <java_home>/bin/java; for detection it is the PATH-resolved java.
	javaBin := rt.JavaBin

	logPath := filepath.Join(stateDir, "service.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return "", fmt.Errorf("open stx-java-proxy log file: %w", err)
	}
	defer logFile.Close()
	devNull, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", os.DevNull, err)
	}
	defer devNull.Close()

	settings, err := resolveSTXJavaProxyLaunchSettings(ctx, installDir, stxJavaProxyServicePinnedEnv(installDir, jarPath, port, seatunnelVersion, jvmOpts), jvmOpts)
	if err != nil {
		return "", err
	}

	cmd := exec.Command(javaBin, buildSTXJavaProxyJavaArgv(installDir, jarPath, port, settings)...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = devNull
	processmanager.SetDetachedSession(cmd)
	env := settings.Env
	if env == nil {
		env = os.Environ()
	}
	env = append(env, stxJavaProxyServicePinnedEnv(installDir, jarPath, port, seatunnelVersion, settings.JvmOpts)...)
	env = append(env, fmt.Sprintf("%s=%s", javaenv.EnvJavaBin, javaBin))
	if settings.ExtraClasspath != "" {
		env = append(env, fmt.Sprintf("%s=%s", stxJavaProxyExtraClasspathEnvVar, settings.ExtraClasspath))
	}
	if rt.JavaHome != "" {
		env = append(env, "JAVA_HOME="+rt.JavaHome)
	}
	cmd.Env = env

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start managed stx-java-proxy service via %s: %w", javaBin, err)
	}
	pid := cmd.Process.Pid
	// 立即落盘运行态，健康检查失败也保留现场便于诊断。
	// Persist runtime state at once so a failed health check still leaves a diagnosable record.
	_ = os.WriteFile(filepath.Join(stateDir, "service.pid"), []byte(strconv.Itoa(pid)+"\n"), 0o644)
	if err := os.WriteFile(filepath.Join(stateDir, "service.port"), []byte(strconv.Itoa(port)+"\n"), 0o644); err != nil {
		return "", fmt.Errorf("persist stx-java-proxy port: %w", err)
	}
	// 后台回收子进程：Release() 会让退出的 java 变成僵尸，kill(0) 仍判活、stop 探测失真；
	// goroutine 里 Wait() 在退出时及时收尸，进程本身仍由 setsid 脱离会话。
	// Reap the child in the background: after Release() an exited java stays a zombie so kill(0)
	// still reports alive and stop detection breaks; Wait() in a goroutine reaps it on exit while
	// the process stays detached through setsid.
	go func() {
		_ = cmd.Wait()
	}()

	baseURL := stxJavaProxyServiceBaseURL(port)
	if err := waitForSTXJavaProxyHealthy(ctx, baseURL, stxJavaProxyStartupWait); err != nil {
		return "", fmt.Errorf("wait for managed stx-java-proxy service on %s: %w", baseURL, err)
	}
	return baseURL, nil
}

func stxJavaProxyServicePinnedEnv(installDir, jarPath string, port int, seatunnelVersion, jvmOpts string) []string {
	env := []string{
		fmt.Sprintf("SEATUNNEL_HOME=%s", installDir),
		fmt.Sprintf("%s=%s", stxJavaProxyHomeEnvVar, resolveSTXJavaProxyHome(installDir)),
		fmt.Sprintf("%s=%s", stxJavaProxyJarEnvVar, jarPath),
		fmt.Sprintf("%s=%d", stxJavaProxyPortEnvVar, port),
		fmt.Sprintf("%s=%s", stxJavaProxyVersionEnvVar, defaultSTXJavaProxyVersion(seatunnelVersion)),
	}
	if strings.TrimSpace(jvmOpts) != "" {
		env = append(env, fmt.Sprintf("%s=%s", stxJavaProxyJvmOptsEnvVar, jvmOpts))
	}
	return env
}

func stxJavaProxyShellExportPrefix(env []string) string {
	var b strings.Builder
	for _, kv := range env {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			continue
		}
		b.WriteString("export ")
		b.WriteString(key)
		b.WriteString("='")
		b.WriteString(strings.ReplaceAll(value, "'", `'\''`))
		b.WriteString("'; ")
	}
	return b.String()
}
