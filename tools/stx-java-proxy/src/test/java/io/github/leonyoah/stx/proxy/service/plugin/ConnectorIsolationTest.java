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

import org.apache.seatunnel.api.configuration.util.OptionRule;
import org.apache.seatunnel.api.source.SeaTunnelSource;
import org.apache.seatunnel.api.table.factory.Factory;
import org.apache.seatunnel.api.table.factory.FactoryUtil;
import org.apache.seatunnel.api.table.factory.TableSourceFactory;
import org.apache.seatunnel.api.table.factory.TableTransformFactory;

import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import io.github.leonyoah.stx.proxy.service.support.ProxyException;

import java.io.InputStream;
import java.net.URLClassLoader;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import java.util.jar.JarEntry;
import java.util.jar.JarOutputStream;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNotSame;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

public class ConnectorIsolationTest {
    private static final String HOME = "stx.java.proxy.seatunnel.home";
    private static final String EXTRA = "stx.connector.paths";
    private static final String PG = "Postgres-CDC";
    private static final String OG = "Opengauss-CDC";
    private static final String CONNECTION =
            "io.debezium.connector.postgresql.connection.PostgresConnection";
    private static final String DRIVER = "org.postgresql.Driver";
    private static final String SHADED = "org.apache.seatunnel.shade." + DRIVER;
    private static final String VERSION = Factory.class.getPackage().getImplementationVersion();
    private final ClassLoader parent = Thread.currentThread().getContextClassLoader();
    private String oldHome;
    private String oldExtra;
    @TempDir Path home;

    @BeforeEach
    void setup() throws Exception {
        oldHome = System.setProperty(HOME, home.toString());
        oldExtra = System.clearProperty(EXTRA);
        Files.createDirectories(home.resolve("connectors"));
    }

    @AfterEach
    void teardown() {
        restore(HOME, oldHome);
        restore(EXTRA, oldExtra);
        PluginClassLoaderUtils.clearCachedClassLoadersForTest();
        assertSame(parent, Thread.currentThread().getContextClassLoader());
    }

    private static void restore(String key, String value) {
        if (value == null) System.clearProperty(key);
        else System.setProperty(key, value);
    }

    private void mapping(String... lines) throws Exception {
        Files.write(
                home.resolve("connectors/plugin-mapping.properties"),
                Arrays.asList(lines),
                StandardCharsets.UTF_8);
    }

    private Path install(String artifact) throws Exception {
        String file = "connector-cdc-" + artifact + "-" + VERSION + ".jar";
        return Files.copy(
                Paths.get("target", "cdc-plugins", VERSION, file),
                home.resolve("connectors").resolve(file));
    }

    private static Path origin(Class<?> type) throws Exception {
        return Paths.get(type.getProtectionDomain().getCodeSource().getLocation().toURI())
                .toRealPath();
    }

    private static void checkCdc(ClassLoader parent, String id, Path plugin, Path driver)
            throws Exception {
        ClassLoader previous = Thread.currentThread().getContextClassLoader();
        try (ConnectorScope scope = new ConnectorScope(parent, "source", id)) {
            ClassLoader loader = scope.classLoader();
            TableSourceFactory factory =
                    FactoryUtil.discoverFactory(loader, TableSourceFactory.class, id);
            assertEquals(plugin.toRealPath(), origin(factory.getClass()));
            Class<?> connection = Class.forName(CONNECTION, true, loader);
            assertEquals(plugin.toRealPath(), origin(connection));
            assertEquals(
                    driver.toRealPath(),
                    origin(
                            Class.forName(
                                    id.equals(PG) ? DRIVER : SHADED,
                                    false,
                                    connection.getClassLoader())));
            if (id.equals(PG))
                assertThrows(ClassNotFoundException.class, () -> loader.loadClass(SHADED));
        }
        assertSame(previous, Thread.currentThread().getContextClassLoader());
    }

