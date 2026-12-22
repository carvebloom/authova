# 登录流程与数据库映射

当前 MySQL schema v8 的结构以 `internal/migrations/sql/mysql` 和迁移执行器为准。下列流程图保留首版用例示例，运行资格以具体测试回执为准。

## 运行关系

```mermaid
flowchart LR
  Browser[浏览器] --> Console[Console UI + Go BFF]
  Console -->|管理 HTTP API| Core[Go Core]
  Browser --> RP[业务 RP / 双 App Demo]
  RP -->|OIDC / 内省| Core
  Browser --> Login[Core 默认登录页面]
  Login --> App[application 用例]
  Core --> App
  App --> Ports[绑定 App 的事务 ports]
  Ports --> SQL[MySQL adapter]
  SQL --> DB[(一个事实数据库)]
  Worker[独立 outbox worker] --> DB
  Worker --> Provider[SMTP / HTTPS SMS adapter]
  Core --> Valkey[(Valkey 限流)]
  Console --> Valkey
```

Core、Console 和 Contracts 在同一仓库中维护。Core 的 UI、协议和 application 在同一运行时；worker 可独立扩容。Console 没有 DB 凭据，替换它只需遵守管理 API。更换数据库是实现和数据迁移工作，不能承诺改一个 DSN 即完成迁移。

## Code + PKCE 登录

```mermaid
sequenceDiagram
  participant B as 浏览器
  participant R as RP 服务端
  participant C as Core
  participant D as 主库
  B->>R: 登录当前 App
  R->>R: 保存 state/nonce/verifier
  R-->>B: 授权入口与 S256 challenge
  B->>C: authorize / 默认页面
  C->>D: 校验 App/Client/redirect/scope，创建 flow
  B->>C: 凭据或验证码、MFA、确认授权
  C->>D: 原子验证/会话/consent/code
  C-->>B: 跳转到注册的 RP callback
  B->>R: code + state
  R->>C: token + verifier
  C->>D: 作用域事务，锁 code，校验并消费
  C->>D: Token/family/refresh 状态提交
  C-->>R: 提交成功后返回 ID/access/refresh
  R->>R: issuer/aud/nonce/at_hash 验证
  R-->>B: HttpOnly RP Cookie
```

Email/Phone challenge 与加密 outbox 同事务；错误计数和已消费状态在确定拒绝时保留。外部 OIDC 使用独立 state/nonce/PKCE，验证 ID token 后读取 UserInfo并核对同一 subject；外部账户按 App+Connection+subject 建身份，不因同邮箱自动合并。

## Refresh 与撤销

```mermaid
flowchart TD
  Request[refresh 请求] --> Check[先验证 App 与 Client 凭据]
  Check --> Lock[锁 refresh family 与 token]
  Lock --> Valid{本 generation 未使用且状态有效?}
  Valid -->|是| Rotate[标记已用并创建下一 generation]
  Rotate --> Commit[事务提交后响应新令牌]
  Valid -->|确认旧 token 重用| Revoke[撤销整个 family]
  Revoke --> Deny[提交撤销后返回 invalid_grant]
  Lock -->|数据库失败| Error[回滚 / 返回 503]
```

Client 不匹配不能撤销别的 family。内省从一个主库新快照读取 App、请求 Client、Token、User、Session、family；只缓存路由/公钥，不缓存 active/管理角色。离线 JWT 验证的撤销窗口由 TTL、时钟容差和资源端缓存决定。

## 物理表映射

38 张产品表中 32 张由 Ent 映射，6 张只用显式 SQL。另有 3 张迁移账表，独立空库正常迁移后共 41 张。表数量随功能变化，新增表需要说明数据来源、作用域、热路径索引与清理时机，并更新物理映射测试。

