# Java 进程诊断命令扩展与 stxcli 排障能力增强

## Goal

面向 Apache SeaTunnel 生产排障场景，补齐 STX 诊断中心在 Java 进程实时诊断上的能力缺口（线程 CPU 热点、连续 GC 采样、JVM 运行参数、类直方图、句柄/连接统计、堆外内存），并同步升级 `stxcli` 在连续调用体验、日志精准检索（主机与 K8s）、不依赖 Prometheus 的实时 GC 查看以及一键集群排障快照方面的能力，使运维人员与 AI Agent 无需登机或频繁切回 `kubectl`，即可通过 `stxcli` 高效闭环定位绝大多数线上问题。

## Confirmed Facts

- 诊断中心当前仅登记两项 JVM 诊断资源：`thread_dump`（R1，`jcmd Thread.print -l` 回退 `jstack -l`）和 `jvm_dump`（R3 管理员专属，`jcmd GC.heap_dump` 回退 `jmap -dump:live`），定义位于 `internal/apps/diagnostics/resource.go` 与 `agent/internal/diagnostics/java_diagnostics.go`。
- `agent/internal/collector/collector.go` 已在周期指标采集中复用 `javaenv.ToolForPID(pid, "jstat")` 执行 `jstat -gc` 与 `jstat -class`，但仅用于聚合上报，未暴露为按需连续采样的诊断资源。
- `.trellis/tasks/archive/2026-09/09-13-stx-cli-agent-entry/research-jvm-diagnostics.md` 已完成 `jcmd` 影响分级调研，明确了 `class_histogram` 影响等级、同 JVM 互斥占用、1 MiB 脱敏正文/256 KiB 预览阈值以及审计与产物保留规则。
- `agent/cmd/main.go` 的 `handleCollectLogsCommand` 当前对 `tail`/`head` 先截断行数再用 `strings.Contains` 逐行匹配，会丢弃 Java 异常堆栈与上下文行；`mode=all` 在 500 KiB 处硬截断；Agent 已支持 `start_time`/`end_time` 窗口过滤，但 `internal/apps/cluster/handler.go` 与 `cluster.node.logs` CLI 尚未透传。
- `internal/operation/k8s.go` 中的 `cluster.k8s-pod-logs` 仅支持 `tail_lines` 与 `mode`，缺少 `previous`、`since` 与 `filter`；`cluster.k8s-pods` 仅返回 Pod 状态投影，缺少 Kubernetes Events 查询。
- `stxcli` 当前查看 GC/JVM 指标唯一入口为 `stx dashboard home cluster-detail --group gc|jvm`，强依赖 Prometheus 且返回面向图表的原始时序数组；`stx diagnostics resource run` 默认仅异步返回 `execution_id`，连续调用排障链路较长。

## Decisions

1. **分期交付策略**：按运维排障收益分为三期推进——**Phase 1（P0 核心闭环）** 落地高频轻量 JVM 诊断（`thread_cpu`、`gc_stat`、`vm_info`）、`stxcli` 连续调用同步直出、日志精准检索升级与一键集群排障快照；**Phase 2（P1 深化定位）** 补齐 `class_histogram`、`fd_socket`、K8s Events 与引擎运行态直查；**Phase 3（P2 疑难专项）** 补齐连续多次 `thread_dump` 与 `native_memory`。
2. **线程 CPU 采样优先基于 `/proc` 而非裸调 `top -Hp`**：Linux 主机与容器镜像中 `procps` 与 `busybox` 的 `top` 参数和输出格式差异大，且精简镜像常无 `top`。Agent 侧直接读取 `/proc/<pid>/task/*/stat` 与 `comm` 做 2~3 秒窗口 delta 采样，输出 Top N 线程 CPU% 与十六进制 `nid`，零外部命令依赖；在非 Linux 或容器受限场景提供清晰降级提示。
3. **GC 采样优先使用 `jstat -gccause`**：相比 `jstat -gcutil`，`-gccause` 额外输出 `LGCC`/`GCC`（上次与当前 GC 触发原因，如 `Allocation Failure`、`Metadata GC Threshold`、`System.gc()`），信息密度更高且同样接近零 STW。
4. **严格的风险分级与互斥边界**：
   - 只读轻量诊断（`thread_cpu`、`gc_stat`、`vm_info`、`fd_socket`、`native_memory`）定为 **R0**，不占用重型 JVM 诊断互斥锁，CLI 调用免 `--confirm`；
   - `thread_dump` 维持 **R1**；
   - `class_histogram` 定为 **R2**（可选 `-all` 避免强制 Full GC，受同 JVM 互斥与可取消规则约束）；
   - `jvm_dump` 维持 **R3**（管理员专属、单 JVM 10 分钟冷却、开始后不可取消）。
