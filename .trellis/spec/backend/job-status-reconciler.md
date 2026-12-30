# 作业状态读路径与集群对账器

> 适用于 `internal/apps/sync` 中 SeaTunnel 作业实例的观察面与后台对账。

## 原则

- **读路径**：`GET /api/v1/sync/jobs`、`GET /api/v1/sync/jobs/:id` 默认只读 `sync_job_instances`，禁止同步调用 SeaTunnel `/job-info`。
- **刷路径**：`StartJobReconciler` 按 `cluster_id` 分组，**各集群在后台并行对账**（见下文"集群并行对账、止损与退避"），调用 `ListRunningJobs` / `ListFinishedJobs`，仅在状态变迁或必要时调用 `/job-info`。
- **手动刷新**：`GET /api/v1/sync/jobs/:id?fresh=1` 仍可对单条作业调用 `RefreshJobByID`（同步 `/job-info`），供运维或调试；CLI `--wait` 仍只轮询默认读路径。
- **失败语义**：问引擎失败只更新 `sync_state` / `sync_fail_count`，不得因一次 `/job-info` 失败把取消中作业写成 `canceled`。

## 观察字段

| 字段 | 含义 |
| --- | --- |
| `last_synced_at` | 最近一次成功对齐引擎的时间 |
| `sync_state` | `ok` / `degraded` / `stale` / `unknown` |
| `sync_fail_count` | 连续失败次数 |
| `sync_lag_ms` | API 派生：`now - last_synced_at` |

## 配置

`config.yaml` → `sync.job_reconciler_interval_seconds`：默认 10；设为 `-1` 关闭对账器。

`config.yaml` → `sync.job_reconciler_event_mode_interval_seconds`：事件模式下完整对账的最长间隔。**默认 0，表示关闭自适应**；配置正数（例如 60）才开启。

`config.yaml` → `sync.job_reconciler_cluster_concurrency`（默认 4）、`sync.job_reconciler_max_backoff_seconds`（默认 120）、`sync.engine_request_timeout_seconds`（默认 15，读写请求共用，实时指标接口固定 3 秒）：0 或不填都取默认值。见下文"集群并行对账、止损与退避"。

`config.yaml` → `sync.submit_timeout_seconds` / `sync.stop_timeout_seconds`：提交确认、停止确认的截止时长，默认都是 300 秒（0 或不填也是 300）。任务可以在 `definition.submit_timeout_minutes` / `definition.stop_timeout_minutes` 里覆盖（1~120 的整数分钟，跟随任务版本，重新发布后生效）。见下文"写操作结果未知"。

## 写操作结果未知（提交 / 停止）

> 提交过期会触发作业告警 A2（不重复报 B1），停止越过截止时间会触发 C1，见[同步作业告警](./sync-alerts.md)。

### 1. 适用范围 / 触发条件

- SeaTunnel 很忙时，`submit-job`、`stop-job` 可能超过 HTTP 超时（`engine_request_timeout_seconds`，默认 15 秒）；超时后引擎通常仍在处理。把它当普通失败会留下 STX 不知道的作业，重试还会换新 jobId，同一份数据被两个作业同时写。
- 凡是改动 `engine_client.go` 的写请求、`submitTaskInstanceWithPayload`、`CancelJob`、`applyEngineJobInfoUpdate` 或对账孤儿分支时，必须遵守本节。

### 2. 签名

```go
var ErrEngineCallOutcomeUnknown = errors.New("sync: engine call outcome unknown")
type EngineCallUnknownError struct{ Cause error; APIMode, BaseURL, EngineURL string } // errors.Is(err, ErrEngineCallOutcomeUnknown)
func engineTransportErrorIsAmbiguous(err error) bool                                    // engine_call_outcome.go
func (s *Service) recordUnknownSubmitOutcome(ctx, task, instance, endpoint, unknownErr) (*JobInstance, error) // submit_outcome.go
func (s *Service) guardSubmitOutcomePending(ctx context.Context, taskID uint) error    // 返回 ErrSubmitOutcomePending（409）
func (r *Repository) ListPendingJobInstancesByTaskID(ctx context.Context, taskID uint, limit int) ([]*JobInstance, error)
func effectiveSubmitTimeout(task *Task) time.Duration / effectiveStopTimeout(task *Task) time.Duration
```

### 3. 契约

