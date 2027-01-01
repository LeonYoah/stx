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

package io.github.leonyoah.stx.proxy.service.plugin;

import io.github.leonyoah.stx.proxy.service.support.ProxyException;
import io.github.leonyoah.stx.proxy.service.support.StringUtils;

import java.io.IOException;
import java.net.MalformedURLException;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.nio.file.attribute.BasicFileAttributes;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.stream.Stream;

public final class PluginClassLoaderUtils {

    private static final Map<String, CachedPluginClassLoader> CLASS_LOADER_CACHE =
            new ConcurrentHashMap<>();
    private static final Object CLASS_LOADER_CACHE_LOCK = new Object();

    private PluginClassLoaderUtils() {}

    public static URLClassLoader createClassLoader(List<String> pluginJars, ClassLoader parent)
            throws MalformedURLException {
        List<String> normalizedJars = normalizeJarPaths(pluginJars);
        return new PluginLoader(toURLs(normalizedJars), parent, false);
    }

    public static URLClassLoader createClassLoaderFromSeatunnelHome(ClassLoader parent)
            throws IOException {
        String seatunnelHome = resolveSeatunnelHome();
        Path homePath =
                StringUtils.isBlank(seatunnelHome)
                        ? null
                        : Paths.get(seatunnelHome).toAbsolutePath().normalize();
        String scope = "seatunnel_home|" + homePath + "|parent=" + System.identityHashCode(parent);
        List<String> pluginJars = collectJarPaths(homePath);
        return getOrCreateCachedClassLoader(scope, pluginJars, parent, null);
    }

    public static URLClassLoader createConnectorClassLoader(
            ClassLoader parent, String type, String identifier, List<String> explicitJars) {
        String home = resolveSeatunnelHome();
        Path root = StringUtils.isBlank(home) ? null : Paths.get(home).toAbsolutePath().normalize();
        String kind = type.toLowerCase(Locale.ROOT);
        String name = StringUtils.trimToEmpty(identifier).toLowerCase(Locale.ROOT);
        if (name.isEmpty()) throw new ProxyException(400, "Missing connector identifier");
        ClassLoader original = parent;
        while (parent instanceof PluginLoader) parent = parent.getParent();
        boolean explicit = explicitJars != null && !explicitJars.isEmpty();
        try {
            List<String> paths = normalizeJarPaths(explicit ? explicitJars : collectJarPaths(root));
            String scope =
                    "connector|"
                            + root
                            + "|"
                            + kind
                            + "|"
                            + name
                            + "|parent="
                            + System.identityHashCode(parent);
            String inventory = null;
            if (!explicit) {
                inventory =
                        fingerprint(paths)
                                + (root == null
                                        ? ""
                                        : fileFingerprint(
                                                root.resolve("connectors/plugin-mapping.properties")
                                                        .toString()));
                synchronized (CLASS_LOADER_CACHE_LOCK) {
                    CachedPluginClassLoader cached = CLASS_LOADER_CACHE.get(scope);
                    if (cached != null
                            && cached.getParent() == parent
                            && inventory.equals(cached.inventory)) return cached.acquire();
                }
            }
            ConnectorClasspath selection = new ConnectorClasspath(root, paths);
            List<String> jars = selection.select(kind, name, parent, !explicit);
            if (explicit || !selection.hasPlugin()) {
                if (!explicit) {
                    synchronized (CLASS_LOADER_CACHE_LOCK) {
                        retireCachedClassLoader(scope);
                    }
                    if (paths.isEmpty() && original == parent) return null;
                }
                CachedPluginClassLoader loader =
                        new CachedPluginClassLoader(
                                scope, fingerprint(jars), jars, toURLs(jars), parent, true);
                loader.acquire();
                loader.retire();
                return loader;
            }
            return getOrCreateCachedClassLoader(scope, jars, parent, inventory);
        } catch (IOException e) {
            throw new ProxyException(
                    500, "Failed to prepare plugin classloader for " + identifier, e);
        }
    }

    public static AutoCloseable retain(ClassLoader loader) {
        if (loader instanceof CachedPluginClassLoader)
            return ((CachedPluginClassLoader) loader).acquire();
        return () -> {};
    }

