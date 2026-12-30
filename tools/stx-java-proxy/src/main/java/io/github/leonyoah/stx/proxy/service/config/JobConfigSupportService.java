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

package io.github.leonyoah.stx.proxy.service.config;

import org.apache.seatunnel.shade.com.typesafe.config.Config;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigException;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigFactory;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigParseOptions;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigResolveOptions;
import org.apache.seatunnel.shade.com.typesafe.config.ConfigSyntax;
import org.apache.seatunnel.shade.com.typesafe.config.impl.Parseable;

import org.apache.seatunnel.api.common.PluginIdentifier;
import org.apache.seatunnel.api.configuration.ReadonlyConfig;
import org.apache.seatunnel.api.sink.SeaTunnelSink;
import org.apache.seatunnel.api.source.SeaTunnelSource;
import org.apache.seatunnel.api.source.SourceSplit;
import org.apache.seatunnel.api.table.catalog.CatalogTable;
import org.apache.seatunnel.api.table.catalog.Column;
import org.apache.seatunnel.api.table.catalog.ConstraintKey;
import org.apache.seatunnel.api.table.catalog.PrimaryKey;
import org.apache.seatunnel.api.table.catalog.TableSchema;
import org.apache.seatunnel.api.table.factory.FactoryUtil;
import org.apache.seatunnel.api.transform.SeaTunnelTransform;
import org.apache.seatunnel.core.starter.utils.ConfigBuilder;
import org.apache.seatunnel.engine.core.parse.ConfigParserUtil;
import org.apache.seatunnel.plugin.discovery.seatunnel.SeaTunnelSinkPluginDiscovery;
import org.apache.seatunnel.plugin.discovery.seatunnel.SeaTunnelSourcePluginDiscovery;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import io.github.leonyoah.stx.proxy.model.DatasetDag;
import io.github.leonyoah.stx.proxy.model.JobConfigContext;
import io.github.leonyoah.stx.proxy.model.NodeKind;
import io.github.leonyoah.stx.proxy.model.ProxyEdge;
import io.github.leonyoah.stx.proxy.model.ProxyNode;
import io.github.leonyoah.stx.proxy.service.plugin.PluginClassLoaderUtils;
import io.github.leonyoah.stx.proxy.service.support.ProxyException;
import io.github.leonyoah.stx.proxy.service.support.ProxyRequestUtils;
import io.github.leonyoah.stx.proxy.service.support.StringUtils;
import scala.Tuple2;

import java.io.Serializable;
import java.net.URLClassLoader;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;
import java.util.Properties;
import java.util.Set;
import java.util.concurrent.TimeUnit;
import java.util.function.Function;

import static org.apache.seatunnel.api.options.ConnectorCommonOptions.PLUGIN_INPUT;
import static org.apache.seatunnel.api.options.ConnectorCommonOptions.PLUGIN_NAME;
import static org.apache.seatunnel.api.options.ConnectorCommonOptions.PLUGIN_OUTPUT;
import static org.apache.seatunnel.api.table.factory.FactoryUtil.DEFAULT_ID;

public class JobConfigSupportService {
    private static final Logger LOG = LoggerFactory.getLogger(JobConfigSupportService.class);

    public JobConfigContext parseJobContext(Map<String, Object> request) {
        return parseJobContext(request, false);
    }

    public JobConfigContext parseJobContext(
            Map<String, Object> request, boolean skipOfficialDisplayPaths) {
        return parseJobContext(request, skipOfficialDisplayPaths, ProgressListener.NOOP);
    }

    public JobConfigContext parseJobContext(
            Map<String, Object> request,
            boolean skipOfficialDisplayPaths,
            ProgressListener listener) {
        try {
            Config jobConfig = loadJobConfig(request);
            int analysisParallelism = AnalysisParallelism.fromRequest(request);
            List<Config> sources = getConfigList(jobConfig, "source");
            List<Config> transforms = getConfigList(jobConfig, "transform");
            List<Config> sinks = getConfigList(jobConfig, "sink");

            ConfigParserUtil.checkGraph(sources, transforms, sinks);

            boolean simpleGraph = isSimpleGraph(sources, transforms, sinks);
            List<String> warnings = new ArrayList<>();
            Map<String, List<CatalogTable>> datasetCatalogTables = new LinkedHashMap<>();
            DatasetDag graph =
                    buildGraph(
                            jobConfig,
                            sources,
                            transforms,
                            sinks,
                            simpleGraph,
                            warnings,
                            skipOfficialDisplayPaths,
                            listener,
                            datasetCatalogTables,
                            analysisParallelism);
            return new JobConfigContext(
                    jobConfig,
                    sources,
                    transforms,
                    sinks,
                    simpleGraph,
                    warnings,
                    graph,
                    datasetCatalogTables,
                    analysisParallelism);
        } catch (ConfigException e) {
            throw new ProxyException(400, "Config parse failed: " + e.getMessage(), e);
        } catch (ProxyException e) {
            throw e;
        } catch (Exception e) {
            throw new ProxyException(400, "Config dag inspection failed: " + e.getMessage(), e);
        }
    }

    public String nodeId(NodeKind kind, int index) {
        return kind.name().toLowerCase() + "-" + index;
    }

    public String getOutputDataset(ReadonlyConfig config) {
        return config.getOptional(PLUGIN_OUTPUT).orElse(DEFAULT_ID);
    }

    public List<String> getInputDatasets(ReadonlyConfig config) {
        return config.getOptional(PLUGIN_INPUT).orElse(Collections.singletonList(DEFAULT_ID));
    }