- **错误分类**：
  - 结果未知：已建立连接后的超时、`context` 到期或取消、EOF、连接重置、broken pipe、HTTP 504、读响应体出错。
  - 确定失败：拨号阶段失败（连接被拒、DNS、拨号超时）、TLS 错误、504 以外的非 2xx、其他拿不准的错误。
  - `NewSeaTunnelEngineClient` 克隆默认 Transport 并配置独立 TCP `DialContext` 超时（`min(5s, timeout/2)`），保证访问不可达/黑洞 IP 时先触发 `*net.OpError{Op:"dial"}`（确定未送达）而非外层 `http.Client.Timeout` 被误判成结果未知。
  - 结果未知时**不回退 REST v1 再提交一次**；确定失败保持原有 v1 回退。2xx 但正文不是 JSON 按成功处理，jobId 用请求里的。
- **单作业端点解析**（`resolveJobEngineEndpoint` / `backfillTerminalJobFinalMetrics` / `realtimeCandidates`）：有 `cluster_id` 时**优先按集群动态解析当前在线节点地址**（仅从 `submit_spec` 继承 `APIMode` / `ContextPath` 等协议形态），无集群信息或动态解析不可用时才回退到提交快照地址，防止宿主机改 IP 或主备切换后停止/刷新/Checkpoint 请求仍打向旧地址。
- **提交结果未知**：写一条 `status=pending` 的作业，`engine_job_id` 等于本次 jobId，端点字段按实际请求的端点写；`submit_spec` 写：

  | 键 | 含义 |
  | --- | --- |
  | `submit_outcome` | `unknown` → `confirmed`（引擎给出真实状态）或 `expired`（过截止时间仍是空壳） |
  | `submit_outcome_since` / `submit_outcome_at` | 登记时间 / 结论时间（UTC RFC3339） |
  | `submit_timeout_seconds` / `submit_deadline` | 登记时算好的超时和截止时间；之后改配置不影响已登记的作业 |
  | `submit_error` | 脱敏后的原始错误 |
  | `stop_timeout_seconds` | 每次提交都写，停止时直接用，保证跟随运行时的任务版本 |

  接口返回 200 和这条作业；**不登记**事件通道的"45 秒内应收到状态事件"预期。
- **确认**（`applyEngineJobInfoUpdate` 开头）：unknown 作业拿到空壳直接返回不改；拿到真实状态即 `confirmed` 并随 `UpdateJobStatus` 写回 `submit_spec`。savepoint 恢复（`run_type=recover` 或 `start_with_savepoint=true`）沿用旧 jobId，截止前**不采信终态**。
- **过期**：只在对账的孤儿分支判断（引擎可达且 job-info 是空壳）。截止前继续等；截止后写 `expired`，以 FAILED 落库，`error_message` 是固定英文文案 `submit timed out: ...`，前端按 `submit_outcome=expired` 本地化展示。引擎不可达时只更新 `sync_state`，不判失败。
- **拦截重复提交**：同一任务有截止时间内的 unknown pending 作业时，`submitNewTask`、`RecoverJob`、`submitScheduledTask` 返回 `ErrSubmitOutcomePending`（409，文案带作业 ID 和截止时间）。同一 `external_ref` 的重试先走 `attachExternalRef` 接管，不会被拦。
- **ctx 解绑**：`SubmitTaskWithExecutionOptions`、`RecoverJobWithExecution`、`submitTaskInstanceWithPayload`、`CancelJob` 用 `context.WithoutCancel`；`attachExternalRef` 的等待仍可被调用方取消。
- **停止**：进入 `cancel_requested` 时在 `result_preview` 写 `cancel_requested_at`、`cancel_timeout_seconds`、`cancel_deadline`。`stop-job` 结果未知时**不恢复成运行中**，按成功路径进入 `cancelling`，写 `cancel_outcome=unknown`、`cancel_error`；到终态时改为 `confirmed`。确定失败保持原有恢复和"cancel request failed"。
- **停止超时**：`reconcileActiveJobs` 只看本地截止时间，越过时写一次 `cancel_overdue_at`，状态不变；作业响应带派生字段 `cancel_overdue`。
- **停止未生效回退**：对账 / 刷新发现取消中作业已越过 `cancel_deadline` 且引擎仍报 `RUNNING` / `PENDING` 时，说明停止请求没有送达或没有生效，作业恢复为引擎真实状态并写 `cancel_outcome=reverted`，允许用户重新发起停止；截止前引擎报运行仍保持 `cancelling`。
- **强制停止**：`POST /api/v1/sync/jobs/:id/force-stop`（`ForceStopJob`）对任意未结束状态生效：限时 10 秒尽力发一次普通停止并忽略结果，再按未结束状态条件直接写 `canceled`、`finished_at` 和 `result_preview.force_stopped_at`。权限 `CanForceStop` 与删除相同（管理员、发起人、可运行任务者；外部作业仅管理员）。引擎侧作业可能仍在运行，界面与 CLI 必须提示到集群确认。