    @Test
    void realCdcPluginsCanAlternateAndRunConcurrentlyAfterFullDiscovery() throws Exception {
        mapping(
                "seatunnel.source.Postgres-CDC=connector-cdc-postgres",
                "seatunnel.source.Opengauss-CDC=connector-cdc-opengauss");
        Path pg = install("postgres");
        Path og = install("opengauss");
        install("base");
        Path privateDir =
                Files.createDirectories(home.resolve("plugins/connector-cdc-postgres/lib"));
        Path driver =
                Files.copy(
                        origin(org.postgresql.Driver.class), privateDir.resolve("postgresql.jar"));
        Map<String, Object> request = new HashMap<>();
        request.put("pluginType", "source");
        request.put("factoryIdentifier", PG);
        PluginRuntimeService service = new PluginRuntimeService();
        List<String> plugins = new ArrayList<>();
        service.list(request)
                .getPlugins()
                .forEach(info -> plugins.add(info.getFactoryIdentifier()));
        assertTrue(plugins.containsAll(Arrays.asList(PG, OG)), plugins.toString());
        try (URLClassLoader all =
                PluginClassLoaderUtils.createClassLoaderFromSeatunnelHome(parent)) {
            assertEquals(og.toRealPath(), origin(all.loadClass(CONNECTION)));
            checkCdc(all, PG, pg, driver);
            checkCdc(all, OG, og, og);
            checkCdc(all, PG, pg, driver);
        }
        ExecutorService pool = Executors.newFixedThreadPool(4);
        try {
            List<Future<Void>> checks = new ArrayList<>();
            for (int i = 0; i < 16; i++) {
                boolean postgres = i % 2 == 0;
                checks.add(
                        pool.submit(
                                () -> {
                                    if (postgres) checkCdc(parent, PG, pg, driver);
                                    else checkCdc(parent, OG, og, og);
                                    return null;
                                }));
            }
            for (Future<Void> check : checks) check.get(20, TimeUnit.SECONDS);
        } finally {
            pool.shutdownNow();
        }
        request.put(
                "pluginJars",
                Arrays.asList(
                        og.toString(),
                        pg.toString(),
                        driver.toString(),
                        home.resolve("connectors/connector-cdc-base-" + VERSION + ".jar")
                                .toString()));
        try (PluginRuntimeService.PluginExecutionContext context = service.openContext(request)) {
            assertEquals(pg.toRealPath(), origin(service.discoverFactory(context, PG).getClass()));
            assertFalse(context.getPluginJars().contains(og.toString()));
        }
    }

    @Test
    void embeddedPostgresProviderDoesNotReplaceMissingConnector() throws Exception {
        install("opengauss");
        install("base");
        try (ConnectorScope scope = new ConnectorScope(parent, "source", PG)) {
            assertThrows(
                    ClassNotFoundException.class, () -> scope.classLoader().loadClass(CONNECTION));
        }
        Path pg = install("postgres");
        try (ConnectorScope scope = new ConnectorScope(parent, "source", PG)) {
            assertEquals(pg.toRealPath(), origin(scope.classLoader().loadClass(CONNECTION)));
        }
    }

    @Test
    void mappedPluginKeepsOnlyOwnDependenciesAndSharedLibraries() throws Exception {
        mapping("seatunnel.source.Alias=connector-cdc-foo", "seatunnel.sink.Alias=connector-bar");
        String source = jar("connectors/connector-cdc-foo-3.1.0.jar", AliasSource.class);
        String sink = jar("connectors/connector-bar-3.1.0.jar");
        String base = jar("connectors/connector-cdc-base-3.1.0.jar");
        String own = jar("plugins/connector-cdc-foo/nested/connector-helper.jar");
        String other = jar("plugins/connector-bar/lib/driver.jar");
        String common = jar("plugins/shared/nested/public.jar");
        String flat = jar("plugins/public.jar");
        String lib = jar("lib/aaa.jar");
        jar("connectors/unrelated-3.1.jar", CustomTransform.class);
        try (ConnectorScope scope = new ConnectorScope(parent, "source", "ALIAS")) {
            assertEquals(
                    Arrays.asList(source, own, base, flat, common, lib),
                    PluginClassLoaderUtils.pluginJars(scope.classLoader()));
            assertEquals(
                    Paths.get(source).toRealPath(),
                    origin(
                            FactoryUtil.discoverFactory(
                                            scope.classLoader(), TableSourceFactory.class, "Alias")
                                    .getClass()));
            try (ConnectorScope nested = new ConnectorScope(scope.classLoader(), "sink", "Alias")) {
                assertEquals(
                        Arrays.asList(sink, other, flat, common, lib),
                        PluginClassLoaderUtils.pluginJars(nested.classLoader()));
                assertSame(parent, nested.classLoader().getParent());
            }
            assertSame(scope.classLoader(), Thread.currentThread().getContextClassLoader());
        }
    }

