# 多副本部署与回退

## 拓扑与状态

分别部署 Core（`serve`）、Console 和 Worker（`worker`），每种至少两个副本，分散到不同故障域。单机 Compose 示例的固定宿主端口不能直接横向扩容。使用内部服务发现和负载均衡器，避免多副本争用一个宿主端口。维护期间每次只摘一个副本，等替代副本就绪后再继续。

同环境各副本共享 MySQL 和 Valkey。所有 Core 使用一致的公开 issuer、密钥环和活动密钥，Worker 使用同一套解密材料，所有 Console 使用相同的 Console 密钥、会话存储和 Core 地址。Core 与 Console 的 Valkey 账号和证书各自独立。负载均衡无需粘性会话。数据库、Valkey、入口自身的高可用和备份仍由部署方提供。

## 流量与停机

三个探针支持 GET 和 HEAD。Worker 需显式配置内网 `AUTHOVA_WORKER_METRICS_LISTEN`，仅允许监控访问。

| 路径 | 200 条件 | 用途 |
| --- | --- | --- |
| /startupz | 初始化结束且监听已开放 | 启动探测 |
| /healthz | HTTP 进程能应答 | 存活探测，避免依赖故障触发重启风暴 |
| /readyz | 未停机且角色检查通过 | 流量摘除和发布门 |

Core 和 Worker 启动及就绪时，在同一查询检查 MySQL 结构版本、dirty 标记、全局 read_only 与 super_read_only、会话 transaction_read_only。任一只读标志开启均拒绝。Core 使用 Valkey 时还检查 PING。Console 检查 Valkey 和 Core 地址的 /readyz，入口须转发到真实 Core，禁止用静态成功页兜底。依赖检查限时 2 秒，进程内结果复用 250 毫秒。完整迁移校验与运行账号检查在启动时进行。另监控邮件和短信投递、租约积压和失败率。

收到 SIGTERM 后就绪探针返回 503，HTTP 保留 5 秒让上游摘流，然后关闭监听并等待在途请求至多 25 秒。超时强制关闭并返回错误。建议每秒检查就绪，实测失败判定及路由传播总时间小于 5 秒，否则先在入口摘流并确认生效再发信号。进程停止宽限期至少 45 秒，另计编排器前置钩子时间。

Worker 停止领取新任务，已接收的发送受原截止时间、消息到期时间和 10 秒发送上限约束，确认另限 5 秒。崩溃或未发送的租约由其他 Worker 到期接管，旧尝试不能覆盖新结果。供应商已接收但确认丢失仍可能导致重复投递，须保留消息 ID 并监控确认失败。

## 数据层切换

就绪检查不能选主，也不能证明没有复制延迟。MySQL 必须由独立控制器或运维人员保证单写。计划切换时先暂停写入，隔离旧主并记录最后提交位置，等待目标副本追平，再提升副本和切换写入口。确认旧连接已失效、就绪恢复且真实写入可读后再开放。无法证明旧主已隔离或最后写入已保留时停止切换。旧二进制可能只检查结构，回退前另核主库可写。

Valkey 的 PING 不能判定主从。切换前核对复制进度，切换时隔离旧主并更新目标，切换后用合成账号验证既有会话可读、新会话可写、退出后失效。异步复制可能丢失已确认的变更，禁止用旧副本直接恢复授权。真实业务还须核对撤销状态、队列与未知结果，不自动重放写请求。

## 发布前检查

使用受信、已固定摘要的三个 Core 可执行文件，分别采集离线契约。任一个命令失败都停止本次发布。仅在新建的空目录中写入这些公开结果。

```sh
set -eu
current/authova schema-contract >current.json
candidate/authova schema-contract >candidate.json
rollback/authova schema-contract >rollback.json
python3 scripts/check-rollout.py current.json candidate.json rollback.json
candidate/authova schema-check
rollback/authova schema-check
candidate/authova cluster-check --core-peak=3 --worker-peak=2 --reserve=10
```

最后三条用目标运行账号和受管配置执行。峰值包含新增、原有和仍持有连接的排空副本。`all` 只计入 Core 一次。连接预算假设各进程使用同一个 `AUTHOVA_DB_CONNECTIONS`，配置不同取最大值。示例每池 8 时峰值 40，加预留 10。预留须覆盖运维、其他进程和故障余量。工具只比对 MySQL 全局 max_connections，仍须核对账号限制及代理容量。HTTP、KDF 并发都是每进程上限，输出只计算 Core 总槽位，跨节点限流需共享 Valkey。