### 4. 校验与错误对应表

| 情况 | 结果 |
| --- | --- |
| 提交超时 / 504 / 连接中途断开 | 200，pending + `submit_outcome=unknown` |
| 提交连接被拒、引擎 500 | 原样返回错误，不建记录（Dolphin 仍留 FAILED） |
| unknown 作业出现在 running/finished 列表或 job-info 有状态 | 按引擎状态更新，`confirmed` |
| 截止前 job-info 是空壳 | 保持 pending |
| 截止后 job-info 是空壳 | failed + `expired` |
| 引擎不可达 | 只更新 `sync_state` |
| 截止前同一任务再次提交 / 恢复 | 409 `ErrSubmitOutcomePending` |
| 任务超时覆盖不在 1~120 的整数分钟 | 400 `ErrInvalidTaskTimeout` |
| 停止超时 / 504 | 200，`cancelling` + `cancel_outcome=unknown` |
| 停止确定失败 | 恢复原状态 + "cancel request failed" |

### 5. Good / Base / Bad

- Good：引擎压力大，提交 15 秒没回复；作业显示"提交确认中"，20 秒后对账在 running 列表里看到它，转为运行中；期间用户再点运行收到 409。
- Base：引擎正常回复，行为和以前完全一致，只多写一个 `stop_timeout_seconds`。
- Bad：超时后报"提交失败"，用户重试又提交了一个新 jobId，两个作业同时写目标表；或者超时后改走 v1 用同一 jobId 再提交一次。

### 6. 必须有的测试

- `engine_client_outcome_test.go`：分类函数表驱动；超时不回退 v1；连接被拒仍回退；504 未知、503 回退；2xx 非 JSON 成功；停止超时未知。
- `submit_outcome_test.go`：登记字段和截止时间（全局 / 任务覆盖）；确定失败不建记录；调用方取消后仍落库；拦截与过期后放行；同一 ref 接管；不登记事件预期；对账确认 / 截止前等待 / 过期判失败；恢复提交截止前不采信旧终态；停止未知保持 cancelling 与终态确认；停止确定失败恢复；停止超时只标记一次；越过截止时间引擎仍报运行则回退运行中并可重停；超时解析与生效值。
- CLI：unknown 提交和停止打印 warning；409 走冲突退出码 6。

### 7. 错误与正确示例

```go
// 错误：任何传输错误都回退 v1，同一 jobId 被提交两次。
// Wrong: fall back to v1 on any transport error, submitting the same jobId twice.
resp, err := c.httpClient.Do(httpReq)
if err != nil && legacyURL != "" {
    return c.submitV1(ctx, req)
}

// 正确：请求可能已送达时返回结果未知，交给对账按 jobId 确认。
// Correct: when the request may have arrived, return an unknown outcome for reconcile to confirm by jobId.
if engineTransportErrorIsAmbiguous(err) {
    return nil, newEngineCallUnknownError(err, "v2", req.Endpoint.BaseURL, targetURL)
}
```

## 集群并行对账、止损与退避

### 1. 适用范围 / 触发条件
- 改动 `reconcileActiveJobs`、`reconcileClusterJobs(Light)`、`job_reconciler_scheduler.go`、`refreshJobInstance` 的引擎调用，或引擎客户端的 HTTP 超时时。
- 目标：一个 SeaTunnel 集群很慢或连不上时，其他集群照常按对账间隔更新；不再每轮对这个集群发十几次请求；恢复后立即追上。

### 2. 签名
```go
func (s *Service) reconcileActiveJobs(ctx context.Context) error            // 只分派，不等集群对账结束
func (s *Service) reconcileClusterJobs(ctx context.Context, clusterID uint, jobs []*JobInstance) error
func (s *Service) reconcileClusterJobsLight(ctx context.Context, clusterID uint, jobs []*JobInstance) error
func (r *clusterReconcileScheduler) tryDispatch(ctx context.Context, key uint, run func(context.Context) error, done func(error)) bool
func (r *clusterReconcileScheduler) finish(key uint, err error, interval, maxBackoff time.Duration) clusterReconcileOutcome
func (r *clusterReconcileScheduler) inBackoff(key uint) bool
func isEngineTransportError(err error) bool                                  // engine_call_outcome.go
```