    @Test
    void mappedBuildSuffixRetainsPrivateDependenciesAndRejectsDuplicateVersions() throws Exception {
        mapping(
                "seatunnel.source.Alias=connector-custom",
                "seatunnel.source.Other=connector-custom-other");
        String plugin = jar("connectors/connector-custom-vendor-3.1.0.jar", AliasSource.class);
        String privateJar = jar("plugins/connector-custom/lib/dep.jar");
        jar("connectors/connector-custom-other-3.1.0.jar", CustomTransform.class);
        try (URLClassLoader loader = loader("Alias")) {
            assertEquals(
                    Arrays.asList(plugin, privateJar), PluginClassLoaderUtils.pluginJars(loader));
        }
        jar("connectors/connector-custom-3.0.0.jar", AliasSource.class);
        assertThrows(ProxyException.class, () -> loader("Alias"));
    }

    @Test
    void unmappedProvidersInExtraPathsAndBuiltinTransformsAreSelectedIndividually()
            throws Exception {
        String custom = jar("extra/bespoke-12.0.jar", AliasSource.class);
        String transform = jar("lib/seatunnel-transforms-v2-3.1.0.jar", CustomTransform.class);
        String support = jar("extra/support.jar");
        System.setProperty(EXTRA, home.resolve("extra").toString());
        try (ConnectorScope scope = new ConnectorScope(parent, "source", "alias")) {
            assertEquals(
                    Arrays.asList(custom, support),
                    PluginClassLoaderUtils.pluginJars(scope.classLoader()));
        }
        try (ConnectorScope scope = new ConnectorScope(parent, "transform", "project")) {
            assertEquals(
                    Arrays.asList(transform, support),
                    PluginClassLoaderUtils.pluginJars(scope.classLoader()));
        }
        try (ConnectorScope scope =
                new ConnectorScope(parent, "source", "alias", Arrays.asList(custom, transform))) {
            assertEquals(
                    Collections.singletonList(custom),
                    PluginClassLoaderUtils.pluginJars(scope.classLoader()));
        }
        assertThrows(
                ProxyException.class,
                () ->
                        new ConnectorScope(
                                parent,
                                "source",
                                "alias",
                                Collections.singletonList(home.resolve("missing.jar").toString())));
    }

    @Test
    void explicitRenamedProviderIgnoresUnrelatedJarDespiteHomeMapping() throws Exception {
        mapping("seatunnel.source.Alias=connector-remote");
        String renamed = jar("external/renamed.jar", AliasSource.class);
        String other = jar("external/unrelated.jar", CustomTransform.class);
        String original = jar("connectors/connector-remote-3.1.0.jar", AliasSource.class);
        try (ConnectorScope scope =
                new ConnectorScope(parent, "source", "Alias", Arrays.asList(other, renamed))) {
            assertEquals(
                    Collections.singletonList(renamed),
                    PluginClassLoaderUtils.pluginJars(scope.classLoader()));
            assertEquals(
                    Paths.get(renamed).toRealPath(),
                    origin(scope.classLoader().loadClass(AliasSource.class.getName())));
        }
        try (URLClassLoader homeLoader = loader("Alias")) {
            assertEquals(
                    Collections.singletonList(original),
                    PluginClassLoaderUtils.pluginJars(homeLoader));
        }
    }