    private DatasetDag buildGraph(
            Config jobConfig,
            List<Config> sources,
            List<Config> transforms,
            List<Config> sinks,
            boolean simpleGraph,
            List<String> warnings) {
        return buildGraph(
                jobConfig,
                sources,
                transforms,
                sinks,
                simpleGraph,
                warnings,
                false,
                ProgressListener.NOOP,
                new LinkedHashMap<>(),
                AnalysisParallelism.DEFAULT);
    }

    private DatasetDag buildGraph(
            Config jobConfig,
            List<Config> sources,
            List<Config> transforms,
            List<Config> sinks,
            boolean simpleGraph,
            List<String> warnings,
            boolean skipOfficialDisplayPaths,
            ProgressListener listener,
            Map<String, List<CatalogTable>> datasetCatalogTables,
            int analysisParallelism) {
        List<ProxyNode> nodes = new ArrayList<>();
        List<ProxyEdge> edges = new ArrayList<>();
        Map<String, String> producers = new LinkedHashMap<>();
        Map<String, OfficialNodeDisplayInfo> displayPaths =
                skipOfficialDisplayPaths
                        ? Collections.emptyMap()
                        : resolveOfficialDisplayPaths(
                                sources,
                                transforms,
                                sinks,
                                listener,
                                datasetCatalogTables,
                                analysisParallelism);

        for (int i = 0; i < sources.size(); i++) {
            ReadonlyConfig readonlyConfig = ReadonlyConfig.fromConfig(sources.get(i));
            String nodeId = nodeId(NodeKind.SOURCE, i);
            String output = getOutputDataset(readonlyConfig);
            nodes.add(
                    new ProxyNode(
                            nodeId,
                            NodeKind.SOURCE,
                            readonlyConfig.get(PLUGIN_NAME),
                            i,
                            Collections.emptyList(),
                            output,
                            getNodeDisplayPaths(
                                    displayPaths, nodeId, Collections.singletonList(output)),
                            getNodeDisplayColumns(displayPaths, nodeId),
                            getNodeDisplaySchemas(displayPaths, nodeId),
                            displayPaths.containsKey(nodeId)
                                    ? displayPaths.get(nodeId).sourceMetadata
                                    : null));
            producers.put(output, nodeId);
        }

        for (int i = 0; i < transforms.size(); i++) {
            ReadonlyConfig readonlyConfig = ReadonlyConfig.fromConfig(transforms.get(i));
            String nodeId = nodeId(NodeKind.TRANSFORM, i);
            List<String> inputs = getInputDatasets(readonlyConfig);
            String output = getOutputDataset(readonlyConfig);
            nodes.add(
                    new ProxyNode(
                            nodeId,
                            NodeKind.TRANSFORM,
                            readonlyConfig.get(PLUGIN_NAME),
                            i,
                            inputs,
                            output,
                            getNodeDisplayPaths(
                                    displayPaths, nodeId, buildTransformFallback(output, inputs)),
                            getNodeDisplayColumns(displayPaths, nodeId),
                            getNodeDisplaySchemas(displayPaths, nodeId)));
            producers.put(output, nodeId);
        }

        for (int i = 0; i < sinks.size(); i++) {
            ReadonlyConfig readonlyConfig = ReadonlyConfig.fromConfig(sinks.get(i));
            String nodeId = nodeId(NodeKind.SINK, i);
            List<String> inputs = getInputDatasets(readonlyConfig);
            nodes.add(
                    new ProxyNode(
                            nodeId,
                            NodeKind.SINK,
                            readonlyConfig.get(PLUGIN_NAME),
                            i,
                            inputs,
                            null,
                            getNodeDisplayPaths(displayPaths, nodeId, inputs),
                            getNodeDisplayColumns(displayPaths, nodeId),
                            getNodeDisplaySchemas(displayPaths, nodeId)));
        }

        if (simpleGraph) {
            if (transforms.isEmpty()) {
                addSimpleEdge(
                        sources.get(0),
                        nodeId(NodeKind.SOURCE, 0),
                        sinks.get(0),
                        nodeId(NodeKind.SINK, 0),
                        warnings,
                        edges);
            } else {
                addSimpleEdge(
                        sources.get(0),
                        nodeId(NodeKind.SOURCE, 0),
                        transforms.get(0),
                        nodeId(NodeKind.TRANSFORM, 0),
                        warnings,
                        edges);
                addSimpleEdge(
                        transforms.get(0),
                        nodeId(NodeKind.TRANSFORM, 0),
                        sinks.get(0),
                        nodeId(NodeKind.SINK, 0),
                        warnings,
                        edges);
            }
            return new DatasetDag(nodes, edges);
        }

        for (int i = 0; i < transforms.size(); i++) {
            ReadonlyConfig readonlyConfig = ReadonlyConfig.fromConfig(transforms.get(i));
            String nodeId = nodeId(NodeKind.TRANSFORM, i);
            for (String input : getInputDatasets(readonlyConfig)) {
                edges.add(new ProxyEdge(input, producers.get(input), nodeId));
            }
        }

        for (int i = 0; i < sinks.size(); i++) {
            ReadonlyConfig readonlyConfig = ReadonlyConfig.fromConfig(sinks.get(i));
            String nodeId = nodeId(NodeKind.SINK, i);
            for (String input : getInputDatasets(readonlyConfig)) {
                edges.add(new ProxyEdge(input, producers.get(input), nodeId));
            }
        }

        return new DatasetDag(nodes, edges);
    }

