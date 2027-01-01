# Authova 测试与质量入口

维护者：Authova 项目负责人；任务 `org-project-testing-v1-adoption`。
本文件登记测试合同，不代表产品已部署或本次测试已通过。

## 固定规范与接入状态

遵循组织测试规范 v1.0.0，已精确安装器林 `engineering/project-testing@1.0.0`。
本仓安装副本位于 `.agents/skills/project-testing/`，由官方 CLI 管理；项目运行不依赖 sibling 文件或 Skill 目录存在。
源冻结资料为组织 `Workbench/docs/testing-policy/v1/` 的 POLICY、RESEARCH、ADOPTION 和 PROJECT-TESTING.template。

- release-manifest.json SHA256：`8692da6e7cd0f110df8a023dff209074bc68ce4ea8f3b297be65983f4e4e2e46`。
- POLICY.md SHA256：`4862382b5054b23ba6c3e6a93d73880284020c3484a4f18b9d8ca064a679bcba`。
- 本轮已核 manifest 的 13 项来源；这不是器林 registry artifact digest。
- canonical 已正式发布 `engineering/project-testing@1.0.0`，artifact SHA256：
  `090ea71a804eed82cad2b94f62ed2a3bf70653d29dfb0d976b1cd682f17a5c36`。
  已只读核对发布回执 `Workbench/kitarbor/docs/evidence/project-testing-v1-canonical-release.json`，
  文件 SHA256 `564aac6ded194300a32b9996c6427517032335c72cef4bcb5cdb5ef86a73f46c`。
  回执范围为 canonical 发布/字节回读，不包含本项目安装。
- 本仓精确安装、完整性核验、offline doctor、history committed 和安装后显式读取：**PASS**。
  原 manager `/Users/chenhuanxiang/Workbench/.kitarbor-local-coordination`、target `authova-project-lead-v1` 复用，无 target add。
  实际计划 `op-914a87e24165d17d3dfd88e4`，CAS plan digest
  `303ad4f834960171fa9f772923fb43f27a09db966b314023fe0bee29844e74f7`；不与 artifact digest 混用。
  17 个发布文件的 hash/size/mode 与 canonical 回执逐项一致，另有 1 份 CLI 安装 receipt。
  `local list --target authova-project-lead-v1 --verify --json` 完整性 unchanged、无 findings；
  使用真实 ENTRY_ID 的 `local inspect` 仅核来源/version（其 integrity=not_checked，不能当完整性证明）；
  `doctor --offline --target authova-project-lead-v1 --json` native 0，history 为 committed。
  remote named doctor 未实现，本轮没有调用。
- 已显式读取本仓安装的 `SKILL.md`、`references/docs/testing-policy/v1/POLICY.md` 全文
  （含 §1.1、§3.1–3.3）、`ADOPTION.md` 和 `PROJECT-TESTING.template.md`。
  原 AGENTS/marker 完整 bytes/mode、原 target 和既有 profile-install history 均不变；没有改旧 immutable profile。
  来源、ENTRY_ID、各命令退出与保原证据见 [本仓安装回执](docs/testing-install-v1.json)。
  安装阶段仅执行获授权的 canonical HTTPS CLI 读取与本地安装，不执行产品行为测试。

按规范 §1.1 选择最小充分集合：先查相邻覆盖，用行为断言保护真实风险。
不机械测 getter、纯透传、静态文案或实现文本，不设统一覆盖率目标，不批量删测/改名。
Go 错误 v1.0.1 和 MySQL 优先的更严格规则继续适用，分别见
[错误映射](docs/go-error-handling.md)、[数据库合同](docs/mysql-first.md)。

## 所有者、目录和发现

只有根 `go.mod` 一个自有 Go module：`github.com/carvebloom/authova`。
`console`、`contracts` **同属这个 module**；根 `go test ./...` 包含它们的 Go 包。
`build-all` 只构建 Core、BFF、Query CLI 三个产物，不能代替这些包的测试。

| 所属范围 | 实际发现与可见性 |
| --- | --- |
| `internal/integration/account_operations_test.go` | `TestAccountOperations` 覆盖汇总、批量回滚、会话失效、申诉并发、密码限制和调度解封，使用隔离数据库及单独的调度时钟 |
| `sdk/login/` | Go 登录 SDK，浏览器绑定与回调输入归 unit，真实签名交换随 `TestTeamInvitationAndSDK` 归 database |
| `cmd/`、`internal/` | Go 同目录 `*_test.go`；领域/用例、存储、协议、传输与 Worker。跨包真实集成位于 `internal/integration` |
| `console/cmd/`、`console/internal/` | BFF、会话/CSRF/代理与 TLS 配置；不接触 Core DB/主密钥 |
| `contracts/{sdk,mcpquery,cmd,examples}/` | SDK wire、Agent/Query、编译 CLI 与 MCP；不通过导入服务端 internal 绕过公共合同 |
| `console/web/src/` | Vitest 显式 include `src/**/*.test.{ts,tsx}`，jsdom + `src/test/setup.ts`；源码旁放测试 |
| `tests/e2e/` | 根 Playwright `testDir`，`*.spec.ts`；不会被 Console Vitest 重复发现 |
| `scripts/tests/` | `make test-python`（unittest discover，pattern=`test_*.py`）；新增脚本回归自动进入 CI |

现有 Go 测试均为同包测试，可直接验证未导出状态/错误；以后可按公开行为选同目录
`package foo_test`，其可见性由 package 声明决定，不由文件名决定。
不为测试导出生产函数，不用 unsafe/反射/go:linkname 绕过边界。
跨目录同名 package 不是同一包。helper 优先保留在使用它的 `_test.go`，
跨文件 fixture 如 `internal/integration/core_test.go` 保留，不新增通用 testkit。
生成的 `internal/ent`、Proto、SDK 生成代码用生成一致性和消费者行为覆盖；不逐实体补机械测试。
第三方依赖、node_modules、vendor、dist、归档和私有运行输出不纳入自有发现。

唯一特殊 Go 标签是 `contractcombo`，3 个文件/3 个顶层用例，
由 `make contract-combination` 显式运行；普通 Go profile 不假称包含它。
组合验证默认且仅接受 mysql，要求三个消费者执行完成。
没有新增 build tag 或全库重命名。当前无平台专用测试后缀；目标 CI 为 Linux，
其他 OS/架构的 Go 编译/执行、race 支持另行核验。
Python 的 `scripts/tests/go-errors.py` 是启动真实 DB 的 **runner**，不是 discover 测试文件；
旧 `*_test.py` 若未来出现必须单独登记，不能假定 `test_*.py` 会发现。

### 静态盘点（2026-11-13，不是 runner PASS）

基线 `55484837ca46998fab9c99ee56f2f0d548ba25ef`：130 个 Go 测试文件，32 个含测试包；
词法发现 240 个非 contractcombo 顶层 Test，另 3 个 tagged Test。
以下为该历史基线，当前用例以 `make test-discover` 为准。Console Web 的 33 个文件、Playwright 的 4 个文件在改造前后相同。

新增 `scripts/test_profiles.py --list` 的词法选集：

- unit Go：11 包 / 54 个顶层 Test，另含 2 个 Python 纯测试文件/7 用例，无外部服务。
- component Go：19 包 / 85 个顶层 Test；排除 12 个包限定的外部 Valkey 用例
  （11 个不同名称，`TestValkeyTLSACL` 在 Core/Console 各一处）。
- database：4 包 / 85 个顶层 Test。包含 `internal/integration`、`internal/storage/sqlstore`，
  并保留既有 CI 的 delivery/runtimehttp 门禁；其中 10 个组件用例是有意的已有 CI 重叠。
  14 个容量/备份恢复/浏览器 campaign 不在这个默认 DB profile，名称随 `--list` 公布。
- Python：旧 CI 点名 1 文件/1 用例；本提交后目录发现包含 2 个跟踪文件/7 用例。
  工作区另有旧任务未提交的 `test_real_login_local.py`（16 用例），也符合发现规则，
  但**不纳入本提交、不把它当 CI 已有成果**。

