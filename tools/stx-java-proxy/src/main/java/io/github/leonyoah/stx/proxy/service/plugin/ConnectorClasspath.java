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

import org.apache.seatunnel.api.common.PluginIdentifier;
import org.apache.seatunnel.api.common.PluginIdentifierInterface;
import org.apache.seatunnel.api.table.factory.CatalogFactory;
import org.apache.seatunnel.api.table.factory.Factory;
import org.apache.seatunnel.api.table.factory.TableSinkFactory;
import org.apache.seatunnel.api.table.factory.TableSourceFactory;
import org.apache.seatunnel.api.table.factory.TableTransformFactory;
import org.apache.seatunnel.common.config.Common;
import org.apache.seatunnel.plugin.discovery.AbstractPluginDiscovery;
import org.apache.seatunnel.plugin.discovery.seatunnel.SeaTunnelSinkPluginDiscovery;
import org.apache.seatunnel.plugin.discovery.seatunnel.SeaTunnelSourcePluginDiscovery;
import org.apache.seatunnel.plugin.discovery.seatunnel.SeaTunnelTransformPluginDiscovery;

import io.github.leonyoah.stx.proxy.service.support.ProxyException;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Properties;
import java.util.Set;
import java.util.jar.JarEntry;
import java.util.jar.JarFile;

final class ConnectorClasspath {
    private static final String BASE = "connector-cdc-base";
    private static final String TRANSFORMS = "seatunnel-transforms-v2";
    private static final String SERVICE = "META-INF/services/";
    private static final List<String> SERVICES =
            Arrays.asList(
                    Factory.class.getName(),
                    TableSourceFactory.class.getName(),
                    TableSinkFactory.class.getName(),
                    TableTransformFactory.class.getName(),
                    CatalogFactory.class.getName(),
                    "org.apache.seatunnel.api.source.SeaTunnelSource",
                    "org.apache.seatunnel.api.sink.SeaTunnelSink",
                    "org.apache.seatunnel.api.transform.SeaTunnelTransform");
    private static final Map<String, List<String>> PROVIDERS =
            Collections.synchronizedMap(
                    new LinkedHashMap<String, List<String>>(128, .75f, true) {
                        @Override
                        protected boolean removeEldestEntry(Map.Entry<String, List<String>> entry) {
                            return size() > 1024;
                        }
                    });
    private final Path dir;
    private final Map<String, String> mapping = new HashMap<>();
    private final Map<String, String> candidates = new LinkedHashMap<>();
    private final Map<String, List<String>> dependencies = new HashMap<>();
    private final List<String> common = new ArrayList<>();
    private final List<String> libraries = new ArrayList<>();
    private String selected;

    ConnectorClasspath(Path root, List<String> jars) throws IOException {
        dir = root == null ? null : root.resolve("connectors");
        if (dir != null && Files.isRegularFile(dir.resolve("plugin-mapping.properties"))) {
            Properties properties = new Properties();
            try (InputStream stream =
                    Files.newInputStream(dir.resolve("plugin-mapping.properties"))) {
                properties.load(stream);
            }
            for (String key : properties.stringPropertyNames()) {
                mapping.put(
                        key.toLowerCase(Locale.ROOT),
                        properties.getProperty(key).trim().toLowerCase(Locale.ROOT));
            }
        }
        for (String jar : jars) {
            Path path = Paths.get(jar);
            String owner = dependencyOwner(path);
            if (owner != null) {
                dependencies.computeIfAbsent(owner, ignored -> new ArrayList<>()).add(jar);
                continue;
            }
            String file = path.getFileName().toString().toLowerCase(Locale.ROOT);
            String artifact = artifact(file);
            boolean commonDependency = root != null && path.startsWith(root.resolve("plugins"));
            if ((!commonDependency && artifact.startsWith("connector-"))
                    || artifact.equals(TRANSFORMS)
                    || mapping.containsValue(artifact)
                    || !providers(jar).isEmpty()) {
                candidates.put(jar, artifact);
            } else if (root != null
                    && (path.startsWith(root.resolve("lib"))
                            || path.startsWith(root.resolve("starter"))
                            || path.startsWith(root.resolve("seatunnel-dist")))) {
                libraries.add(jar);
            } else {
                common.add(jar);
            }
        }
    }

