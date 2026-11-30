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

import org.apache.seatunnel.api.configuration.Option;
import org.apache.seatunnel.api.table.factory.Factory;

import io.github.leonyoah.stx.proxy.model.OptionOrigin;
import io.github.leonyoah.stx.proxy.model.PluginOptionDescriptor;
import io.github.leonyoah.stx.proxy.model.RequiredMode;

import java.io.IOException;
import java.lang.reflect.Field;
import java.lang.reflect.Modifier;
import java.net.URL;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Enumeration;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.jar.JarEntry;
import java.util.jar.JarFile;
import java.util.stream.Stream;

class OptionFieldScanService {

    private static final String PACKAGE_PREFIX = "org/apache/seatunnel/";
    private static final String SHADE_PREFIX = "org/apache/seatunnel/shade/";
    private static final String ENGINE_PREFIX = "org/apache/seatunnel/engine/";
    private static final String ENV_COMMON_OPTIONS =
            "org/apache/seatunnel/api/options/EnvCommonOptions.class";
    private static final String CONNECTOR_COMMON_OPTIONS =
            "org/apache/seatunnel/api/options/ConnectorCommonOptions.class";
    private static final String SOURCE_CONNECTOR_COMMON_OPTIONS =
            "org/apache/seatunnel/api/options/SourceConnectorCommonOptions.class";
    private static final String SINK_CONNECTOR_COMMON_OPTIONS =
            "org/apache/seatunnel/api/options/SinkConnectorCommonOptions.class";
    private static final String[] CLASS_SUFFIXES = {
        "Options.class",
        "BaseOptions.class",
        "CommonOptions.class",
        "SourceOptions.class",
        "SinkOptions.class",
        "CatalogOptions.class",
        "ConfigOptions.class"
    };
    private static final Map<String, ScanResult> FIELD_SCAN_CACHE = new ConcurrentHashMap<>();

    ScanResult scan(
            Factory factory,
            PluginRuntimeService.PluginExecutionContext context,
            PluginRuntimeService runtimeService) {
        String pluginType = context.getPluginType();
        String factoryClassName = factory.getClass().getName();
        String factoryLocation = runtimeService.resolveCodeSourceLocation(factory);
        List<String> locations = resolveScanLocations(factoryLocation, context);
        String fingerprint =
                pluginType
                        + "|"
                        + factoryClassName
                        + "|"
                        + runtimeService.resolveCodeSourceFingerprint(factory)
                        + "|"
                        + String.join(",", locations);
        ScanResult cached = FIELD_SCAN_CACHE.get(fingerprint);
        if (cached != null) {
            return cached;
        }
        Map<String, PluginOptionDescriptor> descriptors = new LinkedHashMap<>();
        List<String> warnings = new ArrayList<>();
        for (String location : locations) {
            try {
                scanLocation(
                        location,
                        pluginType,
                        factoryClassName,
                        context.getClassLoader(),
                        descriptors);
            } catch (Exception e) {
                warnings.add("Option field scan skipped for " + location + ": " + e.getMessage());
            }
        }
        ScanResult result = new ScanResult(new ArrayList<>(descriptors.values()), warnings);
        FIELD_SCAN_CACHE.put(fingerprint, result);
        return result;
    }

    List<String> resolveScanLocations(
            String factoryLocation, PluginRuntimeService.PluginExecutionContext context) {
        List<String> locations = new ArrayList<>();
        Path factoryPath = resolvePath(factoryLocation);
        if (factoryPath != null && Files.exists(factoryPath)) {
            locations.add(factoryLocation);
            return locations;
        }
        if ("request_plugin_jars".equals(context.getOrigin())
                && !context.getPluginJars().isEmpty()) {
            locations.addAll(context.getPluginJars());
        }
        return locations;
    }

    private void scanLocation(
            String location,
            String pluginType,
            String factoryClassName,
            ClassLoader classLoader,
            Map<String, PluginOptionDescriptor> descriptors)
            throws Exception {
        if (location == null) {
            return;
        }
        Path path = resolvePath(location);
        if (path == null || !Files.exists(path)) {
            return;
        }
        if (Files.isDirectory(path)) {
            scanDirectory(path, pluginType, factoryClassName, classLoader, descriptors);
            return;
        }
        if (location.endsWith(".jar")) {
            scanJar(path, pluginType, factoryClassName, classLoader, descriptors);
        }
    }