此盘点使用标准库词法/AST，不解析 Go 平台约束，不替代 Go/Vitest/Playwright 的实际收集。
新增/移动 Go 用例后先 `make test-discover`，再在获准窗口执行对应 profile；
profile 核对真实 Go JSON 完成事件。新增 package 默认归 component，若需要外部依赖必须先更新登记。
源码签名/标签变更造成选集不符应修登记，不能以空选集或加 Skip 兜底。

## 真实入口与 CI

所有下列命令 cwd 为仓库根，除明确标注外。依赖必须先在获准环境准备，默认入口不安装工具。
Go 按 `go.mod` 固定 1.27.5；CI setup-go 读取该文件。Node CI 固定 26，依赖由各 lockfile
决定，Console Vitest 5.0.4，根 Playwright 1.64.0；Python 标准库入口要求 3.9+。
这些是声明/配置版本，本轮没有启动工具核实际版本。

| 逻辑层级 | 实际命令 | 依赖/范围/预期 | CI 对应 |
| --- | --- | --- | --- |
| source discovery | `make test-discover` | 只读 4 个 Go profile；不是行为测试 | checks |
| unit | `make test-unit` | 当前 unit 包 + Python 纯测试（`PYTHON_UNIT_FILES`）；进程内 fake、自有临时文件，无 listener/DB/容器 | checks 的旧完整 Go race + Python discover 覆盖同一范围 |
| component | `make test-component` | 19 个 Go 包 + Python discover + Console Vitest；自有 httptest/SMTP listener、短 CLI/MCP 子进程，不启动 DB/Docker | checks + console-and-generation |
| Python 单独 | `make test-python` | 全部 `scripts/tests/test_*.py`；纯逻辑与受控短子进程混合，保守归 component | checks，替代固定单文件命令 |
| Web 单独 | `make test-web` | 按 Vitest 选集；maxWorkers=2，未配 passWithNoTests | console-and-generation |
| integration | `make test-integration` | 已准备的独立 MySQL 8.4 + Valkey + runtime/migrator/key；4 包真实 race，native/完成/Skip 校验 | mysql-primary |
| Valkey TLS/ACL | `python3 scripts/valkey-tls-gates.py --evidence .migration/tls-UNIQUE` | 显式独立 Docker/OpenSSL/mTLS/双 ACL/停复测；新目录必须不存在 | 独立发布门禁，当前无常设 CI job |
| SDK/CLI/MCP 组合 | `make contract-combination` | 3 个 `contractcombo` 用例/所选方言叶子必须完成 + 固定契约生成检查；真实 DB 必需，构建 CLI/MCP | 两个 DB job |
| race | `make test-race` | 兼容委托旧 `make test` 的全 module race/count=1；不是全 DB 通过证明 | checks 的 make check；DB job 另有真实 race |
| Console 浏览器 | 根目录 `npm ci --ignore-scripts`、`npm --prefix console/web run build` 后 `node_modules/.bin/playwright test --config playwright.console.config.ts` | 使用 Chrome 和编译后的静态文件，拦截全部请求，仅提供合成 BFF 响应。覆盖键盘、移动和桌面布局、弹窗和表单，不连接真实服务 | console-and-generation |
| e2e | `AUTHOVA_E2E_OWNED_FIXTURE=1 make test-e2e` | 根 Playwright，4 个 legacy spec，专用 .dev 夹具/Chrome/真实服务必需，见下方限制 | 无常设 browser job |
| check | `make check` | 旧 gofmt(cmd/internal)、vet 全 module、全 Go race；不含 UI/Python/生成；旧语义保留 | checks |
| types/static | `npm --prefix console/web run typecheck`、`run lint`、`run format:check` | 与 Vitest 分别通过；另有 CI govulncheck1.9.0、staticcheck0.8.2 | checks / console-and-generation |
| generate | `make generate-check` | api-check + ent-check + Console contract check，固定工具预备；无差异才通过 | 现有 generation steps + Ent git diff |

`make integration` / `quality-local` 仍调用 `scripts/tests/go-errors.py`：创建**自有随机** MySQL+Valkey，
构建、迁移、复迁、受限角色、全 module race、契约组合并清理，仅支持 mysql。
`migration-test`、`schema-plan-test`、`migration-upgrade-test` 保持原专用语义和证据合同。
`make test` 仍是 `go test -race -count=1 ./...`，`make verify` 仍是既有更重的边界、生成、vet、
DB quality 与 Web 组合，二者均未改成较小集合。Contracts cwd 的 `make test` 仍是仅该子树
vet + race；`make check` 另外 lint/gofmt/generated，不能误认为检查全 module。
Contracts lint 的 `npx --yes @redocly/cli@2.54.3` 会联网，必须显式准备/授权。

### 必需数据库 profile

`test-integration` **不创建/迁移/销毁服务**。调用者先通过既有 runner/CI 创建自有 fixture，提供：

- `AUTHOVA_TEST_DISPOSABLE_DATABASE=authova_quality_<12位随机小写hex>`；只传本次 schema，
  不能借已有个人、Lab、迁移或 staging 实例。仅配置 marker 不构成资源归属证明。
- MySQL 运行账号 `AUTHOVA_TEST_MYSQL_DSN` 和独立迁移账号
  `AUTHOVA_TEST_MIGRATOR_MYSQL_DSN`。
  runtime 仅本库 DML，禁止全局授权、授权转授和角色继承。
- `AUTHOVA_TEST_VALKEY_ADDRESS`、本次新密钥 `AUTHOVA_MASTER_KEY_FILE`；配置不输出值。
  production mTLS/ACL 另跑上表 TLS 门禁，普通明文 Valkey DB fixture 不能代替它。

拒绝其他引擎配置，不自动切换或转换旧数据。
缺配置在运行 Go 前失败。实际连接/角色/表结构仍由真实用例验证。
保持原 CI 两阶段顺序：先 integration 包完成，再 storage/delivery/runtimehttp，
防止两个包并发操作同一 schema。Go -p=2 不等于数据库隔离。

`scripts/test_profiles.py` 要求 native exit=0、每个包完成、所有选定顶层用例完成、
没有 fail 事件。选定方言的 Databases/ProductionTLS/ReadOnlyAgentQueries/EntBoundTransactions/AgentConcurrentRefreshReplay/
AgentRecoveryQuarantine/CredentialWriteConcurrency/IdentityRecoveryLifecycle（脚本 `INTEGRATION_CASES`），以及 Ent 映射、持久投递分类、
公平/Worker 隔离、maintenance、Atlas 升级、key rotation 子用例还必须明确 PASS。
MySQL 下 TestAtlasPlanningCLI 和全部选中用例都必须通过，无允许跳过项。
unit/component/contract profile 不接受 Skip；Python 必须非空、无 Skip/expected failure。14 个 opt-in campaign 是**未选中、尚未验收**，不算 PASS。
旧 `go test ./...` 的可选 DB/Valkey Skip 行为保留，不能用其退出 0 认领必需真实层成绩。

## 关键行为与最小充分集合

- `TestDatabases` 覆盖 App 作用域/原子性、真实 OIDC 授权码/撤销、refresh 竞争/复用、最后 owner、
  OTP 单次消费、持久失败预算及管理 MFA/实时角色；不为每个 helper 复制同样断言。
- `TestReadOnlyAgentQueries`、Agent grant/tenant/actor/revoke/concurrent refresh、Passkey HTTP、
  identity recovery、credential concurrency 和 `TestSensitiveWritesRejectSingleSessionRevocation`
  保留跨身份拒绝、撤销与无副作用。WebAuthn HTTP ceremony 不等于真实浏览器/硬件验证。
- `TestProductionTLS` 真实 HTTPS chain/issuer/code/cookie/Origin，协议包的 CORS/JOSE 负例、
  SDK wire 与 Proto JSON presence/false/null/enum/secret 兼容按各自真实边界验证。
  fixture 外部身份提供方不冒充真实厂商认证。