### 3. 契约
- **分派**：tick 协程只做查库、停止超时标记、本地作业刷新，然后每个集群调用一次 `tryDispatch`。集群对账在后台协程里跑，最多 `job_reconciler_cluster_concurrency` 个同时执行（信号量，首次分派时按配置创建）。`reconcileActiveJobs` 不等它们结束。
- **跳过**：集群上一轮还没结束（`inFlight`），或者还在退避期（`now < nextAttemptAt`）时，本轮直接跳过，不排队。
- **直连作业**（没有 `cluster_id`、只有 `submit_spec.engine_base_url`）：共用调度键 `0`，作为一个单元在后台逐个对账，彼此不止损，**不退避**（可能分属不同地址）。
- **止损**：`reconcileClusterJobs` 遇到以下情况立即返回非 nil 错误，本轮不再请求这个集群：
  - 找不到端点：`errReconcileNoEndpoint`；
  - running 列表失败（任何错误）；
  - 任意一次 finished 列表或 `/job-info` 遇到传输层失败（`isEngineTransportError`）。

  没处理到的作业各记一次同步失败（`recordRemainingSyncFailures`，跳过没有 `engine_job_id` 的）。已经处理完的作业保持不变；正在处理的 running 作业 `/job-info` 超时时，照旧先用列表里的状态更新它。
- **不止损**：finished 列表或 `/job-info` 返回非 2xx、响应解析失败——引擎还能回话，只是这个接口不可用，保持原来的 `continue`。
- **列表路径回退**：`listEngineJobs` 遇到连接已建立后的超时或中断（`engineTransportErrorIsAmbiguous`）直接返回，不再试 v1 兼容路径；连接被拒等拨号失败仍尝试下一个路径。
- **退避**：`finish` 收到错误时 `consecutiveAborts++`，推迟 `min(interval × 2^(n-1), max_backoff)`，即 10、20、40、80、120、120 秒；`firstFailureAt` 记录这一段连续失败的开始时间。成功一次立即复位，并带回失败了几轮、从何时开始（`Recovered`）。
- **刷新路径**：`refreshJobInstance`（`?fresh=1`、事件触发刷新、执行状态查询、`external_ref` 接管）在作业所在集群处于退避期时**不请求引擎**，直接返回库里的数据，也不另记同步失败。用户主动的写操作（提交、停止）不受退避影响。
- **终态指标补拉**：`startTerminalMetricsBackfill` 在后台运行，上一次没结束时不再启动；跳过退避中的集群；某个地址遇到传输层失败后，本次不再请求这个地址。
- **日志**：每个集群只在进入退避时打一条 warn（集群、原因、下一次时间），恢复时打一条 info（失败轮数、开始时间），不每轮都打。
- **告警信号**：`finishClusterReconcile` 在提前结束时发 D1 `Observe`（`Since=firstFailureAt`），在恢复或进程启动后首次成功时发 `Resolve`；退避期内跳过的轮次不发信号、不刷新首次失败时间。见[同步作业告警](./sync-alerts.md)。
- **HTTP 超时**：`NewSeaTunnelEngineClient` 在构造时读取 `engine_request_timeout_seconds`，运行中修改要重启生效；并发上限同理。

### 4. 校验与错误对应表
| 情况 | 本轮 | 下一轮 | 作业 |
|---|---|---|---|
| 找不到端点 | 结束 | 退避 | 全部记一次同步失败 |
| running 列表超时 / 500 | 结束 | 退避 | 全部记一次同步失败 |
| finished 列表超时 | 结束，不再请求剩下的列表和 job-info | 退避 | 全部记一次同步失败 |
| finished 某个状态 404 | 继续下一个状态 | 正常 | 不受影响 |
| `/job-info` 超时 | 结束 | 退避 | 当前作业按原逻辑处理，后面的各记一次同步失败 |
| `/job-info` 非 2xx | 继续下一个作业 | 正常 | 当前作业记一次同步失败 |
| 退避期内 `?fresh=1` | 不请求引擎 | — | 返回库里的值 |

### 5. Good / Base / Bad
- Good：集群 A 的 running 列表卡 15 秒；集群 B 的作业仍每 10 秒更新；A 进入退避，10、20、40 秒后重试，期间页面上 A 的作业显示"同步延迟"。
- Base：所有集群正常，每轮每个集群各跑一次完整对账，行为和串行时一致。
- Bad：在 tick 协程里同步调用 `reconcileClusterJobs`，一个慢集群让所有集群停止更新。