5. **双底座统一契约**：主机 Agent 与 K8s 无 Agent（`pods/exec`）复用同一套 `DiagnosticResourceCode` 与返回结构；K8s 容器缺失 `pods/exec` RBAC 或精简 JRE 镜像缺失 `jcmd`/`jstat` 时，直接返回稳定受限原因码与清晰提示（如建议改用含完整 JDK 的镜像），不做语义混淆的回退拼凑，不崩溃。
6. **Web UI 同步接入**：Phase 1 同步在 Web 诊断中心开放 `thread_cpu`、`gc_stat`、`vm_info` 三项新诊断资源的触发与结果展示，遵循既有诊断中心交互与 i18n 规范。
7. **Triage 命令归属**：一键集群排障快照主命令放在 `stx diagnostics triage <id>`，同时在 `stx cluster triage <id>` 保留别名/快捷入口。

## Requirements

### Phase 1（P0）：高频实时诊断与 `stxcli` 排障闭环

#### R1 新增轻量实时 JVM 诊断资源
- **`thread_cpu`（R0）**：
  - 对目标 SeaTunnel JVM 进行短窗口采样（默认 `duration=2s`、`top=20`，硬上限 `duration<=10s`、`top<=100`），输出按 CPU% 降序排列的线程列表，包含 `tid`（十进制）、`nid`（十六进制 `0x...`）、线程名、窗口内 CPU% 与累计 CPU 时间。
  - 支持同窗口联动参数 `with_thread_dump=true`（触发时按 R1 风险处理）：在 CPU 采样窗口结束瞬间立即采集一次 `Thread.print -l`，自动按 `nid` 匹配 Top N 热点线程的调用栈并高亮输出，避免人工先后敲两条命令错过瞬时毛刺。
- **`gc_stat`（R0）**：
  - 执行 `jstat -gccause <pid> <interval_ms> <count>`（默认 `interval_ms=1000`、`count=5`，硬上限 `interval_ms>=500`、`count<=30` 且总时长 `<=60s`）。
  - 同时返回原始表格文本与结构化摘要（各代当前利用率、窗口内 YGC/FGC 次数与耗时增量、最近一次 GC 原因）。
- **`vm_info`（R0）**：
  - 一次调用合并采集 `jcmd <pid> VM.flags`、`VM.uptime`、`VM.command_line`（及脱敏后的关键 `VM.system_properties`），用于秒级核对线上实际生效的堆配置、GC 算法、JVM 启动参数与 JDK 版本。
- **Web 诊断中心同步接入**：
  - Phase 1 在 Web 诊断中心的资源选择、任务触发与结果详情视图中同步支持 `thread_cpu`、`gc_stat`、`vm_info` 三项新资源（含 R0 风险标识与对应结果展示）。

#### R2 `stxcli` 连续调用与终端直出优化
- `stx diagnostics resource run <code>` 增加 `--wait` 与 `--timeout` 参数：开启 `--wait` 时阻塞等待执行完成，并将文本类诊断结果直接输出到终端（支持 `--output raw|table|json`），免去再手工执行 `stx execution wait` 与下载文件的二次跳转。
- R0 只读诊断资源执行免 `--confirm`，保持与普通只读查询一致的顺滑度；R1/R2/R3 继续保留原有风险提示与确认护栏。
- 支持连续排障预设套餐或组合调用（例如 `stx diagnostics triage run --preset cpu_spike|gc_pressure --cluster-id <id> --node-id <nid>`），按确定顺序在单条命令内串联相关 R0/R1 资源并汇总输出。