- sqlstore 的 unknown commit、不重放、回滚/cleanup 主次、Ent 同事务、复合约束、
  outbox 至少一次/租约 fencing/持久失败分类；delivery 的已接收 ack 未知与发送未知保留区别。
- Console 真实共享会话/权限/CSRF/refresh fencing 需要外部 Valkey；组件 profile 排除的
  12 个用例由 TLS runner 的完整 Console/指定 Core gates 承接，不能据无服务组件绿灯跳过。
- UI 的表单、scope、异步迟到/拒绝、secret 单次响应等使用已有 33 个 Vitest 文件，
  不对静态 class/文案新增重复测试。

共享错误/序列化/身份/schema 变化时不能只挑自己的 unit：至少补直接消费者、
`contract-combination`、真实 DB 和受影响 BFF/Web。选集失效回到已登记的完整相关层，
不得回退到零测试；本机重型执行仍需资源窗口。

## 资源、时间、证据与产品边界

profile 将顶层 Go 限于 GOMAXPROCS=2、-p=2、-parallel=2、-count=1，单测试二进制 timeout=10m
（保持 Go 旧默认上限）。unit/component 子进程移除 AUTHOVA_/COMPOSE_ 输入，
避免自动接到调用者实例；GOWORK=off、GOTOOLCHAIN=local、GOPROXY=off。
先显式准备固定 Go 依赖；CI 增加具名 `go mod download` 联网步骤。
现有 integration helper 会调用 `scripts/migration/go.sh`；wrapper 保留显式 `GOPROXY`
（包括 `off`），仅未设置时使用历史本机缓存代理及公网 fallback。
这不构成完整集成离线证明；需要时由受审外层固定材料/网络另验。
npm ci、浏览器安装、API --install-tools 和 OCI pull/build 均是独立授权动作，入口不暗装。

CI job deadline 为 checks/console 30m、DB 各 40m，覆盖准备与多个 Go 包；它们是防挂边界，
不是已测性能承诺。profile 不另创建 fixture，也不代管父 job 的绝对 deadline/资源回收。
本机使用既有受审外层原始窗口合同，不能反复启动子窗延长授权。
Go JSON/原始 stderr 每次留在新 `.migration/testing/<profile>-*` 0700 目录、0600 文件，
仅打印计数与相对证据位置，不上传 raw/全环境。失败不自动重试，保留第一次原件。
响应/令牌/口令/真实账号内容不能进入公开报告/fixture；脱敏合成 golden 保留其许可。
fixture 的 listener/事务/goroutine/子进程/容器仍由现有用例/runner 持有原 handle 并清理，
cleanup 失败与主失败分别报告；不得清理长期 staging 或其他 run 的资源。
不批量删 Sleep：内存竞争优先 barrier，真实 I/O 有界 readiness，TOTP 必须遵守真实时间窗。

历史 Playwright specs 读取 `.dev/bootstrap.json` 等文件且固定 18080/18090 等旧 demo 地址，
`AUTHOVA_E2E_OWNED_FIXTURE=1` 只是显式意图确认，**不是这些实例归属证明**。
运行前必须逐项核对专有 fixture/端口/身份；不能拿旧 demo/个人服务来凑 PASS。
默认不自动运行 demo 脚本、不读 .dev 凭据、不启动浏览器或 staging。
独立新 Console 密码/TOTP + 普通 RP 授权码验收仍是另一稳定任务；Console App 管理员 OIDC、
canonical issuer 装配以及实际部署/登录尚未因此完成。没有 end_session 的提供方不能声称 global logout。

Python 本地与 CI 使用同一 discovery，命名匹配但没有 TestCase 也失败；不依赖 unittest 默认的空集合退出 0。
`test-unit` 只选已审核的 2 个纯 Python 文件，新增脚本测试先由全量 `test-python` 发现，审核依赖后可登记为 unit。
`test-component` 是组合入口，其中 Python 全量含纯逻辑和短子进程，不要求开发时重复跑所有入口。

当前没有 FuzzXxx 目标，故主动 fuzz **不适用现状**，不添加空命令假通过。
将来若外部解析风险需要，先登记具体 target/语料/上界/资源，再在独立窗口
`go test <包> -run '^$' -fuzz '^Fuzz目标$' -fuzztime=30s -parallel=2`；普通 go test 不算主动 fuzz。
### 代码质量与性能回归

- `make check` 包含 `make quality-code`。Go AST 检查递归覆盖 domain、ports、application、protocol、transport、storage/sqlstore 以及 Console BFF。直接依赖按层限定。领域层和端口层禁止直接引入第三方框架、网络与数据库包。应用层只允许在回调签名中直接使用完整的 `ports.AppTx` 和 `ports.PlatformTx`，辅助函数、返回值、字段和类型别名必须收窄依赖。HTTP 层只允许通过 `.Store` 访问 Health、Stats 和 RouteApp，不得直接打开事务或保留 Store。检查针对源码结构，不能替代运行时鉴权和提交失败回归。
- 手写函数上限为 180 行、分支评分 40（初值 1，if、循环、非默认 case、&&、|| 各加 1）。所有受检函数执行相同上限，`scripts/quality/main.go` 不设历史函数例外。至少 25 行的完全相同函数体会被拒绝。检查不识别改名或部分重复。
- `npm --prefix console/web run lint` 同时检查 TypeScript 相对导入图、循环、跨模块引用及页面直接请求。API 只依赖同层或外部库，shared 不能反向依赖业务页面。跨业务功能只允许列明的入口。非测试 TSX 文件上限 350 行。请求、响应校验与错误映射放在 API 层，交互状态与请求生命周期放到 hook。
- `make quality-coverage` 用独立临时目录生成 Go 语句覆盖率。身份策略、状态机、权限、审批和批处理的关键函数分别设最低值，缺失函数也失败。范围和阈值见 `scripts/quality/coverage.py`。
- `make coverage-integration TEST_DATABASE_DIALECT=mysql` 需要与 `make test-integration` 一致的全新独立 MySQL 和 Valkey 夹具。两者各自运行完整的数据库矩阵，不能在已消费的夹具上叠跑。覆盖率入口保留 race、原选集、分组顺序、超时和跳过检查，额外开启 atomic 计数。各组覆盖文件留在私有证据目录，结果按源码块位置取并集、按语句数加权，五个包分别报告。没有覆盖的包或计数格式错误都会失败。仅代表数据库测试触达的代码，不含独立契约组。
- `make benchmark` 对 20 条任务的列表解码、5,000 行有序账号的日汇总和签名令牌处理各运行三次，记录 CPU 耗时与内存分配。常规测试用计数替身验证应用管理员翻页只调用一次权限读取和一次列表读取，使用第 21 条记录判断是否还有下一页。另限制两天跨午夜样例每批最多 12 次分配，普通签名令牌响应处理每次最多 700 次分配。微基准不含数据库与网络，不能推算吞吐或 P95。
- Vite 构建时检查 gzip 字节数，单个 JS 块上限 135,000，单个 CSS 上限 15,000，含延迟加载块的总量上限 210,000。第三方许可清单仍由原生成流程单独校验。
- MySQL 隔离门中的 `TestAccountOperations` 覆盖分页前申请人隔离、按任务 ID 重新鉴权、旧版本调度拒绝和延迟后其他任务可取。修改任务查询或调度时保留真实数据库验证。

## 本轮验收、调度与例外

项目 owner 的源码阶段只执行标准库源码/AST/JSON/入口发现及 Git whitespace 检查，
没有 Go/Node/npm、生成器、网络、DB/OCI、HTTP、浏览器或现有服务操作。
随后 Root 在本仓串行执行了以下有限 Python 行为回归，owner 没有重跑：

```sh
PYTHONDONTWRITEBYTECODE=1 python3 -B -m unittest discover -s scripts/tests -p 'test_test_profiles.py' -v
```

