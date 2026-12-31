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

import java.net.URLClassLoader;
import java.util.Collections;
import java.util.List;
import java.util.function.BiConsumer;

public final class ConnectorScope implements AutoCloseable {
    private final ClassLoader previous;
    private final URLClassLoader loader;
    private final ClassLoader effective;

    public ConnectorScope(ClassLoader parent, String type, String name) {
        this(parent, type, name, Collections.emptyList());
    }

    public ConnectorScope(ClassLoader parent, String type, String name, List<String> jars) {
        previous = Thread.currentThread().getContextClassLoader();
        loader = PluginClassLoaderUtils.createConnectorClassLoader(parent, type, name, jars);
        effective = loader == null ? parent : loader;
        Thread.currentThread().setContextClassLoader(effective);
    }

    public static <T> BiConsumer<ClassLoader, T> keepClasspathFixed() {
        return (loader, additions) -> {};
    }

    public ClassLoader classLoader() {
        return effective;
    }

    @Override
    public void close() {
        Thread.currentThread().setContextClassLoader(previous);
        PluginClassLoaderUtils.closeQuietly(loader);
    }
}