### 6. 必须有的测试
- 慢集群不拖慢其他集群；上一轮没结束的集群本轮跳过（`TestReconcileSlowClusterDoesNotBlockOtherClusters`）。
- 止损：job-info 超时后不再请求后面的作业、finished 列表超时后不再请求剩下的列表、非 2xx 不止损、没有端点返回 `errReconcileNoEndpoint`（断言调用次数和 `sync_fail_count`）。
- 退避序列 10→20→40→80→120→120、成功复位、直连键不退避。
- 退避期内对账跳过、刷新不调引擎；退避结束后重试并翻倍。
- `isEngineTransportError` 分类；`engine_request_timeout_seconds` 生效；列表超时不回退 v1、连接被拒仍回退。
- `go test -race ./internal/apps/sync/`。测试库用 `:memory:` 时必须 `SetMaxOpenConns(1)`，否则并发协程可能拿到另一个空库。

### 7. 错误与正确示例
#### 错误
```go
for clusterID, items := range grouped {
    s.reconcileClusterJobs(ctx, clusterID, items) // 串行：一个集群卡 400 秒，所有集群都不更新
}
```
#### 正确
```go
for clusterID, items := range grouped {
    s.reconcile.tryDispatch(ctx, clusterID, func(ctx context.Context) error {
        return s.reconcileClusterJobs(ctx, clusterID, items)
    }, func(err error) { s.finishClusterReconcile(ctx, clusterID, err) })
}
```

## 失败作业的错误信息补拉与终态时间

- **引擎错误信息迟到**：SeaTunnel 3.0.0 先报 `FAILED`，约 50 秒后才在 `job-info.errorMsg` 里给出错误（2026-10-28 实测，作业 #33）。
  作业一进终态，`refreshJobInstance` 就会因为已有终态指标块而跳过，`error_message` 会一直为空。
  `backfillFailedJobErrors`（`failed_error_backfill.go`）在每轮 `reconcileActiveJobs` 开头（没有活跃作业也执行）后台补拉：
  只看 `status=failed`、`error_message` 为空、有 `engine_job_id`、`finished_at` 在 5 分钟内的作业，同一作业至少间隔 15 秒，
  每轮最多 20 个；`awaitingEngineErrorMessage` 为真时刷新不跳过。终态 → 终态不改变状态，不会重复发 B1。
- **自造终态时间必须带时区**：孤儿分支（引擎已无此作业）和提交过期都会自造 `EngineJobInfo.FinishedTime`，
  必须用 `time.Now().UTC().Format(time.RFC3339)`。无偏移字符串会被 `parseEngineJobTime` 按 SeaTunnel 时区解析，
  服务器时区不同就偏移数小时（曾出现结束时间早于开始时间 8 小时）。测试断言 `finished_at` 接近当前时间。

## 事件模式（自适应轮询）

> **默认关闭。** 事件平均晚到约 8 秒（t1 实测取消后 8.2 秒收到），不比 10 秒轮询快；开启只换来更少的引擎调用，代价是事件悄悄丢失时状态最长滞后一个完整对账间隔。通道健康只在提交后 45 秒内验证，长期不提交的集群发现不了通道失效。只有需要减轻引擎压力的大集群才配置正数开启。默认情况下状态事件只是额外触发一次 `RefreshJobByID`，轮询频率不变。

- 条件：集群事件通道为 `healthy`、`report_non_terminal=true`，并且集群版本 ≥3.0.0（见 [实时可观测性与事件上报](./engine-events-and-realtime.md)）。
- 满足时，在完整对账间隔内每轮只做 `reconcileClusterJobsLight`：**不拉 running/finished 列表**，只给 `running` 作业中"30 秒内被读过"（`GetJob`/`GetJobLogs`/`/realtime` 会打标记）或 `last_synced_at` 超过 30 秒的作业拉 `/job-info`。
- 状态变化靠事件触发 `RefreshJobByID`（防抖 1 秒）；非 running 的非终态作业最多等一个完整对账间隔，由完整对账兜底。
- 通道降级、未开启、2.3.x、或配置为 0 / 负数（默认）时，每轮都是完整对账，行为和原来一致。作业从引擎消失时置为 failed、终态补拉终态指标等语义**只在完整对账里发生**。
- 完整对账提前结束（止损）时不更新 `lastFull`，下一轮仍然做完整对账。
- `lastFull` 只存在内存里：STX 重启后第一轮必然是完整对账。CLI `--wait` 轮询 `GetJob` 会让作业保持高频拉取。

## CLI