    static List<String> collectJarPaths(Path seatunnelHome) throws IOException {
        List<String> pluginJars = new ArrayList<>();
        if (seatunnelHome != null) {
            collectJarPaths(seatunnelHome.resolve("connectors"), pluginJars);
            collectJarPaths(seatunnelHome.resolve("plugins"), pluginJars);
            collectJarPaths(seatunnelHome.resolve("lib"), pluginJars);
            collectJarPaths(seatunnelHome.resolve("starter"), pluginJars);
            collectJarPaths(seatunnelHome.resolve("seatunnel-dist"), pluginJars);
        }
        String extraPaths = System.getProperty("stx.connector.paths");
        if (StringUtils.isBlank(extraPaths)) {
            extraPaths = System.getenv("STX_CONNECTOR_PATHS");
        }
        if (StringUtils.isNotBlank(extraPaths)) {
            for (String extraPath : extraPaths.split("[,;:]")) {
                if (StringUtils.isNotBlank(extraPath)) {
                    collectJarPaths(Paths.get(extraPath.trim()), pluginJars);
                }
            }
        }
        return pluginJars;
    }

    static String fingerprint(List<String> paths) {
        if (paths == null || paths.isEmpty()) {
            return "empty";
        }
        List<String> parts = new ArrayList<>();
        for (String path : paths) {
            parts.add(fileFingerprint(path));
        }
        return String.join("|", parts);
    }

    static String fileFingerprint(String raw) {
        Path path = Paths.get(raw).toAbsolutePath().normalize();
        try {
            BasicFileAttributes file = Files.readAttributes(path, BasicFileAttributes.class);
            return path + "#" + file.size() + "#" + file.lastModifiedTime() + "#" + file.fileKey();
        } catch (IOException e) {
            return path + "#missing";
        }
    }

    static String classpathFingerprint(ClassLoader classLoader) {
        if (classLoader instanceof CachedPluginClassLoader) {
            return ((CachedPluginClassLoader) classLoader).getFingerprint();
        }
        if (classLoader instanceof URLClassLoader) {
            List<String> paths = new ArrayList<>();
            for (URL url : ((URLClassLoader) classLoader).getURLs()) {
                if ("file".equalsIgnoreCase(url.getProtocol())) {
                    paths.add(toPathString(url));
                }
            }
            return fingerprint(paths);
        }
        return "classpath";
    }

    static List<String> pluginJars(ClassLoader classLoader) {
        if (classLoader instanceof CachedPluginClassLoader) {
            return ((CachedPluginClassLoader) classLoader).getPluginJars();
        }
        if (classLoader instanceof URLClassLoader) {
            List<String> paths = new ArrayList<>();
            for (URL url : ((URLClassLoader) classLoader).getURLs()) {
                if ("file".equalsIgnoreCase(url.getProtocol())) {
                    paths.add(toPathString(url));
                }
            }
            return Collections.unmodifiableList(paths);
        }
        return Collections.emptyList();
    }

    static void clearCachedClassLoadersForTest() {
        synchronized (CLASS_LOADER_CACHE_LOCK) {
            for (CachedPluginClassLoader classLoader : CLASS_LOADER_CACHE.values()) {
                classLoader.retire();
            }
            CLASS_LOADER_CACHE.clear();
        }
    }

    static void collectJarPaths(Path root, List<String> pluginJars) throws IOException {
        if (root == null || !Files.exists(root)) {
            return;
        }
        try (Stream<Path> pathStream = Files.walk(root)) {
            pathStream
                    .filter(Files::isRegularFile)
                    .filter(path -> path.getFileName().toString().endsWith(".jar"))
                    .map(Path::toAbsolutePath)
                    .map(Path::toString)
                    .sorted()
                    .forEach(pluginJars::add);
        }
    }

    public static void closeQuietly(ClassLoader classLoader) {
        if (classLoader instanceof URLClassLoader) {
            try {
                ((URLClassLoader) classLoader).close();
            } catch (IOException ignored) {

            }
        }
    }

    private static String resolveSeatunnelHome() {
        String seatunnelHome = System.getProperty("stx.java.proxy.seatunnel.home");
        if (StringUtils.isBlank(seatunnelHome)) {
            seatunnelHome = System.getProperty("SEATUNNEL_HOME");
        }
        if (StringUtils.isBlank(seatunnelHome)) {
            seatunnelHome = System.getProperty("seatunnel.home");
        }
        if (StringUtils.isBlank(seatunnelHome)) {
            seatunnelHome = System.getenv("SEATUNNEL_HOME");
        }
        if (StringUtils.isBlank(seatunnelHome)) {
            seatunnelHome = System.getenv("STX_JAVA_PROXY_SEATUNNEL_HOME");
        }
        return seatunnelHome;
    }