执行方 Root 回传：**6 tests / 0 skip / native exit 0**，工具 chunk `c3dece`；
运行来源为源码提交 `6b2c308f4afdb072c8f7fc1eafc32f046d48b9b7`，仅新增结果 gate 的 6 个方法。
本记录是执行方的有限回传，不是 owner 独立复跑或新 Go/Node/DB/CI 证据。
新增结果 gate 的 6 个回归方法保护 native 失败被父 0 覆盖、空选集/缺包/缺必需 case、
selected Skip 被父 PASS 掩盖、tagged 消费者遗漏、Python 空发现、方言精确 allowlist、缺失/错 fixture 配置；这 6 个方法由 Root 执行通过，其他集合仍为 **NOT_RUN**。
数据库/Console CI 配置改造未推送、未运行，旧 55484837 的 CI success 仅是旧工程证据。

建议组织串行排程（估算，不是已测峰值/时长）：

1. 最窄新增 gate 已由 Root 执行通过，见上方精确命令/producer；无相关源码变化无需重跑。
2. `make test-python`：提交态 7 个方法；工作区可能另发现旧任务 16 个方法，需先核来源。
   不启动产品服务，预算 60s / 256MiB。
3. 已有固定工具链与依赖后：`make test-unit`，再 `python3 -B scripts/test_profiles.py component`，
   Go 限并行 2；各提案 10m 外层/2GiB，cold 未知，不保证该预算内结束。
4. `make test-web` + typecheck，既有 node_modules 后单独窗口，提案 3m/1GiB。
5. 真实 MySQL、mTLS/ACL、生成、构建产物/浏览器与远端 CI 单独排程，
   不将本轮静态盘点升级为这些运行成果。

| 例外/未覆盖 | 替代与范围 | owner / 复核点 |
| --- | --- | --- |
| 14 个 opt-in 恢复/容量/soak/browser campaign 不在默认 DB profile | 保留原用例、runner 和历史失败，变更相关能力时单独选中真实资源验收 | Authova owner；相关发布前，最晚 2026-12-13 复核 |
| TLS/浏览器无常设 CI job | 保留独立真实门禁；普通 CI 不声称 production TLS/产品 E2E 全通过 | Authova owner；相关发布前，最晚 2026-12-13 复核 |
| legacy check 的 gofmt 只查 cmd/internal | 保留旧合同；console/contracts 静态与生成分别登记，不推断已全量格式检查 | Authova owner；触及对应子树时 |

本地回退只 revert 本任务提交，恢复原 CI/Make/Vitest 的入口；无 schema/依赖/业务数据变化。
这不回退或改写既有 MySQL/Go-error/登录任务成果，不删除失败证据或受管规则。
Git revert 不会卸载本地 Skill；受管安装回退必须另用官方 plan/CAS，不能手删目录或 marker。
安装前的 NOT_RUN 状态保留在历史提交 `db58b35`；当前安装已完成，其他未验证集合不因此变绿。

## CI host-owner controls

`python3 -B -m unittest discover -s scripts/tests -p 'test_ci*.py'` covers source
admission/ledger/CAS/nonce and own temporary files/flock/fsync/short subprocess
byte transport. It never supplies Docker, production private configuration or a
product runtime. `TestCIOIDCPolicyBeforeNetwork` in `cmd/authova` checks the new
private CI proof request's identity/state/UTC/full-budget policy before network;
normal Go1.27.5 checks discover it. Missing exact toolchain is a blocked check, not
a skipped/passed test or permission to change go.mod/tempmod. The separate real
nine-gate ephemeral deployment runner, same-image acceptance and non-destructive
production checks are defined in [the host contract](docs/cicd-host-adapter.md).
Only its fresh CI binding may exercise password/session/account mutations.

The MySQL integration cases `TestLogoutBeforePlatformRoleWrite` and
`TestAppManagementRechecksRevocationAfterTokenLookup` use independent committed
revocations at deterministic transaction boundaries. The former verifies that
the target role remains unchanged. The latter checks that the protected command
is never entered. Run both when changing management session locking or admission.

The two `TestPlatformPassword*Storage` cases are mandatory in the database profile:
their names must remain registered, and a Skip/missing completion fails that gate.
They use the fresh MySQL side in the `mysql` profile. Only the generic
no-database Go sweep may skip them when **all** database marker/DSN/dialect inputs
are absent; partial or invalid explicit configuration still fails. That sweep is
not evidence of password-write/revocation/audit storage atomicity.

CI's closed `AUTHOVA_CI_RESOURCE_PROFILE=serial768` selects `GOMAXPROCS=1`,
`GOFLAGS=-p=1`, `GOMEMLIMIT=256MiB` and test `-parallel=1`; other profile values
fail before Go. CI preparation/gates/fixture migration/bundle use the same fixed
environment, including nested test-profile calls after AUTHOVA env sanitization.
The profile replaces caller Go flags and changes no required selection, race,
count, skip policy or timeout. Calls without it retain ordinary local/Actions
defaults. `serial768` names the process preset, not a Docker memory quota. The
recorded 768MiB race diagnostic failed with OOM; the separate 1536MiB diagnostic
is not DB, test-level-skip-free or full-CI qualification. See the scope in the
[CI contract](docs/cicd-authova.md). Resource-control OWN tests do not prove fit.

### 目录规模回归

在独立、可销毁的 MySQL 夹具中，`TestDashboardBatch` 默认对照 20 个应用，设置 `AUTHOVA_TEST_DIRECTORY_SCALE=100000` 时对照 500 个。保留两个初始应用，每个额外应用通过存储层写入 1 个合成用户、8 个会话及 8 条登录审计，包含已过期和已撤销会话。逐项比对两种读法，并核对每批事务预算。耗时只作参考。同时以 8 个独立事务对同一用户写入登录和失败事件，核对事件计数、去重活跃人数与告警次数。`TestSharedRealmIsolation` 验证两个重叠的报表事务各自领取不同任务。

`TestIdentityRecoveryLifecycle` 会隔离整库身份，必须使用专属可销毁数据库，禁止指向开发、共享及正式环境。它覆盖超过一页的用户与客户端、读事务拒绝、失败中断、续跑和重复完成。独立运行后销毁该测试库。

`TestSyntheticDirectoryProjection` 默认分两次装入共 501 个合成账号，核对游标顺序、总数与报表渠道。仅在已按上述流程准备的独立、可销毁 MySQL 和 Valkey 夹具上，可设置 `AUTHOVA_TEST_DIRECTORY_SCALE=100000`、`1000000` 或 `10000000` 运行该用例。千万档先完整核对百万档，再在同一应用追加至千万条，混合读写仅在最终规模执行。未识别的规模或负载参数将报错。百万档需预留独立数据盘空间，勿使用小容量的内存数据卷。用例记录第一页、中间页和最后一页的耗时，在中间页核对状态、MFA、风险及申诉筛选，并反向比对同一批账号的报表游标。单独运行后应更换全新夹具再跑完整矩阵。不要对开发演示库或共享库运行造数。实测范围见 [子系统检查](docs/subsystem-review.md)。

GitHub Actions 将 `make quality-coverage` 纳入静态和单元检查，并在 MySQL 作业运行 `make coverage-integration TEST_DATABASE_DIALECT=mysql`。本地覆盖率和托管作业的执行结果分别记录。

#### 持续并发读写（手动选用）

在全新测试专用 MySQL 和 Valkey 上完成前述初始化，确认测试 DSN、授权范围与清理责任后，执行以下单项测试。缺少夹具时的跳过不算通过。

```sh
AUTHOVA_TEST_DIRECTORY_SCALE=100000 AUTHOVA_TEST_DIRECTORY_LOAD=120s \
  go test -race -count=1 -p 1 -v -run '^TestSyntheticDirectoryProjection$' ./internal/integration
```

该用例遍历全部账号后，以 8 个独立写入任务分别翻转一个合成账号的风险标记，另用 4 个任务并发读取同一应用 90 天的概览。每个写入任务每 10 ms 至多启动一次事务，每个读取任务每 100 ms 至多一次。各任务串行等待自己的上一笔事务完成，落后时允许丢弃时钟节拍。延迟包含连接池等待及事务提交，不含等待节拍的时间。失败后取消同组任务，全部退出后按逐账号写入次数的奇偶性核对最终风险计数。默认矩阵不启用这段两分钟的负载。