#### R3 日志精准检索升级（主机 + K8s）
- **主机节点日志（`cluster node logs`）**：
  - 透传 Agent 已有的 `start_time` 与 `end_time`（RFC3339）时间窗口参数。
  - 调整过滤执行顺序：当传入 `filter` 或 `level` 时，改为在文件（或时间窗口）内**先过滤再取末尾 N 条匹配记录**，解决历史报错被默认 `tail 100` 截断的问题；设置合理的扫描字节上限与截断提示，防止超大日志文件拖慢 Agent。
  - 增强过滤语义：支持日志级别过滤（`level=ERROR|WARN`）、正则表达式（`regex=true`）以及上下文行数（`context=N`，上限 `<=20`），确保 Java 异常的 `Caused by` 与堆栈帧完整保留。
  - 支持跨节点检索（如 `--all-nodes` 并发汇总集群各节点命中结果并标注节点名/角色）以及按文件名查看日志目录下的同级文件（如 `gc.log`，限制在节点日志目录内防路径穿越）。
- **K8s Pod 日志（`cluster k8s-pod-logs`）**：
  - 补齐 `--previous`（拉取上一个已退出/OOMKilled 容器日志）、`--since`（如 `10m`/`1h`）与 `--filter`（含 `--context` 上下文行）。

#### R4 一键集群排障快照（Cluster Triage）
- 新增只读聚合接口与 CLI 命令（主命令 `stx diagnostics triage <id>`，并在 `stx cluster triage <id>` 保留快捷入口/别名）：单条命令返回面向排障的紧凑总览，包含：
  - 集群基本状态与节点/Pod 存活清单（标注离线、重启次数、状态异常节点）；
  - 当前 `firing` 告警摘要；
  - 近期进程退出/自动拉起事件摘要（默认最近 1 小时）；
  - Top N 活跃错误组（来自诊断中心错误聚合）；
  - 运行中与近期失败作业计数及代表作业 ID；
  - 主机与 JVM 关键水位摘要（有 Prometheus 时附带近期峰值，无 Prometheus 时优雅降级展示最新存活与提示，不报错）。
- 提供适合终端直接扫读的表格/分段摘要输出，同时完整支持 `--output json` 供脚本与 AI Agent 消费。

---

### Phase 2（P1）：内存泄漏中间层、句柄诊断与 K8s/引擎现场视图

#### R5 类直方图与句柄/连接诊断资源
- **`class_histogram`（R2）**：
  - 执行 `jcmd <pid> GC.class_histogram`（支持 `all=true` 传入 `-all` 避免触发 Full GC），默认截取 Top 100 类对象汇总返回，完整正文遵循 1 MiB 脱敏与 Agent 产物落盘规则。
  - 遵循 `research-jvm-diagnostics.md` 已确认规则：与 `thread_dump`/`jvm_dump` 共享同 JVM 互斥锁，支持运行中真实取消与临时文件清理。
- **`fd_socket`（R0）**：
  - 采集目标 SeaTunnel 进程的 `/proc/<pid>/fd` 总数与分类统计（socket/pipe/regular file/anon_inode）、`/proc/<pid>/limits` 的 `Max open files` 与当前占用率，以及进程维度的 TCP Socket 状态分布（`ESTABLISHED`、`CLOSE_WAIT`、`TIME_WAIT`、`SYN_SENT` 等，按远端地址 Top N 汇总），快速定位句柄耗尽与连接泄漏。

#### R6 K8s Events 与引擎运行时现场状态直查
- **K8s Events 查询（`stx cluster k8s-events <id>`）**：
  - 拉取集群所属 Namespace 下与该 SeaTunnel 集群/Pod/Workload 相关的近期 Kubernetes Events（支持 `--pod <name>`、`--type Warning|Normal`、`--limit`），直出 `OOMKilled`、`FailedScheduling`、`ImagePullBackOff`、`Unhealthy` 等关键事件。
- **引擎运行态直查（`stx cluster runtime-status <id>`）**：
  - 查询 SeaTunnel 引擎实时运行态（通过既有 `stx-java-proxy` / 引擎 REST 能力），输出 Hazelcast 在线成员列表并与 STX 登记节点比对标注漂移、集群 Slot 总量/已用/剩余、各节点活跃作业分布。

---

### Phase 3（P2）：疑难排障专项增强