| 组 | 表 | 热事实和隔离 |
| --- | --- | --- |
| 平台 | apps | 唯一 app_key/slug、独立 immutable issuer、status/config_version |
| 平台管理 | operators, management_sessions, platform_idempotency | 独立 operator，不是 App User；会话摘要/当前角色/到期与创建幂等 |
| 身份 | users, identifiers | `(app_id,id)` 主键；`(app_id,kind,digest)` 唯一标识；status/epoch 为类型列 |
| Client | clients | App 内 client_id 唯一；kind/introspection 元数据约束；秘密密文 |
| 固定管理 | admin_grants | 角色授权按应用隔离。LockOwners 锁定 apps 行 |
| 登录态 | sessions, flows, challenges, codes | App 复合 FK；会话 epoch、挑战/code到期及一次性消费 |
| 令牌 | access_tokens, refresh_families, refresh_tokens | Token/family/session/Client 的同 App 外键；代次锁与重用撤销 |
| 外部身份 | connections, external_identities | App+Connection+subject_digest 唯一；不跨 App/email 合并 |
| 授权确认 | oauth_consents | App+User+Client；范围确认，不是业务权限引擎 |
| 签名 | signing_keys | 至多一个 current；正常旧公钥退休窗口；私钥加密 |
| 审计/异步 | audit_events, outbox, idempotency | 事务审计、加密投递 payload、领取租约/attempt fencing、请求幂等 |
| Passkey | passkeys, passkey_ceremonies | 长期凭据和一次性仪式分别管理 |
| Agent | agents, agent_installations, agent_grants, agent_tokens | 核对安装、授权、租户及版本，绑定访问令牌 |
| 组织 | organizations, organization_members, organization_client_admissions, organization_tokens | 成员和客户端准入独立，令牌绑定签发时的版本 |
| 投递调度 | outbox_dispatch | 每个应用的领取时机与锁，独立于各消息的重试和租约 |
| 运营投影 | ops_events | 一条审计可关联多个用户，按用户检索，随审计行级联清理。账号筛选列在 users，审计检索摘要在 audit_events |
| 统计 | ops_counts, ops_activity | 分片汇总和用户每日活动；活动明细滚动清理，历史汇总单独保留 |
| 治理 | operation_rules, operation_work | 权限规则和有状态的审批、异步工作项分别管理 |
| 迁移 | authova_schema, authova_migration_history, authova_atlas_revisions | 启动版本与 dirty 状态、逐版本校验和、Atlas 语句进度 |

MySQL 使用 binary collation、应用范围条件和复合外键。平台 bootstrap、operator 与公开应用路由单独处理。令牌内省与完整令牌读取共用有效性条件，Agent、组织附加检查在同一条 SQL 内按主库事实执行。复用预编译语句不会缓存授权结论。

敏感字段采用按 App/用途绑定的 AES-GCM；索引使用用途分离 HMAC。内部持久化 gob 与公开 JSON DTO 分开，字段 `json:"-"` 不会把私有持久化字段丢掉。变更 gob 字段/类型需要兼容迁移；它不是第三方读库协议。

## 读取成本与事务边界

- 用户目录按时间和 ID 组合游标翻页，使用专用的 `directory_payload`。旧管理列表保留 ID 游标及脱敏联系方式，按标识符精确查询沿用登录的规范化规则。项目授权游标只在当前应用、用户内有效。
- 平台管理通道每批最多 20 个应用。MySQL 在同一个可重复读快照中读取应用、计数、有效会话数和每应用最近 6 条审计。快照提交后另开只读事务复核管理会话、操作者与角色。权限变化或取消请求时丢弃结果。应用级请求仍走原有资源限额。跨批没有全局快照保证。
- 后台报告按批持有组织目录共享锁，可和授权码兑换并行。组织变更仍需排他锁。任务领取、进度与统计写入保持同一事务，提交仍校验任务版本。
- 批量停用用户或要求重设密码时，首次触发 Owner 检查才查询受影响组织的有效 Owner 数量。停用会依次扣减本次事务的剩余人数，重设密码不改变计数。涉及最后一名有效 Owner 时整批回滚。
- 离线身份恢复需要预先停止入口及其他写入方。用户、客户端、登录流程及会话按应用与 ID 顺序读取，每页上限 100，页内锁定到事务结束。管理会话按平台作用域独立处理。加密记录按行解码校验并重新封存。刷新令牌族、组织成员和客户端准入只批量更新已锁定的 ID，已处理的行不重复递增版本。只有提交成功才更新计数和游标。失败时保留应用隔离状态，提交结果未知时禁止自动重放。

回归入口为 `TestIdentityRecoveryLifecycle`、`TestDashboardBatch`、`TestSyntheticDirectoryProjection`、`TestSharedRealmIsolation` 和 `TestOrganizationOwnerBatchMySQL`。在独立 MySQL 测试库设置 `AUTHOVA_TEST_DIRECTORY_SCALE=100000` 可验证 10 万条合成用户目录和 500 个应用的两条报表路径。报表断言逐项结果与事务次数，耗时只作观察。

## API 与替换契约

正式管理定义在 Contracts `openapi/v1/management.yaml`。标准协议由每个 App 的 Discovery 描述。管理写操作在当前角色事务中完成，App/Client 用 config_version 防止覆盖，创建用 Idempotency-Key；网络/提交未知不能盲重试。Console BFF 仅转发并保管凭据，不重新实现 Core 权限。

邮件/短信使用真实 Sender 端口，SQL 是真实 Store 端口，OIDC 是真实连接配置。新供应商、数据库或身份协议须带领域语义和同套 conformance，再讨论替换成本。