### 真实 Console 本地冒烟（独立于模拟 BFF 套件）

`scripts/quality/console-local.mjs` 使用 Playwright 和本机 Chrome 访问一次性本地 Console。入口仅供已准备好全新隔离 MySQL、Valkey、Core（all 模式）和 Console 的测试驱动。不要使用已有开发库、共享服务或已有身份。先按本仓构建当前 Console 静态文件与两个 Go 入口，应用迁移并用本轮随机材料经 bootstrap 创建合成 owner，确认两进程就绪。父进程通过匿名标准输入管道交给 `node scripts/quality/console-local.mjs` 一个 JSON 对象，含 `origin`（仅 http://127.0.0.1 加独立端口）、`email`（smoke- 加 12 位十六进制及 @example.test）、`password`、`totp`（当期六位码）。勿把输入写入命令行、日志或受版本控制的文件。

该入口不拦截请求。验证平台登录、创建应用、开启及关闭双人复核、生成空应用注册报表、核对下载的 CSV 表头、退出 204 与退出后的匿名访问 401。只报阶段和结果。失败后不得向同一应用自动重复写入。驱动负责等待并清理本轮进程、数据库及临时材料。它不证明真实用户、多操作员审批、生产 TLS 或应用侧 OIDC 已通过。

### 后台报表预算

| 环境变量 | 默认值 | 允许值 |
| --- | ---: | --- |
| `AUTHOVA_REPORT_BATCH_ROWS` | 5000 | 100–5000 |
| `AUTHOVA_REPORT_WORKERS` | 2 | 1–2 |
| `AUTHOVA_REPORT_POLL_MS` | 250 | 250–3000 |

配置在加载时校验，只影响 worker 和 all 模式的后台报表调度。并发上限按单进程计，不限制整个集群。活跃队列每轮结束后等待指定毫秒数，空闲等待 3 秒。每批额外读一条判断是否结束，额外记录留给下一批。降低预算可能延长排队时间，不改变任务保留时间或权限复核。

### 本机工具验证与诊断

- 数据库配置使用 `GOTOOLCHAIN=local`。先核对实际 PATH 下的 Go 版本。多版本环境可先执行 `export PATH="$(go env GOROOT)/bin:$PATH"`，再用 `GOTOOLCHAIN=local go version` 核对。需已备好模块指定版本的工具链与依赖。
- `authova-load` 仅在独立的开发容量库使用。指定新的私有 `-output` 文件路径，已有文件或链接均拒绝覆盖。工具结束时尝试注销本次平台登录。用同一路径作 `authova-bench -fixture`，不可向仓库提交该文件。
- `authova-bench` 先核对合成应用和发行方。测试传输地址覆盖只接受 HTTP(S) origin，保留应用路径，禁止跟随重定向。成功计数要求状态 200、完整且不超过 1 MiB 的 JSON、active 为真以及响应体正常关闭。窗口统计和累计统计在同一把锁下更新，窗口百分位计算在锁外执行。

### MySQL 存储结构与写入预算

- 在隔离的全新 MySQL 上运行 `make coverage-integration TEST_DATABASE_DIALECT=mysql`。测试发现规则自动纳入 sqlstore 顶层测试；未提供临时数据库时的本地 skip 不能代表成功。
- `TestEntPhysicalMapping` 检查 Ent 映射和 SQL 专属表的主键、投影级联外键及关键查询索引。该测试限定项目独占的空库迁移结果，不改变 schema-plan 对外部表的保留行为。
- `TestProjectionWriteBudget` 在同一 MySQL 连接通过会话级 Com_insert 差值约束三个仓储操作。单邮箱新账号最多 3 条，首次登录审计最多 4 条，退出审计最多 2 条。登录与退出样本使用两个不同的索引标识。此预算统计 INSERT 语句（含 upsert），不统计更新、读取、影响行数或完整 HTTP 流程。
- `TestTransactionalProjections` 核对跨日乱序登录、同日去重、失败告警阈值、事务回滚、错误/缺失索引检测以及预编译语句初始化失败后的可用性。测试只用新建的独占数据库。
- `TestFoldIndexesUpgrade` 在历史 v1 写入两个应用的同名用户和事件，用原 003/004 回填后构造 v5，核对未授权跨版本、非空旧锁表和不一致投影的拒绝，再验证 v5 → v6、非法标志升级前拒绝且保持 clean、受保护的 v6 → v7、微秒值无损、v7 → v8 目录回填、保留撤销后的客户端归属、拒绝跨应用复制摘要、重复启动及最近登录时间。
- `TestSharedRealmIsolation` 使用同一账号在两个组织进行真实授权码交换，验签并核对组织声明。覆盖禁止重复占用客户端、最后一位所有者保护，以及单个组织撤权后两个客户端各自的内省结果。
- `TestMySQLConventions` 检查模型命名、主键、标志类型、状态约束及过期索引。运行 `go test ./internal/schemaplan -run '^TestMySQLConventions$'` 无需数据库。
- `TestStorageContract` 仅在一次性 MySQL 库内运行。负控要求确切的 CHECK 错误 3819，七条实际清理选择语句各用 1,000 行中一行过期的样本执行 EXPLAIN ANALYZE，核对具体索引与实际行数。
- `TestPrimaryIntrospectionSnapshot` 等协议用例负责有效性、撤销、取消与跨 App 隔离。预编译只复用语句，不能以缓存授权结果替代这些检查。

### 独立账号登录和刷新抽样

`TestLoginAndRefreshIsolation` 属于 database 选集，默认 4 个用户。只接受与
`AUTHOVA_TEST_DISPOSABLE_DATABASE` 匹配的、已完成迁移的独占 MySQL 测试库。
大样本使用另建的一次性数据库，沿用 database 角色和主密钥配置。不要对在用的 App 执行。

```sh
go test -count=1 -parallel=2 -run '^TestLoginAndRefreshIsolation$' -v ./internal/integration -args -login-samples=100
```

同一个 App 下每位用户独立 Cookie、PKCE 和刷新令牌。用合成种子密码哈希建立用户，
每次真实校验密码。登录耗时从 authorize 开始，包含登录、同意和换码。刷新单独计时。
两次 userinfo 均需返回该用户。两个阶段均不含排队取客户端槽、建用户或后续 userinfo。
当全部成功且样本数达到 100 时按最近秩报告分位数。普通 CI 不设机器相关的延迟断言。
本项使用回环 HTTP、进程内限流和真实 MySQL；浏览器、TLS 和 Valkey 路径须另验。

常规无拒绝测试的并发上限由 `-login-workers`（默认 2，范围 1 到 8）、Go 的 `-parallel` 和账号数共同决定。
例如八路抽样使用以下命令，常规容量基准每档用新的独占库，避免把前一档的登录状态和限流计数带入下一档。

```sh
go test -count=1 -parallel=8 -run '^TestLoginAndRefreshIsolation$' -v ./internal/integration -args -login-samples=100 -login-workers=8
```

### 两个应用的突发过载检查

在已迁移、仅用于本次测试的 MySQL 库设置 `AUTHOVA_TEST_MYSQL_DSN` 和 `AUTHOVA_TEST_DISPOSABLE_DATABASE` 后运行 `make test-login-burst`。按 50、100、200 路串行执行，每档 200 个独立账号。三档可共用该一次性库，每档重新创建应用、用户、进程内限流器和连接池。每次均使用独立 Cookie、PKCE、令牌链，校验轮换、用户归属及内省。

