# Authova 自动故障转移部署与恢复

## 部署单元

每个故障域各部署一套 [compose.yaml](compose.yaml)，每套独立项目名、回环端口与持久化代次目录。Core 和 Worker 共享本机 MySQL 单主入口及限流缓存入口，Console 用独立缓存入口。路由器只观察并转发。上游需已配置三台 MySQL 单主 Group Replication、三台 Sentinel（quorum 2）与 Valkey 主从。负载均衡、证书、DNS、备份和上游节点配置均由部署方维护，模板不会初始化数据库、拉起新复制组或执行迁移。

### 准备

1. 新建空构建目录，仅放下列二进制和 Dockerfile。按目标架构替换 arm64，使用受信 Docker builder 和已有固定基础镜像，记录推送后实际不可变镜像摘要。Core 和 Console 也使用同一来源构建的已验镜像。容器使用 10001:10001。
2. 将 [mysql.json](mysql.json) 和 [valkey.json](valkey.json) 复制到独立 ROUTER_DIR，替换组名、私网 IP、监控账号和证书 SAN。放置 mysql.pem、valkey.pem 和三个独立监控密码文件，权限仅供对应 UID 读取。每种监控账号的最小权限见 [复制与探针配置](../cluster.md#自动故障转移)。上游 MySQL 必须使用 BEFORE_ON_PRIMARY_FAILOVER。不要给探针提升权限。
3. CORE_ENV、CONSOLE_ENV 分别取自 [Core 模板](../production.env.example) 和 [Console 模板](../console.env.example)，不要在 Console 上挂载数据库或 Core 密钥。运行 DSN 主机名使用 MYSQL_SAN，端口 **13306**、tls=true。在 CORE_DIR 提供完整 trust-bundle.pem（含 MySQL 和应用其他依赖信任根）。CORE_DIR、CONSOLE_DIR 各自只存对应运行密钥与证书，文件名与 env 一致。Console 的 BASE_URL 指向经过正常 HTTPS 验证的 Core 入口。镜像须支持 AUTHOVA_VALKEY_EPOCH_FILE。
4. EPOCH_DIR 下预创 core 和 console 两个独立持久路径，各自 0700、属主 10001:10001，不共用不同站点或副本的目录。不得单文件 bind、清空或用历史副本覆盖。所有 Console 一起启用代次绑定。首次启用及 Valkey 换主都会要求重新登录。
5. 给 Compose 提供下列**路径和镜像引用**变量。config 只用 --quiet，避免展开私密配置。模板仅对宿主回环开放 Core 与 Console，使用已有受信反代接入，禁止公开转发监控、缓存和数据库端口。

```sh
build_dir=$(mktemp -d)
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o "$build_dir/authova-router" ./cmd/authova-router
docker build -f deploy/ha/Dockerfile -t authova-router:local "$build_dir"
```

```dotenv
CORE_IMAGE=registry.example/core@sha256:<core-digest>
CONSOLE_IMAGE=registry.example/console@sha256:<console-digest>
ROUTER_IMAGE=registry.example/router@sha256:<router-digest>
CORE_ENV=/srv/authova/core.env
CONSOLE_ENV=/srv/authova/console.env
CORE_DIR=/srv/authova/core-only
CONSOLE_DIR=/srv/authova/console-only
ROUTER_DIR=/srv/authova/observers
EPOCH_DIR=/srv/authova/state
MYSQL_SAN=writer.db.internal
VALKEY_SAN=cache.internal
CORE_PORT=18080
CONSOLE_PORT=18090
```

```sh
docker compose --env-file /srv/authova/ha.env -p authova-zone-a -f deploy/ha/compose.yaml config --quiet
# 完成同 schema、连接预算、备份与变更审核后，单域执行
docker compose --env-file /srv/authova/ha.env -p authova-zone-a -f deploy/ha/compose.yaml up -d --no-build
```

本模板由 mysql-router 持有 Core/Worker 网络命名空间，由 console-cache-router 持有 Console 网络命名空间。更新持有者时必须先摘除此域的流量、排空，再成组重建所有共享该命名空间的容器。单域核三条代理 readyz、各应用就绪、真实合成登录/退出、限流与业务读写，再逐域滚动。禁止单独重建锚点后继续向旧命名空间发流量。回退时同样成组切回已校验的同 schema 版本，保留代次文件和业务新写，禁止用旧快照覆盖现库。

### 监控与恢复

- [monitoring.yaml](monitoring.yaml) 供同网络命名空间的采集器使用。Console 侧只保留 19379，role 改为 console。外发标签应另含 deployment 和 replica。每条代理独立暴露 /metrics 和 /readyz，只有确认写主时返回 200，否则 503。告警规则在 [authova-alerts.yaml](../observability/authova-alerts.yaml)。本地检查用 `sh deploy/ha/check-template.sh` 和 `PROMTOOL_IMAGE=<本地Prometheus镜像> sh deploy/ha/check-alerts.sh`。
- 查看 authova_router_state。insufficient_votes 检查三个投票节点、证书、ACL 和连通；unconfirmed_writer 检查主 UUID、成员视图或选举代次是否一致；role_unconfirmed 检查实际 ROLE 和副本同步；timeout/expired 检查节点延迟、宿主调度和探针。epoch_unavailable 先摘流、检查持久目录、权限和高水位，禁止清空文件或回退代次强行恢复。
- writer_changes_total 表示确认的写主身份变化，同一主短暂失联不会增加。last_recovery_seconds 只计本代理观察到的不可用区间，启动前及应用层失败时间不计。用 probe_clients_total 观察 Valkey 客户端构建次数，不能当 TCP 握手计数。容量拒绝看 capacity_rejections_total，先查池与连接泄漏。代理拒绝或写结果未知时，先按业务幂等键读回，不自动重放。
- 故障时先保多数域，旧主隔离后再补副本。MySQL 核 GTID 子集、复制组唯一主、归队成员只读及追平，禁止在故障节点重新 bootstrap。Valkey 旧主按已确认的新主配置为副本后再归队，验证复制链路、代次和受控读写，再恢复流量。若异步复制缺失最近撤销记录，保持隔离并核身份和操作账本。
- 网络分区恢复后，按原节点地址和身份核多数票、检查选主次数和错误率，先做合成验证再逐域恢复。不要从单机演练推断跨机无损或固定 RTO。

### 连接预算和计划退出

两份路由配置都可用 `Policy`。缺省或零值使用下表中的程序默认值，启动时拒绝越界组合。两份示例显式采用 400 ms 探测间隔、330 ms 轮次超时和 1200 ms 租约，适合低延迟私网。MySQL 单次拨号上限为轮次的三分之二且不超过 500 ms。每秒探测次数约为缺省值的 2.5 倍，跨区使用前须实测探针尾延迟，避免正常网络抖动导致摘流。

| 字段 | 默认 | 范围与约束 |
| --- | ---: | --- |
| MaxConnections | 512 | 1–4096，计入正在拨号的连接。按同域所有连接池和滚动重叠量核算 |
| ProbeIntervalMS | 1000 | 250–2000 |
| ProbeTimeoutMS | 850 | 至少 100，严格小于探测间隔 |
| LeaseMS | 2500 | 严格大于间隔加超时，不超过 2500 |
| DrainMS | 15000 | 100–30000，短于模板的 45 秒退出期限 |

SIGTERM / SIGINT 时代理关闭新连接入口，readyz 变为 503，既有连接可在预算内收尾。此时仍持续探测，失去多数、写主变更或租约到期会立即断流。调用方须自行核对结果未知的写操作。每域更新前仍需先摘流。先用 `make test-ha-template` 对隔离部署做一次成组重建，绝不指向已有数据卷。

### 选主窗口内的控制台行为

多数确认前代理继续拒绝转发。控制台应用列表、仪表盘、账号只读视图仅对明确的 HTTP 503 且错误码为 `dependency_unavailable` 自动重新读取。最多等待七次，逐步退避并添加抖动，包含请求耗时的总预算 25 秒。切换登录身份或页面取消时终止等待。身份认证、写请求、无响应、未知提交结果以及权限拒绝均不按此规则重发。Valkey 换代后仍须重新登录。

`make test-auto-failover-browser` 记录真实切主读失败数，另在浏览器注入一次明确的依赖错误并从真实 BFF 恢复读取。浏览器注入与底层切主分开判定，不能用界面恢复推算后端零失败。执行前先构建当前控制台静态文件。

### 切换耗时核对

为各复制成员保留稳定的私网地址。成员消失时，剩余节点仍须能识别其原地址。演练固定了复制组通信地址，TLS 客户端仍校验证书。分别看存活成员首次报告旧主不可达、旧主移出、新主在线、路由实读成功及浏览器恢复。轮询可能跳过短暂的中间状态，缺行不代表该状态从未发生。不能通过降低法定多数要求或放行未知主库缩短等待。浏览器只对已选择的只读视图在收到明确的依赖不可用后进行有限次重试，25 秒总时限包含响应时间。写入和登录动作不自动重放。

### 可选的 MySQL 8.4 快速选主配置

[mysql-fast-failover.cnf](mysql-fast-failover.cnf) 仅供低延迟、稳定网络上的三节点单主复制组评估。它属于上游 MySQL 的 mysqld 配置，Authova 的路由容器不会自动安装或修改数据库参数。独立单机 MySQL 无法用此配置实现选主。

- 设定 `group_replication_member_expel_timeout=0` 后，成员仍先经过约 5 秒的初始故障检测，随后可以立即进入驱逐。详见 [MySQL 8.4 故障驱逐说明](https://dev.mysql.com/doc/refman/8.4/en/group-replication-responses-failure-expel.html)。8.4.11 的[故障处理线程](https://github.com/mysql/mysql-server/blob/mysql-8.4.11/plugin/group_replication/libmysqlgcs/src/bindings/xcom/gcs_xcom_control_interface.cc#L2076-L2210)在收到可疑成员通知后检查到期条件，未到期时还可能等待下一次周期唤醒。额外宽限配置值不等于切主耗时上限。
- 代价是长网络抖动、磁盘卡顿或虚拟机暂停更易引起驱逐和副本重入。先检查各域最长停顿、成员驱逐频率和恢复能力。在网络不稳定或需要额外宽限时保留原值。两秒暂停用例不能证明更长停顿安全。
- 启用前由 DB 运维记录每台节点的实际值与持久配置来源，先在同版本隔离组验证，再按维护流程对每个投票成员应用一致设置。保留 GTID、TLS、单主、旧主隔离、BEFORE_ON_PRIMARY_FAILOVER 及现有多数派判定。禁止给应用增加管理权限或让路由强制提主。
- 在每个节点读回下列值。只有插件启用、三节点都在线且视图相同、一主两从、只有主可写、超时与一致性参数全部符合时才接流量。发生误驱逐时按受管变更流程恢复逐节点保存的原配置及实际值，等原成员安全追平、恢复多数派后再接流量。禁止在失去多数派时自动重组。

```sql
SELECT @@GLOBAL.group_replication_member_expel_timeout,
       @@GLOBAL.group_replication_consistency,
       @@GLOBAL.group_replication_single_primary_mode,
       @@GLOBAL.super_read_only;
SELECT MEMBER_STATE, MEMBER_ROLE, COUNT(*) FROM performance_schema.replication_group_members
GROUP BY MEMBER_STATE, MEMBER_ROLE;
```

验证用 `make test-mysql-failover-slo`。门限从发出强停命令前起算，到首次经 TLS 路由单次写入并校验累计值结束。两次均须在 15 秒内完成。不要在业务组上执行故障注入。