    private String dependencyOwner(Path path) {
        for (Path parent = path.getParent();
                parent != null && parent.getFileName() != null;
                parent = parent.getParent()) {
            if (parent.getFileName().toString().equalsIgnoreCase("plugins")) {
                Path relative = parent.relativize(path);
                if (relative.getNameCount() < 2) return null;
                String owner = relative.getName(0).toString().toLowerCase(Locale.ROOT);
                return owner.startsWith("connector-") || mapping.containsValue(owner)
                        ? owner
                        : null;
            }
        }
        return null;
    }

    private String artifact(String file) {
        String stem = file.endsWith(".jar") ? file.substring(0, file.length() - 4) : file;
        if (mapping.containsValue(stem)) return stem;
        String unversioned = stem.replaceFirst("-[0-9]+(?:\\..*)?$", "");
        if (mapping.containsValue(unversioned) || BASE.equals(unversioned)) return unversioned;
        String prefix = null;
        for (String mapped : mapping.values()) {
            if (stem.startsWith(mapped + "-")
                    && (prefix == null || mapped.length() > prefix.length())) {
                prefix = mapped;
            }
        }
        return prefix == null ? unversioned : prefix;
    }

    boolean hasPlugin() {
        return selected != null;
    }

    List<String> select(String kind, String name, ClassLoader parent, boolean discover)
            throws IOException {
        String mapped = mapping.get("seatunnel." + kind + "." + name);
        if (mapped == null && kind.equals("catalog"))
            mapped = mapping.get("seatunnel.source." + name);
        String preferred = mapped != null ? mapped : conventional(name);
        if (discover
                && mapped != null
                && !kind.equals("catalog")
                && dir.equals(Common.connectorDir().toAbsolutePath().normalize())) {
            selected = nativePlugin(kind, name, preferred);
        }
        if (selected == null) selected = findArtifact(preferred);
        if (selected == null)
            selected = findProvider(kind, name, parent, mapped != null && discover);
        String owner = selected == null || mapped != null ? preferred : candidates.get(selected);
        return paths(selected, owner, name);
    }

    private String nativePlugin(String kind, String name, String preferred) {
        AbstractPluginDiscovery<?> discovery;
        switch (kind) {
            case "sink":
                discovery = new SeaTunnelSinkPluginDiscovery();
                break;
            case "transform":
                discovery = new SeaTunnelTransformPluginDiscovery();
                break;
            default:
                discovery = new SeaTunnelSourcePluginDiscovery();
        }
        PluginIdentifier id = PluginIdentifier.of("seatunnel", kind, name);
        for (URL url : discovery.getPluginJarPaths(Collections.singletonList(id))) {
            String jar =
                    Paths.get(java.net.URI.create(url.toExternalForm()))
                            .toAbsolutePath()
                            .normalize()
                            .toString();
            if (preferred.equals(candidates.get(jar))) return jar;
        }
        return null;
    }

    private String findProvider(String kind, String name, ClassLoader parent, boolean mapped)
            throws IOException {
        String standard = null;
        if (kind.equals("transform")) standard = findArtifact(TRANSFORMS);
        if (kind.equals("catalog")) standard = findArtifact("connector-jdbc");
        if (standard != null && provides(standard, kind, name, parent)) return standard;
        String found = null;
        for (Map.Entry<String, String> entry : candidates.entrySet()) {
            String jar = entry.getKey();
            if (BASE.equals(entry.getValue()) || jar.equals(standard)) continue;
            if (mapped
                    && dir.equals(Paths.get(jar).getParent())
                    && mapping.containsValue(entry.getValue())) continue;
            if (!provides(jar, kind, name, parent)) continue;
            if (found != null)
                throw new ProxyException(
                        400,
                        "Multiple plugins for " + kind + " " + name + ": " + found + ", " + jar);
            found = jar;
        }
        return found;
    }

    private static String conventional(String name) {
        return name.endsWith("-cdc")
                ? "connector-cdc-" + name.substring(0, name.length() - 4)
                : "connector-" + name;
    }

    private String findArtifact(String artifact) {
        List<String> matches = new ArrayList<>();
        List<String> local = new ArrayList<>();
        candidates.forEach(
                (jar, id) -> {
                    if (artifact.equals(id)) {
                        matches.add(jar);
                        if (dir != null && dir.equals(Paths.get(jar).getParent())) local.add(jar);
                    }
                });
        List<String> preferred = local.isEmpty() ? matches : local;
        if (preferred.size() > 1)
            throw new ProxyException(400, "Multiple jars for " + artifact + ": " + preferred);
        return preferred.isEmpty() ? null : preferred.get(0);
    }