- 仅启用 `-login-burst` 才允许 9 到 200 路。必须达到请求并发，两个应用都须有成功流程。密码步骤过载只允许对应 KDF 准入拒绝的 503 且带 `Retry-After: 1`。不自动重放写请求。检查拒绝计数、连接归还和关闭后 goroutine 增量。
- `make test-login-burst` 复用原始对照组，两个 KDF 计算槽，单独测登录有界队列。
- `make test-login-managed` 接入与 Core 相同的 HTTP、DB、KDF 资源管理器，每实例使用 32 条 MySQL 连接、4 个 KDF 计算槽，给管理请求保留 1 个，默认每个应用最多同时使用 2 个。
- `make test-login-latency` 在资源充足的独占测试机上使用 GOMAXPROCS=8、每实例 5 个 KDF 槽（含 1 个管理预留）、每应用 2 槽，200 个账号并发完成，任何拒绝或登录 P95 超过 5 秒均失败。此门按需运行，耗时包含客户端和本地回环开销。自选档位可用 `-login-strict` 单独要求零拒绝。
- `make test-login-latency-pair` 串行测单实例和双实例，每档 200 并发、200 个独立账号。登录 P95 ≤ 5 秒，刷新 P95 ≤ 250 毫秒，任意拒绝均失败。用专属测试库，运行账号 DSN 显式设置 `charset=utf8mb4&collation=utf8mb4_bin&interpolateParams=true`，不启用多语句。保留现有 TLS 和身份设置。单实例 5 个 KDF 槽，每应用 2 个；双实例各 4 个，每应用每实例 1 个。GOMAXPROCS=8、GOGC=100，每实例连接上限 32。本地验证使用 MySQL 8.4.11（4 CPU、2 GiB 上限）。重复五轮检查波动，分别保留超限和失败。两档的应用配额仅写入当次生成的测试应用。
- `make test-login-replicas` 在同一进程运行两个独立的 Core HTTP 服务，各自持有连接池和资源管理器，共享同一 MySQL 数据库、签名材料和进程内限流器。每位用户的连续请求交替投递到两个真实回环监听端口，保持原 issuer、Host 和 cookie。记录两端密码请求数、排队结果和合计等池时间。
- `make test-login-sustained` 在一个受管实例、两应用和同一连接池上用 50 路闭环连续完成 2000 个不同账号的全流程。每 250 次记录累计墙钟时间，任何拒绝均失败。此项衡量固定工作量下的持续吞吐，不能替代长时间稳定性测试。
- 每档按成功样本延迟、拒绝率、整体完成吞吐分别看。检查通过仅表示过载行为符合约束。生产的跨机网络、TLS、共享 Valkey 限流以及完整资源竞争仍需单独测量。

`peak` 记录同时占用客户端槽的最大数量。`completedPerSecond` 按创建账号之后到所有客户端完成的墙钟时间计算，包含调度、登录、刷新和两次 userinfo，单位为完整流程每秒。

### 双实例一致性与消息重试

沿用上述一次性 MySQL 和 database 测试配置。消息测试还需要有权创建及删除独立测试库的测试迁移账号。

```sh
go test -race -count=1 -parallel=16 -run '^TestTwoCoreReplicas$' -v ./internal/integration
go test -race -count=1 -run '^TestDeliveryFailurePersistsAcrossReopen$' -v ./internal/storage/sqlstore
```

- 两个回环 HTTP 实例共享发行者、密钥材料和数据库，各自创建连接池、服务和协议处理器。分别竞争授权码和刷新令牌，各要求一次成功和一次明确的 invalid_grant。竞争刷新前后各发起 16 次内省，两个实例均须看到一致的授权状态。关闭其中一个连接池验证 503，重建后核对有效和已撤销令牌。
- 首个消息处理实例保存失败分类和下次投递时间后关闭连接池。新实例不得提前领取。只提前合成消息与调度记录的到期时间，验证重领后的尝试次数、旧回执拒绝、当前回执成功、重复回执拒绝和不再派发。没有向外部邮件服务投递。

## 多副本与停机回归

```sh
go test -race -count=5 ./internal/runtimehttp
go test -race ./internal/delivery ./cmd/authova
python3 -B -m unittest discover -s scripts/tests -p test_rollout.py
```

独立 MySQL 与 Valkey 组须实际执行 TestTwoCoreReplicas、TestChallengeQuotaAcrossReplicas、TestSharedAppRateBudgetAcrossReplicas、TestConsoleSessionAcrossReplicas、TestOutboxAppFairness 和 TestOutboxWorkerAppIsolation，不能用跳过外部依赖的默认测试代替。核对跨节点读取和撤销、过期租约接管、旧尝试确认被拒、停机后已发送记录已提交。

进程演练只用临时库和临时密钥。按[集群部署](deploy/cluster.md)启动每种角色各两个独立进程，逐角色对第一副本发 SIGTERM，检查先撤就绪、存活仍成功、同伴连续就绪、退出码 0 和端口关闭。补齐副本后强制退出另一副本，检查同伴可用并补齐。对临时库模拟 dirty 和版本不符，要求 schema-check 失败、六个就绪探针全部返回 503，恢复后全部返回 200。最后等待所有子进程退出并核对自有资源清理。探针通过不能代替真实负载均衡器下的业务连续性或数据层故障切换验收。

## 独立容量回归

运行 `make test-scale` 前，按 MySQL 集成配置创建全新、已迁移、仅用于本次测试的库，设置匹配的 `AUTHOVA_TEST_DISPOSABLE_DATABASE=authova_quality_<12位小写十六进制>` 和 `AUTHOVA_TEST_MYSQL_DSN`，并使用全新主密钥及独立 Valkey。禁止使用部署库、已有开发数据和恢复副本。测试会写入合成数据，结束后由创建方清理专属实例。

该目标分别验证 50 个账号的授权码登录与刷新隔离、500 个应用的仪表盘一致性和查询次数、10 万账号的目录遍历和 120 秒混合读写。它不提供生产吞吐承诺。记录机器、并发度、数据量、各项耗时与错误数，不能将客户端等待时间当成数据库执行时间。


### 千万级单独验收

仅在已验证独立磁盘容量、随机库名、运行账号和清理归属后执行以下专用命令。先按部署方式配置 MySQL 集成环境，保留默认集成门的原超时。另行监控宿主和数据库数据盘，空间不足则停止专用进程并清理其独占卷。拒绝跳过、缺少任一规模的完整遍历或最终计数不符。

```sh
AUTHOVA_TEST_DIRECTORY_SCALE=10000000 AUTHOVA_TEST_DIRECTORY_LOAD=120s \
  go test -count=1 -v -timeout=90m -run '^TestSyntheticDirectoryProjection$' ./internal/integration
```

### 自动故障转移

- `make check` 覆盖 cmd/authova-router 的多数票、连接隔离、租约过期、状态指标与配置模板，及 Console 跨代密文拒绝。`make test-python` 验证本地命令失败、无对应拒绝计数、请求成功、状态漂移或代理退出均不能产生拒绝通过。
- `make test-auto-failover` 需要本地 Docker、Go、OpenSSL 和预载的 mysql:8.4.11、valkey/valkey:9.1-alpine、alpine:3.23。脚本在两个独立内网串行运行，依次验证三节点 MySQL 单主复制组、Valkey 主从与三个 Sentinel。仅使用全新匿名卷，主节点停止后保留原卷受控重新入组，验证追平、第二次选主及新写。拒绝门要求多数票不足、一次客户端失败有精确对应的代理新拒绝计数、代理存活、幸存节点可直接应答。断开两个在线 Sentinel 的网络后须按原 IP 接回并再次读写。
- `make test-ha-template` 额外需要 Compose、nginx:1.30.6-alpine 和已构建的 console/web/dist。使用随机项目、独立内网、回环临时端口及专用卷，把新构建的 Linux 二进制挂载到 Alpine，以生产模式启动模板三代理与 Core、Worker、Console。检查三代理健康、应用就绪与相互独立的两个代次文件，再成组重建并核对新容器 ID 和代次内容。此项不检验已发布镜像，工作流中与选主及浏览器演练串行。
- GitHub CI 的 automatic-failover 作业运行 `make test-auto-failover-browser`，包含上述全部场景。额外需要根目录 npm ci、Playwright Chromium 与新构建的 console/web/dist。唯一临时发布端口为回环随机 Console 端口。MySQL 场景用真实 Core、Console 和合成 MFA 身份登录，强停主库后由浏览器访问应用列表，必须观察到真实 503、恢复提示、同一会话内 GET 200、提示消失和退出后 401。分别记录副本观察到新主及客户端经路由访问新主的时间。Valkey 场景使用独立 MySQL，确认新主保有原缓存记录时旧会话仍返回 401，重新登录后注入一次只读 503 并验证恢复、退出 204 和再次 401。动态材料不进日志。仅本地定向调试可用 `python3 -B scripts/automatic-failover.py --lane mysql --browser` 或 `--lane valkey --browser`。
- 两种入口均只清理本轮容器、匿名卷、网络和临时构建目录。首次故障耗时从断主命令返回起算到首次成功读回。单机 Docker 分区不等于跨物理机容灾，未证明无损、固定恢复时间或长期负载稳定。详见 [部署和恢复](deploy/ha/README.md)。