    private void addSimpleEdge(
            Config left,
            String leftNodeId,
            Config right,
            String rightNodeId,
            List<String> warnings,
            List<ProxyEdge> edges) {
        ReadonlyConfig leftConfig = ReadonlyConfig.fromConfig(left);
        ReadonlyConfig rightConfig = ReadonlyConfig.fromConfig(right);
        String output = getOutputDataset(leftConfig);
        String input = getInputDatasets(rightConfig).get(0);
        String dataset =
                resolveSimpleDataset(
                        output,
                        input,
                        leftConfig.get(PLUGIN_NAME),
                        rightConfig.get(PLUGIN_NAME),
                        warnings);
        edges.add(new ProxyEdge(dataset, leftNodeId, rightNodeId));
    }

    private String resolveSimpleDataset(
            String output,
            String input,
            String leftPluginName,
            String rightPluginName,
            List<String> warnings) {
        if (StringUtils.equals(output, input)) {
            return output;
        }
        if (DEFAULT_ID.equals(output) && !DEFAULT_ID.equals(input)) {
            warnings.add(
                    String.format(
                            "Simple graph compatibility linked %s to %s by sink/transform input '%s'.",
                            leftPluginName, rightPluginName, input));
            return input;
        }
        if (!DEFAULT_ID.equals(output) && DEFAULT_ID.equals(input)) {
            warnings.add(
                    String.format(
                            "Simple graph compatibility linked %s to %s by source/transform output '%s'.",
                            leftPluginName, rightPluginName, output));
            return output;
        }
        warnings.add(
                String.format(
                        "Simple graph compatibility linked %s(%s) to %s(%s) even though dataset ids differ.",
                        leftPluginName, output, rightPluginName, input));
        return output;
    }

    private Config loadJobConfig(Map<String, Object> request) {
        String content = ProxyRequestUtils.getOptionalString(request, "content");
        String contentFormat = ProxyRequestUtils.getOptionalString(request, "contentFormat");
        String filePath = ProxyRequestUtils.getOptionalString(request, "filePath");
        List<String> variables = ProxyRequestUtils.getStringList(request, "variables");

        if (StringUtils.isNotBlank(content) && StringUtils.isNotBlank(filePath)) {
            throw new ProxyException(400, "Only one of 'content' or 'filePath' can be specified");
        }
        if (StringUtils.isBlank(content) && StringUtils.isBlank(filePath)) {
            throw new ProxyException(400, "Either 'content' or 'filePath' must be provided");
        }

        if (StringUtils.isNotBlank(filePath)) {
            return variables.isEmpty()
                    ? ConfigBuilder.of(filePath)
                    : ConfigBuilder.of(filePath, variables);
        }
        return parseConfigContent(content, variables, contentFormat);
    }

    private Config parseConfigContent(
            String content, List<String> variables, String contentFormat) {
        ConfigResolveOptions resolveOptions =
                ConfigResolveOptions.defaults().setAllowUnresolved(true);
        ConfigParseOptions parseOptions = buildParseOptions(contentFormat);
        Config config = ConfigFactory.parseString(content, parseOptions).resolve(resolveOptions);

        if (!variables.isEmpty()) {
            Properties properties = new Properties();
            for (String variable : variables) {
                if (variable == null) {
                    continue;
                }
                String[] pair = variable.split("=", 2);
                if (pair.length != 2 || StringUtils.isBlank(pair[0])) {
                    throw new ProxyException(
                            400, "Invalid variable, expected key=value: " + variable);
                }
                properties.setProperty(pair[0], pair[1]);
            }
            Config variableConfig =
                    Parseable.newProperties(
                                    properties,
                                    ConfigParseOptions.defaults()
                                            .setOriginDescription("proxy variables"))
                            .parse()
                            .toConfig();
            config = config.resolveWith(variableConfig, resolveOptions);
        }

        return config.resolveWith(ConfigFactory.systemProperties(), resolveOptions);
    }

    private ConfigParseOptions buildParseOptions(String contentFormat) {
        if (StringUtils.isBlank(contentFormat) || "hocon".equalsIgnoreCase(contentFormat)) {
            return ConfigParseOptions.defaults();
        }
        if ("json".equalsIgnoreCase(contentFormat)) {
            return ConfigParseOptions.defaults().setSyntax(ConfigSyntax.JSON);
        }
        throw new ProxyException(
                400, "Unsupported contentFormat: " + contentFormat + ", expected hocon or json");
    }

    private List<Config> getConfigList(Config jobConfig, String path) {
        if (!jobConfig.hasPath(path)) {
            return Collections.emptyList();
        }
        return new ArrayList<>(jobConfig.getConfigList(path));
    }

    private boolean isSimpleGraph(
            List<Config> sources, List<Config> transforms, List<Config> sinks) {
        return sources.size() == 1
                && sinks.size() == 1
                && (transforms.isEmpty() || transforms.size() == 1);
    }