    private void scanDirectory(
            Path root,
            String pluginType,
            String factoryClassName,
            ClassLoader classLoader,
            Map<String, PluginOptionDescriptor> descriptors)
            throws IOException {
        try (Stream<Path> stream = Files.walk(root)) {
            stream.filter(Files::isRegularFile)
                    .filter(
                            path ->
                                    matchesCandidate(
                                            root.relativize(path).toString().replace('\\', '/'),
                                            pluginType,
                                            factoryClassName))
                    .forEach(
                            path ->
                                    inspectClass(
                                            toClassName(root, path),
                                            pluginType,
                                            classLoader,
                                            descriptors));
        }
    }

    private void scanJar(
            Path jarPath,
            String pluginType,
            String factoryClassName,
            ClassLoader classLoader,
            Map<String, PluginOptionDescriptor> descriptors)
            throws IOException {
        try (JarFile jarFile = new JarFile(jarPath.toFile())) {
            Enumeration<JarEntry> entries = jarFile.entries();
            while (entries.hasMoreElements()) {
                JarEntry entry = entries.nextElement();
                if (entry.isDirectory()
                        || !matchesCandidate(entry.getName(), pluginType, factoryClassName)) {
                    continue;
                }
                inspectClass(
                        entry.getName().replace('/', '.').replace(".class", ""),
                        pluginType,
                        classLoader,
                        descriptors);
            }
        }
    }

    private void inspectClass(
            String className,
            String pluginType,
            ClassLoader classLoader,
            Map<String, PluginOptionDescriptor> descriptors) {
        try {
            Class<?> clazz = Class.forName(className, false, classLoader);
            Set<Class<?>> hierarchy = new LinkedHashSet<>();
            for (Class<?> current = clazz;
                    current != null && !Object.class.equals(current);
                    current = current.getSuperclass()) {
                hierarchy.add(current);
            }
            for (Class<?> current : hierarchy) {
                String currentEntry = current.getName().replace('.', '/') + ".class";
                if (!matchesPluginRole(currentEntry, pluginType)) {
                    continue;
                }
                for (Field field : current.getDeclaredFields()) {
                    if (!Modifier.isStatic(field.getModifiers())
                            || !Option.class.isAssignableFrom(field.getType())) {
                        continue;
                    }
                    field.setAccessible(true);
                    Object value = field.get(null);
                    if (!(value instanceof Option)) {
                        continue;
                    }
                    Option<?> option = (Option<?>) value;
                    PluginOptionDescriptor descriptor =
                            PluginOptionSupport.buildDescriptor(
                                    option,
                                    option.defaultValue() == null
                                            ? RequiredMode.UNKNOWN_NO_DEFAULT
                                            : RequiredMode.SUPPLEMENTAL_OPTIONAL,
                                    null,
                                    null,
                                    OptionOrigin.FIELD_SCAN,
                                    current.getName(),
                                    true);
                    PluginOptionDescriptor existing = descriptors.get(option.key());
                    if (existing == null) {
                        descriptors.put(option.key(), descriptor);
                    } else {
                        PluginOptionSupport.merge(existing, descriptor);
                    }
                }
            }
        } catch (Throwable ignored) {
        }
    }

    boolean matchesCandidate(String entryName, String pluginType, String factoryClassName) {
        if (entryName == null || !entryName.startsWith(PACKAGE_PREFIX)) {
            return false;
        }
        if (entryName.startsWith(SHADE_PREFIX)
                || entryName.startsWith(ENGINE_PREFIX)
                || ENV_COMMON_OPTIONS.equals(entryName)) {
            return false;
        }
        boolean matchedSuffix = false;
        for (String suffix : CLASS_SUFFIXES) {
            if (entryName.endsWith(suffix)) {
                matchedSuffix = true;
                break;
            }
        }
        if (!matchedSuffix) {
            return false;
        }
        if (!matchesPluginRole(entryName, pluginType)) {
            return false;
        }
        if (isSharedConnectorCommonOptions(entryName, pluginType)) {
            return true;
        }
        List<String> allowedPrefixes = resolveAllowedPackagePrefixes(factoryClassName);
        if (allowedPrefixes.isEmpty()) {
            return true;
        }
        for (String prefix : allowedPrefixes) {
            if (entryName.startsWith(prefix)) {
                return true;
            }
        }
        return false;
    }