### 一次性 MySQL 生命周期检查

`make test-mysql-lifecycle` 需要本地 Go、Docker 和预载的 mysql:8.4.11。它只在新建容器上使用随机回环端口和临时账号，运行迁移、限量清理、密钥轮换以及备份前建样、备份后变更、第二库恢复验证。每个指定用例都必须实际运行，跳过或缺失算失败。备份仅在内存传递，临时身份材料在私有目录内，结束后按本次容器 ID 清除匿名卷。此检查覆盖逻辑恢复与凭据隔离，未测跨主机恢复或时间点恢复。

需要十分钟真实令牌周期检查时运行 `python3 -B scripts/mysql_lifecycle.py --soak`。该选项在上述步骤后使用原库持续内省，验证跨越原五分钟令牌寿命和至少两次轮换。

### 隔离登录回归与容量验收

下列目标从本地预载的 MySQL 8.4.11 镜像启动新实例，进程测试还需要 valkey/valkey:9.1-alpine。各轮使用独立账号、随机回环端口和临时密钥。脚本不接收部署 DSN，退出时清理自有容器和匿名卷。串行执行，保留失败轮次。

| 入口 | 负载与判定 |
| --- | --- |
| `make test-login-smoke` | 100 个账号、24 并发，零重试、零拒绝。另跑当前 MFA 要求与会话撤销后的 UserInfo 拒绝、并发刷新重放、授权拒绝后凭据仍可用、组织签名准入和 Agent 委托刷新撤权。随 push main 和 PR 执行。 |
| `make test-login-processes` | 两个编译后的 Core 进程共享 MySQL、Valkey 和签名材料。100 个独立账号经 TLS 入口登录并刷新，检查两端流量及指标，跨进程换码，强杀和优雅停止后验证幸存端，重启后验证全端退出、封禁与刷新拒绝。 |
| `make test-login-capacity` | 依次限制 MySQL 为 2、4、8 CPU，每档单进程双应用均分 200 并发，再测 90% 与 100% 热点各 100 并发，最后测同进程双实例 200 并发。每组 200 账号，失败即停。允许用 `python3 -B scripts/login_performance.py --lane capacity --cpus 4` 单独取样。 |
| `make test-login-release` | 在专用机器上先跑 50 并发、2000 个独立账号以及 10 万人目录投影，再在新库执行单、双实例 200 并发。沿用登录 5 秒、刷新 250 毫秒 P95 上限。仅测持续负载可用 `make test-login-endurance`。 |

所有档位的 MySQL 内存上限为 1450 MiB。CPU 数是 Docker 配额上限，不能当作机器独占核数。禁止把热点 100 并发、双进程 24 并发与均分 200 并发直接比较。登录时间从发起授权到换码结束，刷新单独计时，完成速率还包含两次 userinfo 和在线内省。每轮记录中位数、P95、P99 和实际完成数。应用配额仅写入当轮合成应用。

SQL 回归使用独立 MySQL 的 Performance Schema 差值。每次成功流程预算 155 条 SELECT/INSERT/UPDATE/DELETE，含初始化分摊，双进程生命周期另计最多 900 条。刷新表 SELECT 上限为每次两条，双进程封禁复查另计最多两条。汇总计数不是逐请求跟踪，另以 TestRefreshLookupOrder 检查先定位、锁族、带锁重读、复查策略的精确顺序。使用当轮有效主键对刷新查询执行 EXPLAIN，要求 PRIMARY、const、估计一行，不输出键值或语句参数。

每周和手动工作流验证进程、备份恢复及 2 CPU 容量。共享 runner 只记录延迟。发布前另在固定资源下串行跑发布门、完整容量矩阵、故障转移和备份恢复，不能用普通 CI 绿灯替代。10 万目录投影不包含千万级持续读写或真实用户数据。

对比额外计算资源时，可在独占机器执行 `python3 -B scripts/login_performance.py --lane tuning --cpus 4`。单实例使用 7 槽、每应用 3 槽，双实例各 5 槽、每应用 2 槽。仅 Argon2 工作区上界分别为 448 MiB 和总计 640 MiB，还需预留 Go 堆、GC 和数据库开销。该项记录提高计算并发后的登录与刷新延迟；它不修改运行默认值，也不放宽发布门。

`make test-login-optimized` 在 4 CPU 数据库配额下单独检查更严格的实验目标，五轮串行，每档均为 200 个独立账号同时登录。GOMAXPROCS=10、GOGC=150 仅对当次压测进程有效。单实例 6 槽、每应用 3 槽，登录 P95 ≤ 3.5 秒。双实例各 4 槽、每应用 2 槽，登录 P95 ≤ 3 秒。两档均要求刷新 P95 ≤ 100 ms，零拒绝。功能错误立即停止；延迟超限保留轮次并在五轮结束时统一判失败。提高 GOGC 可能增加堆内存峰值。该档使用同进程 HTTP 实例，不据此推断异机容量，也不改变正式 Core 默认值。

### 低延迟网络下的登录对照

`make test-login-colocated` 用同一套 5 轮、200 并发、每应用各 100 个独立账号的完整 HTTP 流程，沿用上述 3.5 秒 / 3 秒 / 100 毫秒门和 SQL 预算。每轮 Linux 测试进程与本次临时 MySQL 共享网络命名空间，经 TCP 回环连接，不经过 Docker Desktop 宿主转发。测试进程使用无特权 UID、只读根文件系统和只读测试二进制，只接收临时运行账号。数据库独立限 4 CPU 和 1450 MiB。单实例 7 槽、每应用 3 槽，双实例各 5 槽、每应用 2 槽，均保留管理槽。应用的 Go 调度和 GC 配置沿用 optimized。

这是低 RTT 部署的容量对照，包含平台、连接路径和计算并发差异。不能覆盖宿主 optimized 未通过的轮次，也不能据此预估跨机房、TLS 或多进程容量。实际接入应先测应用到写库的事务延迟，再逐步增加密码并发，同时验证刷新尾延迟。不得在共享网络上将真实数据库的网络空间暴露给压测容器。

登录、换码和刷新在同一签发事务内只复用本次成功写入的令牌标识、受众和 Agent 绑定副本。仍须核签并比对客户端及令牌标识。跨请求的 userinfo、内省、撤销和重放检查仍以当前授权状态为准。

UserInfo 从写库单条语句同步读取令牌、授权、会话、账号和签名密钥版本。只复用预编译语句及按应用和版本隔离的公钥集。未验签的 jti 只作有界查询提示，核签后必须核对签发者、用户、客户端、会话、过期时间及 openid 授权。缓存命中时仍要检查当下的 MFA 与撤销状态。

### 专项容量与回归对比

以下入口各自创建并清理独立 MySQL，独占机器时串行执行。只使用合成数据。