`SAME_SCHEMA_ONLY` 只证明版本和迁移目录摘要一致。还要独立验证新旧应用的 API、会话和写入兼容性。在隔离副本写入见证，切到回退版本核对并追加新写，再晋升并核对两次写入。正式切换前留存精确镜像及配置、卷和密钥版本，验证独立恢复。故障时逐个换回已验证的兼容版本，不能覆盖已有新写。

缺契约、版本或摘要不一致均禁止滚动。v7 到 v8 必须按[升级流程](README.md#升级回滚)停止全部写入者，包括外部计划任务，备份并在独立空库恢复验证，再单独迁移。迁移后先核对新版本与同结构回退版本，再开放写入。禁止用旧二进制写新库或手改版本标记。

## 自动故障转移

此模式需预先部署 **MySQL 8.4 三节点单主 Group Replication** 和 **Valkey 9.1 主从加三个 Sentinel**。单机 Compose 默认不变。节点放在独立故障域，使用固定私网 IP，限制上游访问，只允许受管应用和控制面。三个投票节点分别持久化各自身份和选举状态，禁止从相同身份的快照同时拉起多个节点。

在应用所在的网络命名空间内，按依赖各运行一份本地代理，避免引入所有副本共享的代理单点。Core 需要两条入口，Worker 使用 MySQL，Console 使用 Valkey。用进程监督器管理代理，先启动代理并验证数据通路，再启动应用。仅接受回环监听。构建和启动命令如下，每条启动命令由独立进程执行。

```sh
make build-router
bin/authova-router /etc/authova/mysql-router.json
bin/authova-router /etc/authova/valkey-router.json
```

MySQL 配置示例

```json
{
  "Kind": "mysql", "Listen": "127.0.0.1:13306",
  "Group": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
  "Observers": ["10.20.1.1:3306","10.20.2.1:3306","10.20.3.1:3306"],
  "CAFile": "/run/trust/mysql.pem",
  "Monitor": {"User":"mysql_observer","PasswordFile":"/run/secrets/mysql-monitor","ServerName":"writer.db.internal"}
}
```

- Group 取实际 group_replication_group_name。开启 GTID、单主模式及 BEFORE_ON_PRIMARY_FAILOVER，保障接任主库先应用积压。非主及未完成入组节点保持 super_read_only，配置失去多数后隔离旧主，禁止自动 bootstrap 或强制重组。复制链路单独配置 TLS。应用不持有复制管理权限。
- 监控用户仅需 SELECT performance_schema.replication_group_members 和 performance_schema.replication_group_member_stats。两个不同在线节点须报告相同视图和主 UUID，主本身须投票且可写。维护命令与迁移沿用独立受控连接，不自动改道。
- 应用 DSN 使用 tcp(writer.db.internal:13306) 和 tls=true。仅在对应应用命名空间将该名称解析到 127.0.0.1。所有后端叶证书应含此 SAN，应用须单独信任签发 CA。代理只转发字节，不终止应用 TLS。

Valkey 配置示例

```json
{
  "Kind": "valkey", "Listen": "127.0.0.1:16379", "Group": "authova-cache",
  "Observers": ["10.30.1.1:26379","10.30.2.1:26379","10.30.3.1:26379"],
  "Targets": ["10.30.1.2:6379","10.30.2.2:6379","10.30.3.2:6379"],
  "CAFile": "/run/trust/valkey.pem",
  "Monitor": {"User":"sentinel_observer","PasswordFile":"/run/secrets/sentinel-monitor","ServerName":"sentinel.internal"},
  "DataMonitor": {"User":"role_observer","PasswordFile":"/run/secrets/role-monitor","ServerName":"cache.internal"},
  "EpochFile": "/var/lib/authova-router/valkey.epoch"
}
```

- Sentinel 设 quorum 2，宣告固定 IP。两个不同 MYID 须报告同一地址、端口及 config-epoch，地址必须在 Targets 中，目标 ROLE 必须是 master。使用三个数据节点时建议配置最小同步副本和延迟限制，避免孤立主长期接受写入。Sentinel 不提供同步提交或严格防脑裂，运维须隔离故障节点并检查复制追平后才可重新入组。
- Monitor 只给 HELLO、PING、CLIENT SETINFO、SENTINEL MYID 和 SENTINEL MASTER，DataMonitor 只给 HELLO、PING、CLIENT SETINFO 和 ROLE。各密码文件及 CA 使用分离的只读挂载。探针使用服务器证书校验和密码认证，需要双向 TLS 的探针端点目前不适用。应用与探针 ACL 独立，保留原应用客户端证书与私钥。
- 所有应用将 AUTHOVA_VALKEY_ADDRESS 指向 127.0.0.1:16379，AUTHOVA_VALKEY_TLS_SERVER_NAME 取 cache.internal。所有 Console 必须同步设置 AUTHOVA_VALKEY_EPOCH_FILE 指向上述 EpochFile。每个代理独占自己的持久目录，Console 用相同 UID 只读挂载整个目录，不能绑定单个文件。代理在开放新主前原子写入代次。代次回退、同代改址、文件异常时禁止转发。切换模式、换主都会使先前的 Console 会话及未完成登录失效，用户须重新登录。切勿删除代次文件绕过保护，切回非代理模式前先隔离旧会话命名空间并轮换 Console 会话密钥。

代理缺省每秒并行核对，单轮有效期 850 ms，租约 2.5 秒。低延迟私网示例采用 400 ms 间隔、330 ms 单轮和 1200 ms 租约。核对失败、选主变化或租约到期时关闭旧连接，直到选主重新满足条件。每进程最多 512 个转发连接。监控 writer available 日志和各应用 /readyz。故障期间请求可能失败，禁止在未知提交状态下自动重放。Valkey 异步复制仍可能损失最近限流计数。部署前需按目标网络实测误摘率、失联恢复时间及跨机分区行为。

[按故障域部署的 Compose 模板、监控与恢复手册](ha/README.md)提供独立的 MySQL 和 Valkey 配置样例、健康门及报警处理顺序。MetricsListen 可选，仅允许独立的回环端口。观测客户端按投票节点复用，目标变化、失去共识或角色核验失败时释放对应数据探针。

### 密码登录排队与扩容

密码登录先读流程、身份和策略，释放事务后才等计算槽，证明成功后在写事务中重新检查流程、用户状态、密码摘要和策略。排队不占用数据库连接或 Argon2 的计算内存。每个进行中的 Argon2id 校验仍使用 64 MiB、2 次迭代。不要用降低散列强度换吞吐。

两应用均匀突发登录时，可在具备足够 CPU 和内存的 Core 单实例上试用以下配置。先在同等资源的一次性 MySQL 环境运行 `make test-login-latency`，对照默认档位的登录、刷新 P95 和拒绝数。

```dotenv
GOMAXPROCS=8
AUTHOVA_KDF_CONCURRENCY=5
AUTHOVA_DB_CONNECTIONS=32
AUTHOVA_HTTP_CONCURRENCY=1024
```

保持每应用 2 槽，5 槽中 1 槽预留给管理请求，两个应用合计最多用 4 槽。单一热点应用仍受自身配额约束。5 槽满载仅 Argon2id 工作内存就需要 320 MiB，另留 Go 堆、回收、连接和请求的余量。GOMAXPROCS 不会增加容器 CPU 配额。按副本累计 MySQL 连接和内存预算，CPU 限流、刷新变慢或拒绝增多时恢复原进程配置。

**降低双实例刷新排队**。数据库往返开销明显时，可在受管运行账号连接串上选择 `charset=utf8mb4&collation=utf8mb4_bin&interpolateParams=true`，使用 MySQL 驱动处理占位符。仅用于确定连接字符集为 utf8mb4 的环境，禁用多语句，不允许字符集回退或会话覆盖，不改 TLS、校验证书和权限。先确认数据库、代理和链路追踪不会采集带值 SQL，避免敏感参数落日志。不要在应用层拼接 SQL。恢复原 DSN 可退出这一模式。

用 `make test-login-latency-pair` 验证单、双实例预算。单实例保持上述 5 槽配置。双实例各 4 槽含管理预留，每应用每实例 1 槽，两个应用均衡分流时共 4 个并行校验，避免密码计算集中完成后同时抢占数据库。双实例上限合计 64 条连接、512 MiB 密码工作内存。应用配额是共享策略，只在目标拓扑稳定、逐应用确认容量后调整。热点应用和副本失效时需重新测量。不要把两组上限叠加。

- 按每进程扣除管理预留后的业务容量选档。业务 HTTP 至少 512 且业务 KDF 至少 3 槽时，每槽可等待 80 个请求，总计最多 256 个，最长等待 7 秒。默认配置为 3 个业务计算槽、240 个等待位置，每应用最多等待 120 个。较小配置仍为每槽 32 个，总计最多 128 个，最长等待 3 秒。两档均限制单应用最多使用一半等待位置，同时受其有效计算槽数乘以每槽等待数限制。调用方取消会退出，应用配额失效会清除该应用的等待项。排队仍占 HTTP 位置。管理请求不入此队列。
- MySQL 连接池至少 16 个连接时，业务配额内预留一个路由与配额读取位置，管理预留不变。默认 32 个连接中，普通应用事务最多占 27 个，管理预留 4 个。应用策略读取失败时当前请求和合并等待者均拒绝，下次请求重新读取，成功结果仍缓存 5 秒。
- 业务 HTTP 至少 512 时，数据库全局繁忙可排队最多 2 秒，应用限额、路由元数据和小规格实例仍为 1 秒。等待不延长请求本身的截止时间。
- 只有明确的密码计算容量拒绝才在密码步骤返回 503 和 `Retry-After: 1`。客户端可结合抖动提示再次提交。超时、结果未知的写入、授权码和 refresh token 不能据此自动重放。
- 同时观察 `authova_resource_wait_duration_seconds{resource="kdf"}` 的 admitted、queue_full、timeout、cancelled、policy_changed 与完整成功吞吐。持续过载时优先分散请求到独立资源的 Core 副本，并复核 MySQL 总连接预算、内存和管理预留。扩大队列会推高尾延迟。

### 登录与轮换定位

先看客户端从授权到换码的完整耗时，再对照以下直方图。不同阶段的分位数不能相加或相减。按 deployment 聚合时保留 le，按阶段另保留 grant、resource、mode 或 outcome。不要将用户、应用 ID、令牌、请求体或原始授权类型写入标签。

- `authova_resource_wait_duration_seconds` 只记录进入队列的请求。按 kdf 和 database 对比 admitted 等待与超时、队满、取消次数。没有排队样本不代表没有请求。
- `authova_kdf_work_seconds` 仅计算取得许可后的密码函数，`authova_kdf_duration_seconds` 包含等待和拒绝。先核 CPU、内存和各实例的实际配额。
- `authova_token_grant_seconds` 从进入协议处理到事务结束，按 authorization_code、refresh_token、client_credentials 或 other 及状态类聚合。入口提前拒绝另看 HTTP 和资源拒绝计数。
- `authova_db_transaction_duration_seconds` 对比读写事务。连接池未耗尽时也可能在业务准入队列中等待。先核事务延迟、锁等待与存储，再调整连接数。

新增四条告警要求五分钟至少 100 次观测且持续超限五分钟。初始 P95 阈值依次为准入 500 ms、密码计算 250 ms、成功令牌请求 250 ms、成功事务 100 ms。低流量通过合成登录和现有可用性告警补充。用 `sh deploy/ha/check-alerts.sh` 和本地 PROMTOOL_IMAGE 检查规则、正负例及面板表达式。

进程测试的 HTTPS 在前端终止，内部使用开发模式回环，测试驱动显式摘除故障进程。MySQL 和 Valkey 自动选主另由 `make test-auto-failover-browser` 验证。主节点退出期间四个并发读者必须只得到指定见证或不可用，记录不可用次数并在选主后复核。切换存在短时不可用，禁止自动重放结果不明的写入。

### 密码计算内存预算

可选 `AUTHOVA_KDF_WORKSPACE_MIB` 指定单进程允许并行使用的密码计算工作区预算，至少 64 MiB。启用后启动时取并发配置、当前 GOMAXPROCS 与预算除以 64 向下取整三者的最小值。未配置时沿用原并发配置。算法参数保持不变。工作区预算不包含 Go 堆中尚未回收的内存、数据库连接池和请求缓冲，部署时还要按实际峰值留余量。登录等待队列在不同应用间轮转，同一应用内维持顺序，数据库准入规则保持不变。
