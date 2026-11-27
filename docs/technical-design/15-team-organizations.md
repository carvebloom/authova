# 团队组织与管理 RP 增量契约

状态：新增需求的实施设计及未集成领域规则；组织功能尚未上线。2026-11-28。
源码基线：`6c151dad622b26eaf9ab76453ec6930c0ca3a890`。
本需求扩展 13-v1-scope 的组织排除范围；既有版本的能力声明和历史验收不改变。

## 当前确证能力

当前没有 Organization / OrganizationMember 聚合、表、管理 API 或组织 claim。
不能执行正式组织创建，也不能用成功创建 App 作为组织创建回执。
`internal/domain/model.go` 的 Scope、User、Session 和管理授权以 App 为边界；
`internal/ent/schema/user.go` 明确物理身份为 `(app_id, id)`。
每个 App 有独立 `/a/<app_key>` issuer、签名密钥、用户、凭据及会话。
一个 App 可以有多个 OAuth Client，各 Client 的 redirect、scope、audience 与 secret 独立。
`internal/domain/agent.go` 明确 `tenant_id` 是外部业务标识，不是组织模型。
平台 operator 和 App owner/admin/auditor 只承担 Authova 管理权限。
当前没有组织成员证明，不得把这些权限翻译为 Hopcue 管理员。
本次核查只读 Git 源码及 Hopcue 指定公开合同，未查询或修改在线身份目录。

## 新组织模型的实施边界

建立真正独立的 Organization、OrganizationMember 和 MemberClientAdmission 持久化聚合，
不是 App 别名、slug 前缀、外部 tenant_id 或 caller 自报的 organization_id。
组织具有自己的不可变 ID、唯一 slug、名称、状态、版本和审计生命周期。
本轮唯一目标组织 slug/name 为 `carvebloom`，用途为开发和运营团队的管理入口。
未来业务用户组织独立创建，不自动继承 carvebloom 成员或授权。

组织绑定一个新的专属身份域 App（实现上复用现有认证、密钥和会话边界），
真实 Organization 行和其身份域 App 行分别存在、具有不同 ID，关联不可隐式改绑。
同一团队的多个项目管理 RP 使用这个身份域内彼此独立的 Client；
不能给每个项目再建彼此无关的团队用户池后声称已实现共同团队身份。
现有未绑定组织的 App、issuer、sub、密钥和会话保持原语义，不自动收养或迁移。
TEST 和正式为各自部署中的独立组织/身份域和 Client；正式成员/secret 不复制到 TEST。

组织成员必须精确引用该专属 App 的普通 User；同邮箱不关联、不合并，
跨 App 用户、platform operator、App admin grant 均不能隐式成为成员。
组织目录角色限定 owner/admin/member，负责组织目录与 RP 准入管理，
不编码 Hopcue 的 viewer/operator/admin，也不授通用业务资源权限。
组织激活前必须绑定经明确授权的首位普通成员 owner；未绑定时只允许待引导状态，
所有管理 RP 登录默认拒绝。不得采用 first-login-wins 或把平台创建者自动变成员。
成员添加/移除、角色变更、组织停用及 RP 准入变更均须近期管理认证、
事务内身份与权限复核、版本 CAS、审计及未知提交不自动重放。
激活后不得移除、禁用或降级最后一位可用组织 owner。

MemberClientAdmission 是指定组织成员到指定 Client 的显式准入，默认无准入。
认证成功、组织成员状态有效、组织有效、Client 有效以及该 RP 准入有效全部满足，
才能产生该 RP 的授权码；兑换和刷新同样从主库复核，防止在途撤权绕过。
新组织域不接受 client_credentials/Agent 凭据代替普通团队成员。
未邀请/未批准注册不产生有效组织成员；普通注册成功不等于获得 RP 准入。

为 RP 提供可验证的组织绑定须由 Authova 在新组织域的签名 ID token 中输出
真实组织 ID，发行时绑定精确 Client、User 和已通过的成员/准入版本。
最终 claim 与 API 字段从 Proto 契约生成并经兼容测试发布；当前没有已发布字段名，
消费方不得先接受任意 org claim 或自填组织 ID。当该层未部署时准入保持 REQUIRED。
离线 token 与本地 RP session 不会因成员撤销即时消失；发行 TTL 和 RP 本地最大
session 必须共同限定此窗口。Hopcue 当前选择不做在线内省，不得声称即时全局撤权。

## Hopcue 已收敛合同

| 字段 | TEST | 正式 |
| --- | --- | --- |
| origin | https://hopcue-admin.lab.localhost | https://hopcue-admin.carvebloom.localhost |
| 唯一 redirect | https://hopcue-admin.lab.localhost/auth/callback | https://hopcue-admin.carvebloom.localhost/auth/callback |
| Client allowed_audiences 唯一值 | https://hopcue-admin.lab.localhost/api/admin | https://hopcue-admin.carvebloom.localhost/api/admin |

