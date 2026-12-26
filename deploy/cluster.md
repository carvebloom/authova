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

代理每秒并行核对，单轮有效期 850 ms。核对失败、选主变化或超过 2.5 秒没有续期时关闭旧连接，直到选主重新满足条件。每进程最多 512 个转发连接。监控 writer available 日志和各应用 /readyz。故障期间请求可能失败，禁止在未知提交状态下自动重放。Valkey 异步复制仍可能损失最近限流计数。部署前需按目标网络实测误摘率、失联恢复时间及跨机分区行为。

[按故障域部署的 Compose 模板、监控与恢复手册](ha/README.md)提供独立的 MySQL 和 Valkey 配置样例、健康门及报警处理顺序。MetricsListen 可选，仅允许独立的回环端口。观测客户端按投票节点复用，目标变化、失去共识或角色核验失败时释放对应数据探针。