    private List<String> paths(String plugin, String artifact, String name) {
        List<String> paths = new ArrayList<>();
        if (plugin != null) paths.add(plugin);
        paths.addAll(dependencies.getOrDefault(artifact, Collections.emptyList()));
        if (artifact.startsWith("connector-cdc-") || name.contains("cdc")) {
            String base = findArtifact(BASE);
            if (base != null) paths.add(base);
            paths.addAll(dependencies.getOrDefault(BASE, Collections.emptyList()));
        }
        paths.addAll(common);
        paths.addAll(libraries);
        return paths;
    }

    private boolean provides(String jar, String kind, String name, ClassLoader parent)
            throws IOException {
        List<String> declarations = providers(jar);
        if (declarations.isEmpty()) return false;
        String artifact = candidates.get(jar);
        Thread thread = Thread.currentThread();
        ClassLoader previous = thread.getContextClassLoader();
        try (PluginLoader loader =
                new PluginLoader(
                        PluginClassLoaderUtils.toURLs(paths(jar, artifact, name)), parent, true)) {
            thread.setContextClassLoader(loader);
            for (String declaration : declarations) {
                try {
                    Class<?> type = Class.forName(declaration, false, loader);
                    if (type.getClassLoader() != loader || !supports(kind, type)) continue;
                    Object instance = type.getDeclaredConstructor().newInstance();
                    String id =
                            instance instanceof Factory
                                    ? ((Factory) instance).factoryIdentifier()
                                    : ((PluginIdentifierInterface) instance).getPluginName();
                    if (name.equalsIgnoreCase(id))
                        return !bundledDependency(jar, artifact, conventional(name));
                } catch (ReflectiveOperationException | LinkageError | RuntimeException ignored) {
                }
            }
            return false;
        } finally {
            thread.setContextClassLoader(previous);
        }
    }

    private static boolean bundledDependency(String jar, String owner, String requested)
            throws IOException {
        if (owner.equals(requested)) return false;
        String prefix = "META-INF/maven/org.apache.seatunnel/";
        try (JarFile file = new JarFile(jar)) {
            return file.getJarEntry(prefix + owner + "/pom.properties") != null
                    && file.getJarEntry(prefix + requested + "/pom.properties") != null;
        }
    }

    private static boolean supports(String kind, Class<?> type) {
        switch (kind) {
            case "source":
                return TableSourceFactory.class.isAssignableFrom(type)
                        || org.apache.seatunnel.api.source.SeaTunnelSource.class.isAssignableFrom(
                                type);
            case "sink":
                return TableSinkFactory.class.isAssignableFrom(type)
                        || org.apache.seatunnel.api.sink.SeaTunnelSink.class.isAssignableFrom(type);
            case "transform":
                return TableTransformFactory.class.isAssignableFrom(type)
                        || org.apache.seatunnel.api.transform.SeaTunnelTransform.class
                                .isAssignableFrom(type);
            case "catalog":
                return CatalogFactory.class.isAssignableFrom(type);
            default:
                return false;
        }
    }

    static boolean isPluginService(String resource) {
        return resource.startsWith(SERVICE)
                && SERVICES.contains(resource.substring(SERVICE.length()));
    }

    private static List<String> providers(String jar) {
        String key = PluginClassLoaderUtils.fileFingerprint(jar);
        List<String> cached = PROVIDERS.get(key);
        if (cached != null) return cached;
        Set<String> providers = new LinkedHashSet<>();
        try (JarFile file = new JarFile(jar)) {
            for (String service : SERVICES) {
                JarEntry entry = file.getJarEntry(SERVICE + service);
                if (entry == null) continue;
                try (BufferedReader lines =
                        new BufferedReader(
                                new InputStreamReader(
                                        file.getInputStream(entry), StandardCharsets.UTF_8))) {
                    lines.lines()
                            .map(line -> line.split("#", 2)[0].trim())
                            .filter(line -> !line.isEmpty())
                            .forEach(providers::add);
                }
            }
        } catch (IOException ignored) {
            return Collections.emptyList();
        }
        List<String> result = new ArrayList<>(providers);
        PROVIDERS.put(key, result);
        return result;
    }
}