    private Map<String, OfficialNodeDisplayInfo> resolveOfficialDisplayPaths(
            List<Config> sources,
            List<Config> transforms,
            List<Config> sinks,
            ProgressListener listener,
            Map<String, List<CatalogTable>> datasetCatalogTables,
            int analysisParallelism) {
        Map<String, OfficialNodeDisplayInfo> result = new LinkedHashMap<>();
        listener.onPlan(resolutionPlan(sources, transforms, sinks));
        ClassLoader originalClassLoader = Thread.currentThread().getContextClassLoader();
        URLClassLoader seatunnelHomeClassLoader = null;
        ClassLoader classLoader = originalClassLoader;
        try {
            seatunnelHomeClassLoader = createSeatunnelHomeClassLoader(originalClassLoader);
            if (seatunnelHomeClassLoader != null) {
                classLoader = seatunnelHomeClassLoader;
                Thread.currentThread().setContextClassLoader(classLoader);
            }
            final ClassLoader resolutionClassLoader = classLoader;

            List<IndexedConfig> sourceItems = new ArrayList<>();
            for (int i = 0; i < sources.size(); i++) {
                sourceItems.add(new IndexedConfig(i, sources.get(i)));
            }
            int sourceTableParallelism = sources.size() == 1 ? analysisParallelism : 1;
            List<NodeResolution> sourceResolutions =
                    CatalogTableBatchResolver.mapOrdered(
                            sourceItems,
                            resolutionClassLoader,
                            listener,
                            item ->
                                    resolveSourceNode(
                                            item.index,
                                            item.config,
                                            resolutionClassLoader,
                                            listener,
                                            sourceTableParallelism),
                            (index, resolution) -> {},
                            analysisParallelism);
            for (NodeResolution resolution : sourceResolutions) {
                datasetCatalogTables.put(resolution.output, resolution.catalogTables);
                result.put(resolution.nodeId, resolution.displayInfo);
            }

            for (int i = 0; i < transforms.size(); i++) {
                Config transformConfig = transforms.get(i);
                ReadonlyConfig readonlyConfig = ReadonlyConfig.fromConfig(transformConfig);
                String nodeId = nodeId(NodeKind.TRANSFORM, i);
                String output = getOutputDataset(readonlyConfig);
                List<CatalogTable> inputCatalogTables =
                        collectInputCatalogTables(readonlyConfig, datasetCatalogTables);
                CatalogTableBatchResolver.throwIfCancelled(listener);
                long started = System.nanoTime();
                try {
                    List<CatalogTable> catalogTables =
                            resolveTransformCatalogTables(
                                    readonlyConfig, inputCatalogTables, resolutionClassLoader);
                    datasetCatalogTables.put(output, catalogTables);
                    result.put(nodeId, toDisplayInfo(catalogTables));
                    emitNodeFinished(
                            listener,
                            NodeKind.TRANSFORM,
                            i,
                            transformConfig,
                            catalogTables,
                            started);
                } catch (Exception e) {
                    LOG.error(
                            "Official transform tablePath resolution failed. index={}, plugin={}, output={}",
                            i,
                            readonlyConfig.get(PLUGIN_NAME),
                            output,
                            e);
                    throw new ProxyException(
                            400,
                            buildOfficialResolutionError(
                                    "Transform", i, readonlyConfig.get(PLUGIN_NAME), e),
                            e);
                }
            }

            List<IndexedConfig> sinkItems = new ArrayList<>();
            for (int i = 0; i < sinks.size(); i++) {
                sinkItems.add(new IndexedConfig(i, sinks.get(i)));
            }
            int sinkTableParallelism = sinks.size() == 1 ? analysisParallelism : 1;
            List<NodeResolution> sinkResolutions =
                    CatalogTableBatchResolver.mapOrdered(
                            sinkItems,
                            resolutionClassLoader,
                            listener,
                            item ->
                                    resolveSinkNode(
                                            item.index,
                                            item.config,
                                            datasetCatalogTables,
                                            resolutionClassLoader,
                                            listener,
                                            sinkTableParallelism),
                            (index, resolution) -> {},
                            analysisParallelism);
            for (NodeResolution resolution : sinkResolutions) {
                result.put(resolution.nodeId, resolution.displayInfo);
            }

            return result;
        } finally {
            Thread.currentThread().setContextClassLoader(originalClassLoader);
            PluginClassLoaderUtils.closeQuietly(seatunnelHomeClassLoader);
        }
    }

    private NodeResolution resolveSourceNode(
            int index,
            Config sourceConfig,
            ClassLoader classLoader,
            ProgressListener listener,
            int tableParallelism) {
        ReadonlyConfig readonlyConfig = ReadonlyConfig.fromConfig(sourceConfig);
        String nodeId = nodeId(NodeKind.SOURCE, index);
        String output = getOutputDataset(readonlyConfig);
        long started = System.nanoTime();
        try {
            List<SourceCatalog> batches =
                    CatalogTableBatchResolver.resolveBatches(
                            nodeInfo(NodeKind.SOURCE, index, sourceConfig),
                            sourceConfig,
                            classLoader,
                            listener,
                            this::resolveSourceCatalog,
                            tableParallelism);
            List<CatalogTable> catalogTables = new ArrayList<>();
            for (SourceCatalog batch : batches) catalogTables.addAll(batch.output);
            OfficialNodeDisplayInfo info = toDisplayInfo(catalogTables);
            info.sourceMetadata =
                    SourceCatalog.metadata(
                            index, readonlyConfig.get(PLUGIN_NAME), sourceConfig, batches);
            emitNodeFinished(
                    listener, NodeKind.SOURCE, index, sourceConfig, catalogTables, started);
            return new NodeResolution(nodeId, output, catalogTables, info);
        } catch (Exception e) {
            if (CatalogTableBatchResolver.isCancellation(e)) {
                throw (ProxyException) e;
            }
            LOG.error(
                    "Official source tablePath resolution failed. index={}, plugin={}, output={}",
                    index,
                    readonlyConfig.get(PLUGIN_NAME),
                    output,
                    e);
            throw new ProxyException(
                    400,
                    buildOfficialResolutionError(
                            "Source", index, readonlyConfig.get(PLUGIN_NAME), e),
                    e);
        }
    }