    @Test
    void reloadingProviderAtSamePathDropsStaleIdentifier() throws Exception {
        String plugin = jar("connectors/bespoke.jar", AliasSource.class);
        try (URLClassLoader first = loader("Alias")) {
            assertEquals(
                    Collections.singletonList(plugin), PluginClassLoaderUtils.pluginJars(first));
            Path replacement = Paths.get(jar("replacement.jar", CustomTransform.class));
            Files.move(
                    replacement,
                    Paths.get(plugin),
                    java.nio.file.StandardCopyOption.REPLACE_EXISTING);
            try (URLClassLoader updated = loader("Alias")) {
                assertNotSame(first, updated);
                assertTrue(PluginClassLoaderUtils.pluginJars(updated).isEmpty());
            }
            try (ConnectorScope scope = new ConnectorScope(parent, "transform", "Project")) {
                assertEquals(
                        Collections.singletonList(plugin),
                        PluginClassLoaderUtils.pluginJars(scope.classLoader()));
            }
        }
    }

    @Test
    void reloadRetiresOnlyAffectedPluginAndWaitsForWorkerLease() throws Exception {
        String alpha = jar("connectors/connector-alpha.jar");
        jar("connectors/connector-beta.jar");
        mapping("seatunnel.source.alias=connector-alpha");
        try (URLClassLoader first = loader("alias");
                URLClassLoader beta = loader("beta")) {
            jar("plugins/connector-alpha/lib/new.jar");
            try (URLClassLoader unchanged = loader("beta");
                    URLClassLoader updated = loader("alias")) {
                assertSame(beta, unchanged);
                assertNotSame(first, updated);
                assertNotNull(first.findResource("marker"));
                mapping("seatunnel.source.alias=connector-beta");
                try (URLClassLoader remapped = loader("alias")) {
                    assertNotSame(updated, remapped);
                    assertFalse(PluginClassLoaderUtils.pluginJars(remapped).contains(alpha));
                }
            }
        }
        URLClassLoader explicit =
                PluginClassLoaderUtils.createConnectorClassLoader(
                        parent, "source", "alpha", Collections.singletonList(alpha));
        try (AutoCloseable worker = PluginClassLoaderUtils.retain(explicit)) {
            explicit.close();
            assertNotNull(explicit.findResource("marker"));
        }
        assertNull(explicit.findResource("marker"));
    }

    private URLClassLoader loader(String id) {
        return PluginClassLoaderUtils.createConnectorClassLoader(
                parent, "source", id, Collections.emptyList());
    }

    private String jar(String path, Class<?>... providers) throws Exception {
        Path file = home.resolve(path);
        Files.createDirectories(file.getParent());
        try (JarOutputStream out = new JarOutputStream(Files.newOutputStream(file))) {
            out.putNextEntry(new JarEntry("marker"));
            out.closeEntry();
            for (Class<?> provider : providers) {
                String name = provider.getName().replace('.', '/') + ".class";
                try (InputStream in = parent.getResourceAsStream(name)) {
                    out.putNextEntry(new JarEntry(name));
                    byte[] bytes = new byte[4096];
                    int n;
                    while ((n = in.read(bytes)) != -1) out.write(bytes, 0, n);
                    out.closeEntry();
                }
                out.putNextEntry(new JarEntry("META-INF/services/" + Factory.class.getName()));
                out.write((provider.getName() + "\n").getBytes(StandardCharsets.UTF_8));
                out.closeEntry();
            }
        }
        return file.toString();
    }

    public static class AliasSource implements TableSourceFactory {
        public String factoryIdentifier() {
            return "Alias";
        }

        public OptionRule optionRule() {
            return OptionRule.builder().build();
        }

        public Class<? extends SeaTunnelSource> getSourceClass() {
            return null;
        }
    }

    public static class CustomTransform implements TableTransformFactory {
        public String factoryIdentifier() {
            return "Project";
        }

        public OptionRule optionRule() {
            return OptionRule.builder().build();
        }
    }
}