这是待合法开通的输入，不是 route、App、Client 或 secret 已创建的证明。
Hopcue 上游非秘密合同 `docs/admin-management-contract-v1.json` 的受信输入摘要为
`8b0cb56e682234f618e7a8015fdbe47070addc4237fe40dc0f4d2734c618ce8d`；
后续两 URI 的收敛以双方本次明确消息为依据，不把旧文件摘要当新文件摘要。

每环境一个独立 confidential BFF Client，auth method `client_secret_basic`，
唯一 grant `authorization_code`，response `code`，PKCE S256、state、nonce 必须。
只允许 `openid profile`，不发 offline_access/refresh_token/client_credentials，
无 management audience、introspection 或 Agent 权限。
ID token audience 是实际 public client_id，不是上述 access-token audience。
当前普通 Client 的 resource 参数不支持 RFC 8707 资源选择；
`internal/protocol/storage.go` 对非 Agent 的非空 resource 拒绝，
故 authorize 省略 resource，唯一 access audience 取已注册 allowed_audiences。
即使返回 access token，也只留 BFF，不能授予 MQTT CONNECT/设备 ACL 权限。

issuer 只能使用新组织专属身份域 App 实际 readback 返回的精确值。
Hopcue 校验签名 RS256、exact issuer、ID token 单 Client audience、state/nonce/time，
并验证真实组织绑定；本地人的唯一键是 `(issuer, sub)`。
有效组织成员且有 RP 准入只代表可进入该管理 RP，业务角色仍由 Hopcue 本地授权。
首个本地 admin 必须精确批准 issuer/sub，不接受 Authova 管理角色或邮箱推导。
BFF 本地 session 上限为 `min(ID token exp, login time + 30 minutes)`；到期重新交互登录。
`POST /auth/logout` 要求 exact Origin 与 CSRF，只清本地状态，并按实际能力撤销，
不登记为 OAuth redirect，不宣称支持 end_session_endpoint 或全局 SSO 注销。
测试/正式 Client secret 走独立 owner-only EXCL0600 受控文件 ref，
不发聊天、CI、前端、设备配置或管理 cookie。

## 实施和验收顺序

1. 从 Proto 起新增组织/成员/准入契约，冻结错误、游标、CAS 与创建幂等语义；
   domain/application 与 PG/MySQL 审定增量迁移一起实现，不直接 SQL 插入线上组织。
2. 实现组织身份域的登录/授权码/兑换/刷新准入校验与签名绑定；
   组织 owner 权限与 App/平台管理权限保持分离，不扩大已有主体授权。
3. 针对真实双数据库验证跨组织/跨 Client 拒绝、撤权并发、最后 owner、
   幂等冲突和 commit unknown；真实 codeflow 验证有效成员、有成员无准入、
   非成员、禁用成员/组织/Client 以及旧 App 完整兼容。
4. 新制品经完整 CI、隔离同镜像验收和正常正式准入后才开放组织管理入口。
   不因本需求重放 #23/#29、改当前控制指针或修改在线认证表。
5. 通过正式管理 API 精确查重/create/readback carvebloom；团队普通成员由 Root
   收敛明确名单和首 owner，不借既有项目验收账号或 operator。随后按以上精确
   callbacks 分环境创建 Client、配置成员准入，并私密交付各自 secret。
6. Hopcue 负责组织绑定和本地权限的真实正负向 codeflow；
   Authova owner 与 Hopcue owner 分别提供自身实际 scope 回执。

当前完成的是源码事实核查和增量契约，非组织功能实现、迁移、发布或成员授权。
当前组织 ID / 专属 issuer / public client_id 均未发行；route 未由本方建立。

## 领域规则阶段记录（非组织功能验收）

`internal/domain/organization.go` 已定义彼此独立的组织、App 用户成员和成员 RP 准入，
并实现一致主库快照上的纯准入规则。只返回精确身份及版本，不输出业务角色。
它尚未绑定数据库、管理 API、OIDC 事务或 JWT，不是可对外消费的 admission verifier。
调用方获取新鲜一致快照、和撤权串行化的责任尚未实现，不能靠 pure policy 声称解决并发撤权。

真实命令（本机 Darwin arm64，Go 1.27.4，GOTOOLCHAIN=local、GOPROXY=off、Go 串行）：
`go test -count=1 ./internal/domain` 退出 0（包用时 0.981s）。
本用例验证有效组织 owner/admin/member 得到同一种非业务授权绑定，以及跨组织、
跨 App、同邮箱不同 sub、不同 RP、系统/机器 Client、未引导或禁用组织、
禁用用户/成员/Client、无 RP 准入、已撤准入及缺失版本均拒绝，拒绝返回零决策。
`make test-discover` 退出 0，新增用例被既有 unit 选集发现；发现不冒充执行全选集。
未启动任何 DB、网络或服务；未发行组织、成员、client 或签名证明。
Hopcue 的 nil AdmissionVerifier => 503 保持 REQUIRED，直到剩余发行和真实流程验收完成。