    private NodeResolution resolveSinkNode(
            int index,
            Config sinkConfig,
            Map<String, List<CatalogTable>> datasetCatalogTables,
            ClassLoader classLoader,
            ProgressListener listener,
            int tableParallelism) {
        ReadonlyConfig readonlyConfig = ReadonlyConfig.fromConfig(sinkConfig);
        String nodeId = nodeId(NodeKind.SINK, index);
        List<CatalogTable> inputCatalogTables =
                collectInputCatalogTables(readonlyConfig, datasetCatalogTables);
        CatalogTableBatchResolver.throwIfCancelled(listener);
        long started = System.nanoTime();
        try {
            OfficialNodeDisplayInfo displayInfo =
                    resolveSinkDisplayInfo(
                            readonlyConfig,
                            inputCatalogTables,
                            classLoader,
                            nodeInfo(NodeKind.SINK, index, sinkConfig),
                            listener,
                            tableParallelism);
            emitNodeFinished(
                    listener, NodeKind.SINK, index, sinkConfig, inputCatalogTables, started);
            return new NodeResolution(nodeId, null, Collections.emptyList(), displayInfo);
        } catch (Exception e) {
            if (CatalogTableBatchResolver.isCancellation(e)) {
                throw (ProxyException) e;
            }
            LOG.error(
                    "Official sink tablePath resolution failed. index={}, plugin={}",
                    index,
                    readonlyConfig.get(PLUGIN_NAME),
                    e);
            throw new ProxyException(
                    400,
                    buildOfficialResolutionError("Sink", index, readonlyConfig.get(PLUGIN_NAME), e),
                    e);
        }
    }

    private static final class IndexedConfig {
        private final int index;
        private final Config config;

        private IndexedConfig(int index, Config config) {
            this.index = index;
            this.config = config;
        }
    }

    private static final class NodeResolution {
        private final String nodeId;
        private final String output;
        private final List<CatalogTable> catalogTables;
        private final OfficialNodeDisplayInfo displayInfo;

        private NodeResolution(
                String nodeId,
                String output,
                List<CatalogTable> catalogTables,
                OfficialNodeDisplayInfo displayInfo) {
            this.nodeId = nodeId;
            this.output = output;
            this.catalogTables = catalogTables;
            this.displayInfo = displayInfo;
        }
    }

    private Map<String, Object> nodeInfo(NodeKind kind, int index, Config config) {
        String kindName = kind.name().toLowerCase(Locale.ROOT);
        Map<String, Object> info = new LinkedHashMap<>();
        info.put("nodeId", nodeId(kind, index));
        info.put("kind", kindName);
        info.put(
                "connectorType",
                String.format(
                        "%s[%d]-%s",
                        StringUtils.capitalize(kindName),
                        index,
                        ReadonlyConfig.fromConfig(config).get(PLUGIN_NAME)));
        return info;
    }

    private List<Map<String, Object>> resolutionPlan(
            List<Config> sources, List<Config> transforms, List<Config> sinks) {
        List<Map<String, Object>> plan = new ArrayList<>();
        for (int i = 0; i < sources.size(); i++) {
            Map<String, Object> entry = nodeInfo(NodeKind.SOURCE, i, sources.get(i));
            int tables = 0;
            for (ConnectionTestRunner.Batch batch :
                    ConnectionTestRunner.splitBatches(sources.get(i))) {
                tables += batch.tables.size();
            }
            entry.put("status", "pending");
            entry.put("tableTotal", tables);
            entry.put("tableChecked", 0);
            plan.add(entry);
        }
        for (int i = 0; i < transforms.size(); i++) {
            Map<String, Object> entry = nodeInfo(NodeKind.TRANSFORM, i, transforms.get(i));
            entry.put("status", "pending");
            plan.add(entry);
        }
        for (int i = 0; i < sinks.size(); i++) {
            Map<String, Object> entry = nodeInfo(NodeKind.SINK, i, sinks.get(i));
            entry.put("status", "pending");
            plan.add(entry);
        }
        return plan;
    }

    private void emitNodeFinished(
            ProgressListener listener,
            NodeKind kind,
            int index,
            Config config,
            List<CatalogTable> catalogTables,
            long startedNanos) {
        Map<String, Object> entry = nodeInfo(kind, index, config);
        entry.put("status", "success");
        if (kind == NodeKind.SOURCE) {
            entry.put("tableTotal", catalogTables.size());
            entry.put("tableChecked", catalogTables.size());
        }
        entry.put("durationMs", TimeUnit.NANOSECONDS.toMillis(System.nanoTime() - startedNanos));
        listener.onNodeFinished(entry);
    }

    URLClassLoader createSeatunnelHomeClassLoader(ClassLoader parent) {
        try {
            return PluginClassLoaderUtils.createClassLoaderFromSeatunnelHome(parent);
        } catch (java.io.IOException e) {
            throw new ProxyException(
                    500, "Failed to build SEATUNNEL_HOME plugin classloader: " + e.getMessage(), e);
        }
    }

    List<CatalogTable> resolveSourceCatalogTables(
            ReadonlyConfig readonlyConfig, ClassLoader classLoader) {
        return resolveSourceCatalog(readonlyConfig, classLoader).output;
    }