    private static CachedPluginClassLoader getOrCreateCachedClassLoader(
            String scope, List<String> pluginJars, ClassLoader parent, String inventory)
            throws IOException {
        boolean isolated = inventory != null;
        List<String> normalizedJars = isolated ? pluginJars : normalizeJarPaths(pluginJars);
        String fingerprint = fingerprint(normalizedJars);
        synchronized (CLASS_LOADER_CACHE_LOCK) {
            CachedPluginClassLoader cached = CLASS_LOADER_CACHE.get(scope);
            if (cached != null
                    && cached.getParent() == parent
                    && cached.getFingerprint().equals(fingerprint)) {
                cached.inventory = inventory;
                return cached.acquire();
            }
            retireCachedClassLoader(scope);
            if (normalizedJars.isEmpty()) {
                return null;
            }
            CachedPluginClassLoader created =
                    new CachedPluginClassLoader(
                            scope,
                            fingerprint,
                            normalizedJars,
                            toURLs(normalizedJars),
                            parent,
                            isolated);
            created.inventory = inventory;
            CLASS_LOADER_CACHE.put(scope, created);
            return created.acquire();
        }
    }

    private static void retireCachedClassLoader(String scope) {
        CachedPluginClassLoader stale = CLASS_LOADER_CACHE.remove(scope);
        if (stale != null) stale.retire();
    }

    private static List<String> normalizeJarPaths(List<String> pluginJars) {
        if (pluginJars == null || pluginJars.isEmpty()) {
            return Collections.emptyList();
        }
        LinkedHashSet<String> normalized = new LinkedHashSet<>();
        for (String raw : pluginJars) {
            if (StringUtils.isBlank(raw)) {
                continue;
            }
            Path jarPath = Paths.get(raw).toAbsolutePath().normalize();
            if (!Files.exists(jarPath)) {
                throw new ProxyException(400, "Plugin jar does not exist: " + jarPath);
            }
            normalized.add(jarPath.toString());
        }
        List<String> result = new ArrayList<>(normalized);
        Collections.sort(result);
        return Collections.unmodifiableList(result);
    }

    static URL[] toURLs(List<String> pluginJars) throws MalformedURLException {
        URL[] urls = new URL[pluginJars.size()];
        for (int i = 0; i < pluginJars.size(); i++) {
            urls[i] = Paths.get(pluginJars.get(i)).toUri().toURL();
        }
        return urls;
    }

    private static String toPathString(URL url) {
        try {
            return Paths.get(url.toURI()).toAbsolutePath().normalize().toString();
        } catch (Exception e) {
            return Paths.get(url.getPath()).toAbsolutePath().normalize().toString();
        }
    }

    static final class CachedPluginClassLoader extends PluginLoader {
        private final String cacheKey;
        private final String fingerprint;
        private final List<String> pluginJars;
        private String inventory;
        private int leases;
        private boolean retired;
        private boolean closed;

        CachedPluginClassLoader(
                String cacheKey,
                String fingerprint,
                List<String> pluginJars,
                URL[] urls,
                ClassLoader parent,
                boolean isolated) {
            super(urls, parent, isolated);
            this.cacheKey = cacheKey;
            this.fingerprint = fingerprint;
            this.pluginJars = Collections.unmodifiableList(new ArrayList<>(pluginJars));
        }

        synchronized CachedPluginClassLoader acquire() {
            if (closed) throw new IllegalStateException("Plugin classloader already closed");
            leases++;
            return this;
        }

        String getFingerprint() {
            return fingerprint;
        }

        List<String> getPluginJars() {
            return pluginJars;
        }

        @Override
        public synchronized void close() {
            if (leases > 0) leases--;
            if (retired && leases == 0) {
                closeActualQuietly();
            }
        }

        synchronized void retire() {
            retired = true;
            if (leases == 0) {
                closeActualQuietly();
            }
        }

        private synchronized void closeActualQuietly() {
            if (closed) {
                return;
            }
            try {
                super.close();
            } catch (IOException ignored) {

            }
            closed = true;
        }

        @Override
        public synchronized String toString() {
            return "CachedPluginClassLoader{"
                    + "cacheKey='"
                    + cacheKey
                    + '\''
                    + ", leases="
                    + leases
                    + ", retired="
                    + retired
                    + '}';
        }
    }
}