    private boolean isSharedConnectorCommonOptions(String entryName, String pluginType) {
        if (CONNECTOR_COMMON_OPTIONS.equals(entryName)) {
            return true;
        }
        String normalizedType = pluginType == null ? "" : pluginType.toLowerCase(Locale.ROOT);
        if ("source".equals(normalizedType) && SOURCE_CONNECTOR_COMMON_OPTIONS.equals(entryName)) {
            return true;
        }
        return "sink".equals(normalizedType) && SINK_CONNECTOR_COMMON_OPTIONS.equals(entryName);
    }

    private boolean matchesPluginRole(String entryName, String pluginType) {
        if (entryName == null || ENV_COMMON_OPTIONS.equals(entryName)) {
            return false;
        }
        String normalizedType = pluginType == null ? "" : pluginType.toLowerCase(Locale.ROOT);
        String lowerEntry = entryName.toLowerCase(Locale.ROOT);
        int lastSlash = lowerEntry.lastIndexOf('/');
        String simpleName = lastSlash >= 0 ? lowerEntry.substring(lastSlash + 1) : lowerEntry;
        if (simpleName.endsWith(".class")) {
            simpleName = simpleName.substring(0, simpleName.length() - ".class".length());
        }
        switch (normalizedType) {
            case "source":
                return !simpleName.contains("sink")
                        && !lowerEntry.contains("/sink/")
                        && !simpleName.contains("savemode")
                        && !simpleName.contains("transform")
                        && !lowerEntry.contains("/transform/")
                        && !lowerEntry.contains("/catalog/");
            case "sink":
                return !simpleName.contains("source")
                        && !lowerEntry.contains("/source/")
                        && !simpleName.contains("transform")
                        && !lowerEntry.contains("/transform/")
                        && !lowerEntry.contains("/catalog/");
            case "transform":
                return !simpleName.contains("source")
                        && !lowerEntry.contains("/source/")
                        && !simpleName.contains("sink")
                        && !lowerEntry.contains("/sink/")
                        && !simpleName.contains("savemode")
                        && !lowerEntry.contains("/catalog/");
            case "catalog":
                return !simpleName.contains("source")
                        && !lowerEntry.contains("/source/")
                        && !simpleName.contains("sink")
                        && !lowerEntry.contains("/sink/");
            default:
                return true;
        }
    }

    static List<String> resolveAllowedPackagePrefixes(String factoryClassName) {
        if (factoryClassName == null || factoryClassName.trim().isEmpty()) {
            return Collections.emptyList();
        }
        String path = factoryClassName.trim().replace('.', '/');
        String[] segments = path.split("/");
        if (segments.length < 5
                || !"org".equals(segments[0])
                || !"apache".equals(segments[1])
                || !"seatunnel".equals(segments[2])) {
            return Collections.emptyList();
        }
        List<String> prefixes = new ArrayList<>();
        if ("connectors".equals(segments[3])) {
            if ("seatunnel".equals(segments[4]) && segments.length >= 6) {
                prefixes.add("org/apache/seatunnel/connectors/seatunnel/" + segments[5] + "/");
                return prefixes;
            }
            if ("cdc".equals(segments[4]) && segments.length >= 6) {
                prefixes.add("org/apache/seatunnel/connectors/cdc/" + segments[5] + "/");
                prefixes.add("org/apache/seatunnel/connectors/cdc/base/");
                return prefixes;
            }
            prefixes.add("org/apache/seatunnel/connectors/" + segments[4] + "/");
            return prefixes;
        }
        if ("transform".equals(segments[3]) && segments.length >= 5) {
            prefixes.add("org/apache/seatunnel/transform/" + segments[4] + "/");
            prefixes.add("org/apache/seatunnel/transform/common/");
            return prefixes;
        }
        return Collections.emptyList();
    }

    private String toClassName(Path root, Path file) {
        String relative = root.relativize(file).toString().replace('\\', '/');
        return relative.replace('/', '.').replace(".class", "");
    }

    private Path resolvePath(String location) {
        if (location == null || location.trim().isEmpty()) {
            return null;
        }
        try {
            if (location.startsWith("file:")) {
                return Paths.get(new URL(location).toURI());
            }
            return Paths.get(location);
        } catch (Exception e) {
            return null;
        }
    }

    static class ScanResult {
        private final List<PluginOptionDescriptor> options;
        private final List<String> warnings;

        ScanResult(List<PluginOptionDescriptor> options, List<String> warnings) {
            this.options = Collections.unmodifiableList(options);
            this.warnings = Collections.unmodifiableList(warnings);
        }

        List<PluginOptionDescriptor> getOptions() {
            return options;
        }

        List<String> getWarnings() {
            return warnings;
        }
    }
}