    private SourceCatalog resolveSourceCatalog(
            ReadonlyConfig readonlyConfig, ClassLoader classLoader) {
        String factoryId = readonlyConfig.get(PLUGIN_NAME);
        Function<PluginIdentifier, SeaTunnelSource> fallbackCreateSource =
                pluginIdentifier ->
                        new SeaTunnelSourcePluginDiscovery().createPluginInstance(pluginIdentifier);
        Tuple2<SeaTunnelSource<Object, SourceSplit, Serializable>, List<CatalogTable>> tuple =
                createAndPrepareSourceCompat(
                        readonlyConfig, classLoader, factoryId, fallbackCreateSource);
        return SourceCatalog.from(tuple._1(), tuple._2());
    }

    @SuppressWarnings("unchecked")
    private static Tuple2<SeaTunnelSource<Object, SourceSplit, Serializable>, List<CatalogTable>>
            createAndPrepareSourceCompat(
                    ReadonlyConfig readonlyConfig,
                    ClassLoader classLoader,
                    String factoryId,
                    Function<PluginIdentifier, SeaTunnelSource> fallbackCreateSource) {
        for (java.lang.reflect.Method method : FactoryUtil.class.getMethods()) {
            if ("createAndPrepareSource".equals(method.getName())) {
                Class<?>[] params = method.getParameterTypes();
                if (params.length == 5
                        && params[0].equals(ReadonlyConfig.class)
                        && params[1].equals(ClassLoader.class)
                        && params[2].equals(String.class)
                        && params[3].equals(Function.class)) {
                    try {
                        return (Tuple2<
                                        SeaTunnelSource<Object, SourceSplit, Serializable>,
                                        List<CatalogTable>>)
                                method.invoke(
                                        null,
                                        readonlyConfig,
                                        classLoader,
                                        factoryId,
                                        fallbackCreateSource,
                                        null);
                    } catch (java.lang.reflect.InvocationTargetException e) {
                        throw unwrapInvocationException("2.3.x", e);
                    } catch (Exception e) {
                        throw new ProxyException(
                                500,
                                "Failed to invoke FactoryUtil.createAndPrepareSource (2.3.x): "
                                        + e.getMessage(),
                                e);
                    }
                } else if (params.length == 6
                        && params[0].equals(ReadonlyConfig.class)
                        && params[1].equals(ClassLoader.class)
                        && params[2].equals(String.class)
                        && params[3].equals(Function.class)) {
                    try {
                        return (Tuple2<
                                        SeaTunnelSource<Object, SourceSplit, Serializable>,
                                        List<CatalogTable>>)
                                method.invoke(
                                        null,
                                        readonlyConfig,
                                        classLoader,
                                        factoryId,
                                        fallbackCreateSource,
                                        null,
                                        null);
                    } catch (java.lang.reflect.InvocationTargetException e) {
                        throw unwrapInvocationException("3.0.x", e);
                    } catch (Exception e) {
                        throw new ProxyException(
                                500,
                                "Failed to invoke FactoryUtil.createAndPrepareSource (3.0.x): "
                                        + e.getMessage(),
                                e);
                    }
                }
            }
        }
        throw new ProxyException(
                500, "Compatible FactoryUtil.createAndPrepareSource method not found");
    }

    private static RuntimeException unwrapInvocationException(
            String versionTag, java.lang.reflect.InvocationTargetException e) {
        Throwable target = e.getCause();
        if (target instanceof RuntimeException) {
            return (RuntimeException) target;
        }
        if (target instanceof Error) {
            throw (Error) target;
        }
        String message = target != null ? target.getMessage() : e.getMessage();
        return new ProxyException(
                500,
                "Failed to invoke FactoryUtil.createAndPrepareSource ("
                        + versionTag
                        + "): "
                        + message,
                target != null ? target : e);
    }

    List<CatalogTable> resolveTransformCatalogTables(
            ReadonlyConfig readonlyConfig,
            List<CatalogTable> inputCatalogTables,
            ClassLoader classLoader) {
        SeaTunnelTransform<?> transform =
                FactoryUtil.createAndPrepareMultiTableTransform(
                        inputCatalogTables,
                        readonlyConfig,
                        classLoader,
                        readonlyConfig.get(PLUGIN_NAME));
        List<CatalogTable> producedCatalogTables = transform.getProducedCatalogTables();
        if (producedCatalogTables != null && !producedCatalogTables.isEmpty()) {
            return producedCatalogTables;
        }
        Optional<CatalogTable> singleCatalogTable =
                Optional.ofNullable(transform.getProducedCatalogTable());
        return singleCatalogTable.map(Collections::singletonList).orElse(Collections.emptyList());
    }