#### R7 连续线程栈与堆外内存诊断
- **`thread_dump` 连续采样增强**：支持 `samples`（默认 1，上限 5）与 `interval_seconds`（默认 3，范围 1~10），连续采集多次线程栈并在摘要中标记跨采样持续处于 `BLOCKED`/`WAITING`/`RUNNABLE` 同栈帧的疑似卡死线程。
- **`native_memory`（R0）**：优先执行 `jcmd <pid> VM.native_memory summary`，当目标 JVM 未启用 `-XX:NativeMemoryTracking` 时自动回退采集 `/proc/<pid>/status` 与 `/proc/<pid>/smaps_rollup`（输出 `VmRSS`、`RssAnon`、`RssFile`、`Threads` 与容器 cgroup 内存限额使用率），辅助排查容器 `OOMKilled` 但 Java Heap 偏低的堆外内存问题。

---

### R8 通用安全、脱敏、审计与 CLI 契约约束
- 所有新增 Agent/K8s 命令均采用固定工具名与参数白名单构造，严禁拼接任意用户输入进入 shell；所有文件路径严格校验在目标节点日志/诊断目录边界内。
- 文本诊断结果统一先脱敏再按 UTF-8 字节数分流：≤ 1 MiB 返回完整正文；> 1 MiB 完整落盘 Agent 产物并返回 ≤ 256 KiB 预览与受控产物下载命令。
- 审计日志仅记录操作者、集群/节点/PID、命令模板、工具名、耗时、状态、大小与校验值，不持久化敏感正文。
- 所有新增后端接口必须同步登记 `internal/operation` `OperationSpec` 与 `stxcli` 命令，遵循仓库单语 i18n（`locale.Pick`）与现有错误码契约。

## Acceptance Criteria

- [ ] **AC-1（Phase 1 JVM 诊断与 Web 接入）**：主机节点与 K8s 常驻 Pod 均可通过 API、`stxcli` 与 Web 诊断中心触发并查看 `thread_cpu`（含 `with_thread_dump` 联动）、`gc_stat`（连续采样 `jstat -gccause`）和 `vm_info`；R0 资源免 `--confirm`，参数超限时被服务端与 Agent 双重拦截；K8s 精简 JRE 镜像缺失 `jcmd`/`jstat` 时返回稳定受限原因码与提示。
- [ ] **AC-2（Phase 1 CLI 连续体验）**：`stx diagnostics resource run <r0_code> --cluster-id <id> --node-id <nid> --wait` 单条命令即可同步返回完整结果并支持 `--output raw|json`；预设组合命令可一次串行完成多项轻量排查。
- [ ] **AC-3（Phase 1 日志检索）**：`stx cluster node logs` 支持 `--start-time`/`--end-time`、`--level`、`--filter` + `--context`（保留完整异常堆栈且不被默认 `tail 100` 提前截断）、跨节点并发检索与指定同目录日志文件（如 `gc.log`）；`stx cluster k8s-pod-logs` 支持 `--previous`、`--since`、`--filter`。
- [ ] **AC-4（Phase 1 一键排障快照）**：`stx diagnostics triage <id>`（及快捷入口 `stx cluster triage <id>`）在单次调用内返回节点/Pod 存活、活跃告警、近期重启事件、Top 错误组、作业摘要与资源水位；无 Prometheus 时不报错并清晰标示降级。
- [ ] **AC-5（Phase 2 深化能力）**：`class_histogram`（R2，含互斥与取消）、`fd_socket`（R0）、`stx cluster k8s-events`、`stx cluster runtime-status` 在主机与 K8s 对应场景下通过单测与集成验证。
- [ ] **AC-6（Phase 3 专项能力）**：`thread_dump` 连续采样与 `native_memory`（含未开启 NMT 时的 `/proc` 降级）通过验证。
- [ ] **AC-7（契约与质量门禁）**：所有新增接口完成 `OperationSpec` 注册与 CLI 对齐，`go test ./...`、`cd agent && go test ./...` 及仓库合规检查全部通过。

## Out of Scope

- 引入 `async-profiler`、Java Agent 字节码插桩或 JFR 持续火焰图采集（留作后续独立性能剖析议题）。
- 开放任意自定义 shell 命令远程执行入口。
- 强依赖外部集中日志系统（如 ELK/Loki）实现日志检索。
- 修改 Apache SeaTunnel 引擎本体源码。

## Open Questions

- 无阻塞问题（Web UI Phase 1 同步范围、Triage 命令归属与 K8s 精简 JRE 镜像策略均已确认并写入 Decisions）。