- 读作业：`stx sync job get <id>`（走默认读路径）
- 强制刷新：`GET ...?fresh=1`（codegen 路由可带 query）
- **`--wait`（submit/preview/recover）**：轮询 `GET /api/v1/sync/jobs/{id}`（读库，禁止 `fresh=1`）；默认 **follow 日志**，按 `offset`/`limit_bytes` 调 `GET .../logs`（Agent 读文件，不打 SeaTunnel REST）。
- stderr NDJSON 事件：`job_wait`、`job_status`（含 `sync_state`/`sync_lag_ms`）、`log_chunk`、`log_notice`、`job_observation_lost`；stdout 仍为终态 JSON。可用 `--no-follow-logs` 关闭日志跟随。
- **`--observation-timeout`**（默认 **3m**）：非终态且 `sync_state=stale` 持续超过该窗口（以 `sync_lag_ms` 或本地 stale 起始时间为准）时，`--wait` 以 timeout 退出并发出 `job_observation_lost`；设为 `0` 关闭。
- **集群不可用**：对账器抬高 `sync_fail_count` 并将 `sync_state` 置为 `degraded`/`stale`，**不**擅自把 `status` 改为 failed；Dolphin 应结合本参数与 DS `--timeout` 判定失败。
- **提交结果未知**：`stx sync task submit` / `stx sync job recover` 收到 `submit_spec.submit_outcome=unknown` 时在 stderr 输出 `warning`（`code=outcome_unknown`），`--wait` 继续等到确认；`stx sync job cancel` 收到 `result_preview.cancel_outcome=unknown` 时同样输出 warning。截止前重复提交收到 409，按冲突退出码 6 退出。任务超时覆盖通过 `--definition-file` 写入 `submit_timeout_minutes` / `stop_timeout_minutes`。
- **作业从引擎消失**：集群 API 可达，但 running/finished 列表都没有该 `engine_job_id`，且 `/job-info` 仅返回空壳 `{jobId}`（常见于集群重启或历史过期）时，对账器将作业置为 `failed`，避免永久 `running` 僵尸。手动提交、内置 schedule、Dolphin `external_ref` 只要落了 `engine_job_id` 都走同一条路径。
- **日志换行**：Agent/REST/CLI 传输路径必须保留真实换行；`log_chunk` 同时带 `lines`，并额外发 `log_line` 便于调度器任务日志按行阅读。
- **指标入日志流**：对账写入 `result_preview.metrics` 后，每约 30s（及终态）追加可读指标块；`GET .../logs` 返回 `metrics_log`；CLI `--wait` 同步打印。

## 场景：全局作业列表与首页汇总

### 1. 适用范围 / 触发条件

首页「作业列表」页签、指标卡与「需要处理」条，以及 `stx sync job list` / `stx sync job sparklines` / `stx dashboard home summary`。仍然只读库，不访问 SeaTunnel。

### 2. 签名

- `GET /api/v1/sync/jobs` 支持 `status_group`（`running|failed|pending|stopping|canceled|finished`，逗号分隔）、`status`（原始状态）、`mode`、`cluster_id`、`keyword`、`source_table`、`sink_table`、`exclude_run_type`、`sort`（`attention|started_at|created_at|finished_at|duration|read_total|write_total|read_rate|write_rate|rate`）、`order`、`with_counts=1`、`with_live=1`。页码同时认 `current/size`（网页）与 `page/page_size`（CLI）。
- `GET /api/v1/sync/jobs/sparklines?ids=1,2&range=1h&metric=write`：`ids` ≤ 100。
- `GET /api/v1/dashboard/home/summary?cluster_id=`。

### 3. 契约

- **快照里的整数类型**：刚构造的 `submit_spec` 里是 Go 原生整数（`task.ClusterID` 为 `uint`），从库里读出后是 `float64`；`intValue` / `uintValue` 两种都要认，测试要用 `uint` 构造，别只用字面量 `3`（那是 `int`）。
- **维度列**：`sync_job_instances.cluster_id / job_mode` 由 `JobInstance.BeforeCreate` 从 `submit_spec` 派生（`job_mode` 优先看 `submitted_content` 里的 `job.mode`）；启动时后台回填历史行，快照缺失退回任务当前集群与模式，用 `UpdateColumns` 不改 `updated_at`。模式 / 集群筛选只查这两列，不在 SQL 里解析 JSON。
- **状态组映射只在后端**（`jobStatusGroups`）。`attention` = 失败 > 运行中 > 等待 > 停止中 > 已取消 > 已完成，同组按 `COALESCE(started_at, created_at) DESC`。不传 `sort` 时保持 `created_at DESC`。
- `finished_at` 排序把 NULL（运行中 / 等待中）永远排在最后，与方向无关；`duration` 用方言表达式算「结束-开始」（未结束按当前时间，`started_at` 缺失回退 `created_at`）：MySQL `TIMESTAMPDIFF`、PostgreSQL `EXTRACT(EPOCH)`、SQLite `julianday` 差。
- `rate` 等同于 `write_rate`，读写速率和累计条数可跨状态排序。CDC 延迟列仅展示数值和悬浮详情，首页 CDC 延迟卡片打开作业大盘，监控可用时可查看 CDC 延迟 Top 8 排行图。
- `with_live=1` 只补 `task_name` 与 `live`（读写速率、累计、CDC 延迟），来源是 `result_preview.metrics` 与事件运行时；速率只在运行中出现。集群名由前端用集群列表映射，sync 不依赖 cluster 模块。
- **可见范围**：`ListJobsForActor` / `ListJobsWithOptions` / sparklines 与 `GetJob` 一致：管理员全部；有 `task_id` 且可查看该任务则看该任务全部作业；否则 `created_by = self OR task_id IN 可查看任务`。
- **首页汇总是全局口径**：计数、速率对所有登录用户相同；作业条目带 `viewable`，无权查看的作业前端只展示不可点开。单块（jobs / clusters / alerts）失败记 `partial_errors`，HTTP 仍 200，`attention` 永远是数组。
- 时序查询走 `internal/pkg/promquery`（内置监控的进程内引擎；`BaseURL` 判定可用性，`Range` / `Instant`，`QuoteLabelRegex` 只拼数字 ID）。不可用时 `source:"none"` + `reason`（`observability_disabled` 或 `prometheus_unavailable`），接口不报错。`source` / `reason` 的取值是兼容性契约，不随实现改名，前端按值映射文案。