    private OfficialNodeDisplayInfo resolveSinkDisplayInfo(
            ReadonlyConfig readonlyConfig,
            List<CatalogTable> inputCatalogTables,
            ClassLoader classLoader,
            Map<String, Object> nodeInfo,
            ProgressListener listener,
            int parallelism) {
        if (inputCatalogTables.isEmpty()) {
            return OfficialNodeDisplayInfo.empty();
        }
        String factoryId = readonlyConfig.get(PLUGIN_NAME);
        Function<PluginIdentifier, SeaTunnelSink> fallbackCreateSink =
                pluginIdentifier ->
                        new SeaTunnelSinkPluginDiscovery().createPluginInstance(pluginIdentifier);
        ProgressListener effectiveListener = listener != null ? listener : ProgressListener.NOOP;
        int tableTotal = inputCatalogTables.size();
        int[] checked = {0};
        List<CatalogTable> resolvedTables =
                CatalogTableBatchResolver.mapOrdered(
                        inputCatalogTables,
                        classLoader,
                        effectiveListener,
                        catalogTable -> {
                            SeaTunnelSink<?, ?, ?, ?> sink =
                                    FactoryUtil.createAndPrepareSink(
                                            catalogTable,
                                            readonlyConfig,
                                            classLoader,
                                            factoryId,
                                            fallbackCreateSink,
                                            null);
                            return sink.getWriteCatalogTable().orElse(null);
                        },
                        (index, catalogTable) -> {
                            checked[0]++;
                            Map<String, Object> progress = new LinkedHashMap<>(nodeInfo);
                            progress.put("status", "running");
                            progress.put("tableTotal", tableTotal);
                            progress.put("tableChecked", checked[0]);
                            effectiveListener.onProgress(progress);
                        },
                        parallelism);
        List<CatalogTable> sinkTables = new ArrayList<>();
        for (CatalogTable catalogTable : resolvedTables) {
            if (catalogTable != null) {
                sinkTables.add(catalogTable);
            }
        }
        return toDisplayInfo(sinkTables);
    }

    List<CatalogTable> collectInputCatalogTables(
            ReadonlyConfig readonlyConfig, Map<String, List<CatalogTable>> datasetCatalogTables) {
        List<CatalogTable> inputCatalogTables = new ArrayList<>();
        for (String inputDataset : getInputDatasets(readonlyConfig)) {
            List<CatalogTable> catalogTables = datasetCatalogTables.get(inputDataset);
            if (catalogTables != null) {
                inputCatalogTables.addAll(catalogTables);
            }
        }
        return inputCatalogTables;
    }

    private OfficialNodeDisplayInfo toDisplayInfo(List<CatalogTable> catalogTables) {
        if (catalogTables == null || catalogTables.isEmpty()) {
            return OfficialNodeDisplayInfo.empty();
        }
        Set<String> tablePaths = new LinkedHashSet<>();
        Map<String, List<String>> columns = new LinkedHashMap<>();
        Map<String, Map<String, Object>> schemas = new LinkedHashMap<>();
        for (CatalogTable catalogTable : catalogTables) {
            if (catalogTable == null || catalogTable.getTablePath() == null) {
                continue;
            }
            String fullName = catalogTable.getTablePath().getFullName();
            if (StringUtils.isBlank(fullName)) {
                continue;
            }
            tablePaths.add(fullName);
            columns.put(fullName, extractColumnNames(catalogTable));
            schemas.put(fullName, serializeCatalogTable(catalogTable));
        }
        return new OfficialNodeDisplayInfo(new ArrayList<>(tablePaths), columns, schemas);
    }

    private List<String> getNodeDisplayPaths(
            Map<String, OfficialNodeDisplayInfo> officialPaths,
            String nodeId,
            List<String> fallbackPaths) {
        OfficialNodeDisplayInfo info = officialPaths.get(nodeId);
        if (info != null && !info.getTablePaths().isEmpty()) {
            return info.getTablePaths();
        }
        Set<String> fallback = new LinkedHashSet<>();
        for (String path : fallbackPaths) {
            if (StringUtils.isNotBlank(path)) {
                fallback.add(path);
            }
        }
        return new ArrayList<>(fallback);
    }

    private Map<String, List<String>> getNodeDisplayColumns(
            Map<String, OfficialNodeDisplayInfo> officialPaths, String nodeId) {
        OfficialNodeDisplayInfo info = officialPaths.get(nodeId);
        if (info == null) {
            return Collections.emptyMap();
        }
        return info.getTableColumns();
    }

    private Map<String, Map<String, Object>> getNodeDisplaySchemas(
            Map<String, OfficialNodeDisplayInfo> officialPaths, String nodeId) {
        OfficialNodeDisplayInfo info = officialPaths.get(nodeId);
        if (info == null) {
            return Collections.emptyMap();
        }
        return info.getTableSchemas();
    }

    private List<String> extractColumnNames(CatalogTable catalogTable) {
        if (catalogTable == null || catalogTable.getTableSchema() == null) {
            return Collections.emptyList();
        }
        List<Column> columns = catalogTable.getTableSchema().getColumns();
        if (columns == null || columns.isEmpty()) {
            return Collections.emptyList();
        }
        List<String> names = new ArrayList<>();
        for (Column column : columns) {
            if (column != null && StringUtils.isNotBlank(column.getName())) {
                names.add(column.getName());
            }
        }
        return names;
    }

    private Map<String, Object> serializeCatalogTable(CatalogTable catalogTable) {
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("tablePath", catalogTable.getTablePath().getFullName());
        result.put("catalogName", catalogTable.getCatalogName());
        result.put("comment", catalogTable.getComment());
        result.put("partitionKeys", catalogTable.getPartitionKeys());
        result.put("schema", serializeSchema(catalogTable.getTableSchema()));
        return result;
    }