- `make test-directory-million` 跑一百万账号投影、完整游标遍历、深页、90 天汇总和两分钟并发读写。宿主与数据库文件系统分别至少留 7 GiB 可用。完整千万账号使用 `python3 -B scripts/directory_capacity.py --users 10000000`，预检 30 GiB。运行中低于 4 GiB 停止。
- `make test-directory-plans` 预检 12 GiB，用真实 users 表结构、占位密文和 36 位 ID 验证百万、千万行的索引路径。每档每个索引检查七次深游标取 51 行，拒绝额外排序和单节点超过 102 行。输出是 EXPLAIN ANALYZE 节点时间，不包含解密、网络、权限检查或页面渲染。
- `make test-login-headroom` 与 `make test-login-locality` 分别从宿主和 MySQL 所在 Linux 网络命名空间发起。每档双实例各 5 槽、每应用 2 槽测 200 并发，登录与刷新 P95 分别限 2500 和 80 毫秒。再以单实例 7 槽、每应用 3 槽跑 50 并发共 2000 次，目标每秒至少 65 次完整流程。保留原有五轮测试。分配量为 Go 测试进程的总分配增量除以尝试数，包含客户端，不等同于驻留集。
- `make test-mysql-process-loss` 保留每个节点的网络命名空间，仅杀死 MySQL 进程。常规 `make test-auto-failover-browser` 还会移除故障节点的网络端点，分别记录存活成员观察到选主、路由可读、浏览器恢复的时间。

周任务在任务摘要输出容量指标。手工复测用下列命令，保留 pipefail 以拒绝失败样本。首次省略 --baseline，第二次使用上次的 JSON 作为基准。只比较同机器、同配置、同工具链的结果。程序核对系统、架构、数据库 CPU 配额、场景和轮数，无法自动识别同型号机器上的其他负载。延迟、每流程 SQL、分配字节增加超过 10% 或吞吐下降超过 10% 时退出非零。

```bash
set -eo pipefail
python3 -B scripts/login_performance.py --lane capacity --cpus 2 | tee current.log
python3 -B scripts/login_trends.py current.log --profile capacity --out current.json --baseline previous.json
```

定位跨主机抖动时，在 headroom 或 locality 命令后加 `--observe-rtt`。用独立测试连接每 100 毫秒采样一次 MySQL Ping，不占用 Core 池，3 秒超时，出错即失败。此值同时受网络、进程调度及数据库响应影响。该档带独立标记，禁止与无探针基准混比。

故障演练单独打印 `recovery objective`。两次 MySQL 切换各以 15 秒、Valkey 各以 5 秒为优化目标，从结束故障注入后等待到路由验证成功。MISS 仍继续执行写入见证、旧主隔离和少数派拒绝等检查。功能 PASS 不代表时延达标。

`make test-login-dedicated` 是 Linux 同网高并发验收档，需有足够独占 CPU 和内存。GOMAXPROCS=12、GOGC=150、数据库配额 4 CPU，带独立 Ping 观测。串行五轮双实例 5/2 槽位 200 并发，**每一轮**均须满足 2500/80 毫秒目标，再核单实例 7/3 槽位持续 2000 次吞吐。保留历史 10 线程调度配置的 locality 独立入口。不要把独占机调度参数直接套到容器 CPU 配额较小的部署上。

### MySQL 自动故障转移专项

默认隔离组加载 `deploy/ha/mysql-fast-failover.cnf` 并逐节点核对实际驱逐宽限和切主一致性参数。所有命令只创建当次私有网络及新匿名卷。先暂停主节点 2 秒，验证同一主节点恢复、三成员 ONLINE、路由未切主。随后在并发读取中强停主库，选主后经 TLS 路由写入一条新见证并读回累计值，旧主重入为只读副本并追平，再强停新主、再次写读，最后验证失去多数派时拒绝流量。只读探针可重试，见证写入失败立即终止。

- `make test-mysql-failover-slo` 要求当前前端已构建，使用真实浏览器。两次从强停命令前至新写读回各限 15 秒，含命令开销。在完整清理后判定时延，任一次超限返回非零。控制台依赖恢复读取保留 25 秒总时限。
- `python3 -B scripts/automatic-failover.py --lane mysql --mysql-slo --process-loss` 仅终止 MySQL 进程，保留节点网络栈。
- `python3 -B scripts/automatic-failover.py --lane mysql --mysql-reference` 使用旧演练的 1 秒额外宽限做对照。可附加 `--mysql-slo` 对照门限。常规功能演练仍独立输出恢复时间及达标状态。

### 混合压力、恢复与性能趋势

在独立机器串行执行。所有账号、会话、数据库及密钥只用于当次测试。测试不使用共享环境的 DSN。使用本机回环端口和独立 MySQL 容器，准备好本地 mysql:8.4.11 镜像。不要并行启动其他压力测试。

- `python3 -B scripts/directory_capacity.py --users 100000 --mixed`、`make test-mixed-million` 和 `make test-mixed-ten-million` 分别运行十万、百万、千万档。前两档要求宿主和数据库文件系统各至少 7 GiB 可用，千万档各至少 30 GiB。运行中不足 4 GiB 停止。千万档保留中途百万行校验。
- 在真实加密账号目录完成全量游标、深页及汇总检查后，两个应用以 90/10 拆分 200 个独立账号。先为已有会话预热，再在 8 写入者、4 报表读取者的 120 秒负载内发起一轮操作。Go 并行上限 24，200 是业务操作总数。登录、刷新、UserInfo、内省、会话列表、撤销占比为 15/25/30/15/10/5。前四项走 HTTPS，后两项走受授权的 AppManage。额外检查登录和刷新后的主体、撤销后的访问与刷新拒绝。百分位按应用分别输出，冷应用样本少，只作观测。GC 和分配量是包含并行目录工作的整个进程增量。
- 混合请求结束后，在目录读写仍在运行时先取 5 秒基线，再做单事务导出扫描，比较该库 users 的 Performance Schema 表更新速率。输出直接丢弃，不形成可恢复备份。它测量同实例导出开销，不包含目标存储写入，更新次数不等于事务提交数。
- `make test-mysql-lifecycle` 在静止的合成源实例导出，执行备份后凭据及撤权变更。新建不同端口、不同 server_uuid 的 MySQL 容器，按主键排序比对逻辑行导出，再核对旧凭据回退风险和隔离。原操作员只恢复为审计员，另一个独立测试所有者经 MFA 审批后启用应用，旧客户端保持禁用。仅使用新客户端和新密码验证登录、授权码、内省和 UserInfo。计时从模拟故障开始到恢复验证结束，含创建实例、导入、验证及测试进程开销。快照年龄上界从导出开始计，缺失的备份后变更是预期负控。此测试不代表异机或生产 RTO/RPO。
- `make test-mysql-failover-process-slo` 在独立网络保留节点网络栈，强停两次 MySQL 进程，分别检查 15 秒写入和读回目标。浏览器入口仍是 `make test-mysql-failover-slo`。前端仅合并同次同步调用、同会话、同 URL 的明确只读请求，单个调用可独立取消。最长 25 秒，至多七次等待。其他恢复读取成功后可提前唤醒，始终保留随机错峰。认证接口、写入、结果未知和权限拒绝不自动重放。
- 周任务保存聚合 login.json 90 天。取 main 最近 12 个成功的定时或手工运行中最多两份匹配样本，按 CPU 型号、逻辑核数、Go 版本、系统镜像系列和原容量配置区分。与较早样本相比，单次超过 10% 提示，连续两次同一指标超过 10% 告警。无历史样本只记录。共享机器抖动会影响结果，告警不替代独占机验收。固定基准仍可用 `--baseline` 严格判定。
- 以上入口输出 `authova-campaign/v1` 记录，含名称、状态、耗时及有限聚合指标。按进程退出和完成记录共同判定结果，意外中止或未完成清理不能判为通过。
- `make quality-code` 增加运行时事务 range 内直接查询、部分高基数 Ent 查询、字面量 SELECT * 与 OFFSET 检查。UserEvents 现有的至多三路索引查询单独保留。AST 不追踪动态 SQL、别名和跨函数调用，配合真实登录的 SQL 次数预算及账号、标识、刷新主键计划检查使用。API、Go SDK 与控制台生成物沿用 generate-check 和 contract-combination。
