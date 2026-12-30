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

import java.io.IOException;
import java.net.URL;
import java.net.URLClassLoader;
import java.util.Enumeration;

class PluginLoader extends URLClassLoader {
    private final boolean isolated;

    PluginLoader(URL[] urls, ClassLoader parent, boolean isolated) {
        super(urls, parent);
        this.isolated = isolated;
    }

    @Override
    protected Class<?> loadClass(String name, boolean resolve) throws ClassNotFoundException {
        if (!isolated || shared(name)) return super.loadClass(name, resolve);
        synchronized (getClassLoadingLock(name)) {
            Class<?> loaded = findLoadedClass(name);
            if (loaded == null) {
                try {
                    loaded = findClass(name);
                } catch (ClassNotFoundException absent) {
                    return super.loadClass(name, resolve);
                }
            }
            if (resolve) resolveClass(loaded);
            return loaded;
        }
    }

    private static boolean shared(String name) {
        return name.startsWith("java.")
                || name.startsWith("javax.")
                || name.startsWith("jdk.")
                || name.startsWith("sun.")
                || name.startsWith("org.slf4j.")
                || name.startsWith("org.apache.logging.")
                || name.startsWith("org.apache.seatunnel.api.")
                || name.startsWith("org.apache.seatunnel.common.")
                || name.startsWith("org.apache.seatunnel.engine.")
                || name.startsWith("org.apache.seatunnel.plugin.discovery.")
                || name.startsWith("org.apache.seatunnel.shade.com.typesafe.");
    }

    private boolean localService(String name) {
        return isolated
                && (ConnectorClasspath.isPluginService(name)
                        || name.equals("META-INF/services/java.sql.Driver"));
    }

    @Override
    public Enumeration<URL> getResources(String name) throws IOException {
        return localService(name) ? findResources(name) : super.getResources(name);
    }

    @Override
    public URL getResource(String name) {
        if (!isolated) return super.getResource(name);
        URL local = findResource(name);
        return local != null || localService(name) ? local : super.getResource(name);
    }
}
