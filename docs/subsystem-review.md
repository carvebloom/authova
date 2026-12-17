# 子系统边界与扩展检查

本次审查针对本地 MySQL 版本。表中列出代码已有的能力和下一次扩展时需保护的约束。源码检查不能证明实际吞吐量、外部供应商可用性或部署环境的恢复能力。

| 子系统 | 当前职责与入口 | 扩展限制与验收重点 |
| --- | --- | --- |
| 账号与登录 | `application` 下的 Accounts、Authentication、Passkeys 管理账号状态、凭据和登录流程 | 新登录方式需覆盖注册、绑定、解绑后剩余登录能力、封禁、恢复和并发撤销。自助操作仍有部分直接挂在 Service 上 |
| 会话与 OAuth/OIDC | Sessions 管理会话生命周期，`protocol` 负责授权码、令牌和协议，`transport` 适配请求 | 新 grant 需检查接收方、时限、单次消费、轮换和撤销。已有离线令牌与消费方本地会话有各自的有效期 |
| 组织、项目与 Agent | Organizations、Agents 管理成员准入、人对代理的委托与范围 | 组织成员身份不自动授予业务系统角色。增加权限维度时须同时验证跨 App 拒绝、成员退出及旧委托失效 |
| 管理与恢复 | Platform、Recovery 及管理事务处理操作员、受保护变更和恢复 | 邀请和自助操作仍有部分共用主 Service。逐个用例收窄依赖，保留事务内鉴权、版本检查和审计 |
| OAuth 客户端与签名密钥 | Clients 负责注册、更新、密钥宽限和撤销，Signing 负责生成、轮换和撤销签名密钥 | 创建结果只在事务成功后返回。常规读和锁定读均核对客户端行归属，主库内省另核请求方 App 与客户端 ID。密钥轮换需验证代际和跨副本生效 |
| 第三方身份源 | Connections 管理配置写入，Authentication 消费连接，`federation` 实现具体协议 | 每 App 最多 100 条，停用也计数。管理列表一次读全，查询接口另有游标。新增提供方须同步类型、固定发行方、凭据形状、回调与 UI |
| MySQL 与迁移 | `ports` 定义能力，`storage/sqlstore` 持有事务和加密，`schemaplan` 规划，`migrations` 执行 | 规划与执行分离。扩展密文模型时同时核对记录类型、App 和行标识，覆盖旧记录解码与错误拒绝 |
| 查询、报表与审计 | `queries.go` 提供受限读模型，Reporting 负责批次，操作审计与变更同事务 | 目录分页与异步报表需分别验证高基数、深页、热点 App、积压与重启恢复。小型夹具不提供千万用户容量结论 |
| 通知与后台任务 | `delivery` 经队列端口发送，独立 Worker 或本地 all 同时调度报表和封禁到期 | 当前为至少一次投递，SMTP 已接受后断开仍可能重试。新增适配器需验证幂等、超时、租约和确认失败 |
| 控制台 | Console BFF 调管理 API，React 功能页通过应用上下文和异步读回显示状态 | 应用、连接、策略是三次读取。全部读回成功才展示可见性，仍可能发生跨请求并发变更。需要严格一致时应由服务端提供同事务快照 |
| SDK、CLI 与 MCP | `sdk/login` 消费登录协议，`contracts` 维护派生客户端与受限查询工具 | 修改协议先改权威定义并重新生成，再跑契约组合。SDK 不依赖 Core 存储或私有服务 |
| 配置、资源与观测 | `cmd/authova` 装配运行依赖，`endpoint` 校验地址形状，`resource` 管配额，诊断与指标独立 | 地址校验不能替代拨号检查。启动并发任务前完成依赖装配，停止时先取消并等待任务，再关闭共享资源 |

## 变更时怎样验证

- `make quality-code` 核对依赖方向、事务能力、函数长度与复杂度。新增 internal、console/internal 或 sdk 手写包需要进入已登记层。生成代码检查导入，函数预算只检查手写代码。
- `make check` 运行格式、vet 和 Go 竞态测试。缺专用数据库时有条件跳过的测试需另用隔离 MySQL 执行。
- 连接相关改动重点运行 `TestIdentityConnections` 与 `TestAlipayConnectionLifecycle`，其中并发配额用例覆盖跨应用隔离、停用项计数、末位争用和提交后读回。
- 物理模型改动另跑 `TestEntPhysicalMapping`、`TestAtlasPlanning` 和 `TestAtlasProposedUpgrade`，只用可销毁的 MySQL 实例。
- 控制台改动运行 typecheck、lint、格式检查、`make test-web` 和构建。涉及登录和授权的发布还要在实际浏览器验证真实身份流及撤销边界。