    private Map<String, Object> serializeSchema(TableSchema tableSchema) {
        Map<String, Object> result = new LinkedHashMap<>();
        if (tableSchema == null) {
            result.put("columns", Collections.emptyList());
            result.put("primaryKey", null);
            result.put("constraintKeys", Collections.emptyList());
            return result;
        }
        List<Map<String, Object>> columns = new ArrayList<>();
        if (tableSchema.getColumns() != null) {
            for (Column column : tableSchema.getColumns()) {
                Map<String, Object> columnInfo = new LinkedHashMap<>();
                columnInfo.put("name", column.getName());
                columnInfo.put(
                        "dataType",
                        column.getDataType() == null ? null : column.getDataType().toString());
                columnInfo.put("columnLength", column.getColumnLength());
                columnInfo.put("scale", column.getScale());
                columnInfo.put("nullable", column.isNullable());
                columnInfo.put("defaultValue", column.getDefaultValue());
                columnInfo.put("comment", column.getComment());
                columnInfo.put("sourceType", column.getSourceType());
                columnInfo.put("sinkType", column.getSinkType());
                columnInfo.put("options", column.getOptions());
                columns.add(columnInfo);
            }
        }
        result.put("columns", columns);

        PrimaryKey primaryKey = tableSchema.getPrimaryKey();
        if (primaryKey == null) {
            result.put("primaryKey", null);
        } else {
            Map<String, Object> primaryKeyInfo = new LinkedHashMap<>();
            primaryKeyInfo.put("name", primaryKey.getPrimaryKey());
            primaryKeyInfo.put("columnNames", primaryKey.getColumnNames());
            primaryKeyInfo.put("enableAutoId", primaryKey.getEnableAutoId());
            result.put("primaryKey", primaryKeyInfo);
        }

        List<Map<String, Object>> constraints = new ArrayList<>();
        if (tableSchema.getConstraintKeys() != null) {
            for (ConstraintKey constraintKey : tableSchema.getConstraintKeys()) {
                Map<String, Object> constraintInfo = new LinkedHashMap<>();
                constraintInfo.put("constraintType", constraintKey.getConstraintType().name());
                constraintInfo.put("constraintName", constraintKey.getConstraintName());
                List<Map<String, Object>> columnsInfo = new ArrayList<>();
                if (constraintKey.getColumnNames() != null) {
                    for (ConstraintKey.ConstraintKeyColumn column :
                            constraintKey.getColumnNames()) {
                        Map<String, Object> columnInfo = new LinkedHashMap<>();
                        columnInfo.put("columnName", column.getColumnName());
                        columnInfo.put(
                                "sortType",
                                column.getSortType() == null ? null : column.getSortType().name());
                        columnsInfo.add(columnInfo);
                    }
                }
                constraintInfo.put("columns", columnsInfo);
                constraints.add(constraintInfo);
            }
        }
        result.put("constraintKeys", constraints);
        return result;
    }

    private List<String> buildTransformFallback(String output, List<String> inputs) {
        if (StringUtils.isNotBlank(output)) {
            return Collections.singletonList(output);
        }
        return inputs;
    }

    static String summarizeException(Throwable throwable) {
        if (throwable == null) {
            return "unknown error";
        }
        StringBuilder builder = new StringBuilder();
        Throwable current = throwable;
        int depth = 0;
        while (current != null && depth < 4) {
            String message =
                    StringUtils.defaultIfBlank(
                            current.getMessage(), current.getClass().getSimpleName());
            if (builder.length() > 0) {
                builder.append(" | caused by: ");
            }
            builder.append(current.getClass().getSimpleName()).append(": ").append(message);
            current = current.getCause();
            depth += 1;
        }
        return builder.toString();
    }

    static String buildOfficialResolutionError(
            String nodeKind, int index, String pluginName, Throwable throwable) {
        String normalizedPluginName = StringUtils.defaultIfBlank(pluginName, "Unknown");
        if (isPluginNotFound(throwable, normalizedPluginName)) {
            return String.format(
                    "%s[%d]-%s 连接器未安装，请先给当前集群安装 %s 连接器后再预览配置。(official tablePath resolution failed)",
                    nodeKind, index, normalizedPluginName, normalizedPluginName);
        }
        return String.format(
                "%s[%d]-%s official tablePath resolution failed: %s",
                nodeKind, index, normalizedPluginName, summarizeException(throwable));
    }

    private static boolean isPluginNotFound(Throwable throwable, String pluginName) {
        String expectedPlugin = StringUtils.trimToEmpty(pluginName).toLowerCase();
        Throwable current = throwable;
        int depth = 0;
        while (current != null && depth < 8) {
            String message = StringUtils.defaultString(current.getMessage()).toLowerCase();
            if (message.contains("could not find any factories that implement")
                    || message.contains("no factory found for identifier")
                    || (message.contains("pluginidentifier") && message.contains("not found"))
                    || (message.contains("not found")
                            && (message.contains("factory") || message.contains("plugin")))) {
                return true;
            }
            current = current.getCause();
            depth += 1;
        }
        return false;
    }

    private static final class OfficialNodeDisplayInfo {
        private Map<String, Object> sourceMetadata;
        private final List<String> tablePaths;
        private final Map<String, List<String>> tableColumns;
        private final Map<String, Map<String, Object>> tableSchemas;

        private OfficialNodeDisplayInfo(
                List<String> tablePaths,
                Map<String, List<String>> tableColumns,
                Map<String, Map<String, Object>> tableSchemas) {
            this.tablePaths = tablePaths == null ? Collections.emptyList() : tablePaths;
            this.tableColumns = tableColumns == null ? Collections.emptyMap() : tableColumns;
            this.tableSchemas = tableSchemas == null ? Collections.emptyMap() : tableSchemas;
        }

        static OfficialNodeDisplayInfo empty() {
            return new OfficialNodeDisplayInfo(
                    Collections.emptyList(), Collections.emptyMap(), Collections.emptyMap());
        }

        List<String> getTablePaths() {
            return tablePaths;
        }

        Map<String, List<String>> getTableColumns() {
            return tableColumns;
        }

        Map<String, Map<String, Object>> getTableSchemas() {
            return tableSchemas;
        }
    }
}