- **首页集群大盘**（`GET /dashboard/home/clusters`，`internal/apps/dashboard/cluster.go`）：卡片始终含全部集群（便于切换范围），节点 / 趋势 / 信号按 `cluster_id` 过滤；卡片的最高堆与不可达端点用两条不限范围的即时查询按样本 `cluster_id` 汇总。节点与指标序列对应靠 `instance = HostIP:HazelcastPort`（与内置抓取目标的标签一致：`job` / `instance` / `cluster` / `cluster_name` / `cluster_id` / `env`）。`master` 取 `max by (cluster_id, master) (cluster_info)` 的 `master` 标签：每个节点都会上报 `cluster_info` 且值相同，不能按上报 instance 推断。匹配顺序为精确 `instance==master`、同主机 IP 等价、回环 master 且该集群该端口只有一个节点；`masters` / 端口计数按 `cluster_id` 分组。大盘一律写原始表达式，不依赖告警评估器物化的 `seatunnel:*` 录制序列。可用性 = `min_over_time(up)` 与 `min_over_time(node_state)` 合成，step = 窗口 / 48，一点一格。查询并发执行，单条失败记 `partial_errors`。
- **首页作业大盘**（`GET /dashboard/home/jobs`，`internal/apps/dashboard/jobs.go`）：Top N / Checkpoint / 热点按整个窗口聚合（`increase(...[span])/span`、`max_over_time`），不用终点瞬时值，历史窗口与已结束作业也能出数；数据流向按 `job_dag.vertexInfoMap` 顶点名（`[Source[0]-MySQL-CDC]`）解析插件，多目标平均分摊；运行日历从 DB 按显示时区分天（列为周一到周日，最后一列含 `end_date`），监控不可用时也返回；标注取窗口内失败（按 `finished_at`）、恢复运行、`SCHEMA_CHANGE*` 事件。注意：引擎时区配置错位时 `finished_at` 偏移，失败标注会落到窗口外。
- **大盘查询缓存**（`internal/apps/dashboard/prom_cache.go`）：集群 / 作业大盘的 `promquery` 调用经 `dashboardPromCache` 包装，键 `kind|expr|start|end|step`，成功缓存 15 秒、错误 5 秒（调用方取消不缓存），singleflight 合并同键并发，最多 256 键。预设窗口的终点先按 15 秒向下取整（`alignPresetNow`）再解析窗口。只缓存时序结果，返回切片顶层是副本（调用方会就地排序）；作业名、`viewable`、卡片、日历等逐请求计算。新增大盘查询必须经由服务上的 `rangeQuery` / `instantQuery` 字段，不要直接调 `promquery`。
- **活跃告警口径**：集群健康的 `active_alerts / critical_alerts` 只算「未恢复且未在告警中心关闭」的远程告警（`activeRemoteAlertStats`），与告警中心「触发中」一致；只看 `monitoring_remote_alerts.status` 会把已关闭的告警继续算作活跃。

#### 按真实源表搜索

`keyword`、`source_table` 及 CLI 的 `--keyword`、`--source-table` 沿用本地 `sync_job_tables` 查询。短名与完整路径都能匹配，长路径走 `long_table_path`。命中后仍按作业可见范围筛选并计数。新增行只写 `side=source`，不能让 `sink_table` 匹配。列表、详情、提交和控制作业都不等待建索引。

- 提交成功落库后只尝试将作业 ID 放入容量 128 的内存队列。随作业对账器启动的独立协程每 5 秒处理至多 4 个新作业、4 个运行中作业和 1 个最近 24 小时内结束的作业，串行执行。队列满时跳过通知，按 ID 翻页补查检查点；关闭对账器也会关闭此协程。不会在启动迁移中连接源库。
- 只处理有提交人及提交脚本的 STX 集群作业。兼容格式或受支持的源节点缺少有效输出表时，优先复用[运行时源对象校验](./job-plan-dag.md#源对象与逻辑输出)，检查点查询最多 5 秒。仅新提交的运行中作业在开始后 1 分钟内、未取得表名时可额外执行一次计划解析，使用已提交脚本和所属集群的代理，最多 5 秒。任务草稿、手动重算计划和指定文件检查均不写索引。
- `discovery_source=plan` 只代表本次计划解析选中的表，管道号为 0。`checkpoint` 表示该次运行中检查点记录过的表，保存实际管道号。仅采纳已解码的 `kind=table` 标识；配置原文、字段、历史额外表、占位名和 Topic 不能用作表名。命中不证明该表已读写。增量分配或快照范围完整时淘汰该 Source 的计划项；部分结果只补已知项，不清空此前的运行证据。
- 使用同一个作业行锁串行处理整作业刷新、源表合并与级联删除。写入前复核运行身份及时间范围，索引不跨实例继承。按来源去重，同一作业仍最多 2,000 行，优先保留引擎原有路径，再依次收录检查点和计划的新路径。相同结果不反复写入。超过限额、标识无法安全识别或代理未提供元数据时，搜索可能不全。
- 运行中缺少完整检查点时按 15 秒到 5 分钟退避，完整后间隔 15 分钟；已结束作业未取全时按 5 到 15 分钟退避。排队及外部响应可能增加延迟。重启后不重放旧计划，存量作业仅按上述窗口补可核实的检查点。未保留检查点的旧作业仍可查已有索引，不能按今天的库表反推历史清单。

### 4. 校验与错误对应表

| 情况 | 结果 |
| --- | --- |
| 未知 `status_group` / `sort`、`order` 非 asc/desc、`mode` 非 streaming/batch | 400 `ErrInvalidJobListQuery` |
| `sort=cdc_delay`（含 `status_group=running`） | 400 `ErrInvalidJobListQuery`，提示 `unsupported sort` |
| `cluster_id` 非数字 | 400 |
| sparklines `ids` 为空、非数字或超过 100 | 400 |
| sparklines 含越权 / 不存在的 ID | 静默丢弃 |
| 可观测性关闭 / 监控存储不可用 / 查询失败 | `source:"none"` + `reason`（`observability_disabled` / `prometheus_unavailable`）或 `reason:"prometheus_error"`，200 |

### 5. Good / Base / Bad

- Good：首页列表 `status_group=failed&sort=attention&with_counts=1&with_live=1`（预览与正式运行不再筛分，前端不发 `run_type` / `exclude_run_type`；参数仍保留兼容其他调用方）。
- Base：工作台按 `task_id` 拉运行记录，不带新参数，结果与升级前一致。
- Bad：在 SQL 里 `JSON_EXTRACT(submit_spec, '$.mode')` 过滤（三库语法不同）；或为列表逐行请求引擎 Checkpoint。

### 6. 必须有的测试

- 维度列派生与回填（含幂等、孤儿行保持不变）。
- `source_table_index_test.go` 覆盖短名和路径、权限、读写端隔离、后台补查与超时恢复、跨运行拒绝、重复及部分写入、删除后迟到的结果、长路径和 2,000 行上限。
- 各筛选、attention 顺序、读写指标排序分页。验证 `sort=cdc_delay` 被拒绝，正常查询在 `with_live=1` 且样本有效时返回 `cdc_delay` 和 `live.cdc_delay_seconds`。
- 非管理员看不到私有任务的作业，`ListJobsForActor` 与新接口范围一致。
- sparklines 只用可见 ID 拼查询；监控不可用分支。
- 大盘缓存：同键并发只查一次、TTL / 错误 TTL、取消不缓存、调用方排序不影响共享结果（`-race`）。
- 首页汇总计数为全局、私有作业条目 `viewable=false`、集群范围过滤、`partial_errors`。

### 7. 旧书签处理

- 错误做法是把旧书签中的 `sort=cdc_delay` 直接发给列表接口。
- 作业列表应按无效排序键处理，回退到 `started_at`，保留状态筛选。未指定 `order` 时使用 `desc`。
