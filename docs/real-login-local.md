# authova-real-login-local-v1

本轮只完成独立本地登录入口源码与纯检查。**尚未构建、部署、实际登录；当前运行健康未知。** 既有 `55484837ca46998fab9c99ee56f2f0d548ba25ef` 的 MySQL-first 四项工程 CI 已成功，不再列为待办，也不覆盖当前未提交入口。

## 唯一执行边界与固定时间账

以下为后继资源窗口的精确 argv；本轮没有运行。必须由根已有 **cleanenv capture** 外层串行执行并监督整个进程组。原始 wrapper 不提供通用 manager，也不能单独当作有界执行器。prepare/build/up 的原始 issued/deadline、环境白名单、TERM/Wait/KILL/Wait及退出/晚到判定由该受审外层持有；本轮不改旧 `local_test.py` 或全局工具。

| 顺序/阶段 | argv（仓库根；也可用绝对路径） | 单次总预算，包含其cleanup/记账 |
| --- | --- | --- |
| 1 初始化 | `scripts/real-login-local.sh init` | 60秒 |
| 2 编译已有Go RP | `scripts/real-login-local.sh prepare-rp` | 120秒 |
| 3 Core OCI构建 | `scripts/real-login-local.sh build-core` | 600秒 |
| 4 Console OCI构建 | `scripts/real-login-local.sh build-console` | 600秒 |
| 5 Compose config及常驻启动 | `scripts/real-login-local.sh up` | 180秒 |
| 6 状态 | `scripts/real-login-local.sh status` | 30秒 |
| 7 真实协议验收 | 下列accept argv | 300秒 |

逐阶段上限合计1890秒（31分30秒），**不是自动续期或重试授权**。若外层另有整计划deadline，阶段必须取与父deadline的交集，不得为了完成本表增加父预算。构建缓存缺失、网络未授权或阶段失败，保存失败并停止相关阶段，不延长capture、不减断言。实际根capture的语法仍以其现有受审入口为准，本文不发明一个可绕过capture的执行器。

```sh
# 仅在根capture已签发这次accept的原始时钟参数、资源窗口开放后执行：
scripts/real-login-local.sh accept \
  --clock-domain host-monotonic \
  --issued-monotonic-ns "$ISSUED_NS" \
  --deadline-monotonic-ns "$DEADLINE_NS"
```

`ISSUED_NS`/`DEADLINE_NS`必须是外层这次accept最初签发的host `time.monotonic_ns()`整数，同内核/同单调时钟域，不是UTC或另一台机器/容器的值；原始跨度至多300秒。若上层跨度更小直接传原值，子进程不重签、不重算`now+300`。缺参数、错domain、未来issued、过期、超300跨度或无cleanup余量直接拒绝，不能隐式生成默认deadline。机器重启后旧monotonic参数失效，需根重新发起新attempt而非续原attempt。参数是受审调用合同，不声称字符串本身可证明跨机时钟一致。

HTTP超时为`min(20秒, 原deadline-now-12秒)`，每次redirect再收紧；POSIX主线程绝对alarm同时中断慢headers/body等阻塞。TOTP主动等待、RP只读就绪poll、Mailpit只读poll均扣同一个原始工作余额，不再创建10秒/90秒子窗；无余额立即失败，不认证重试。账本记录admission/platform wait、platform/Console、provision、RP spawn/readiness、mail注册/OIDC、password/OIDC、每个HTTP及wait的开始/结束单调时间与状态；中间阶段不生成可续的相对总窗。

工作在原deadline前12秒停止，优先给自有RP cleanup：**TERM → Wait≤5秒 → 必要KILL → 最后Wait≤3秒**，每个timeout同时截断到原deadline前4秒。只使用本次`Popen`正句柄，无PID扫描/进程名kill；无正句柄则not_started。真实Wait未完成、晚到或deadline耗尽一律UNKNOWN，不把发出signal/poll当成Wait成功；已完成协议而cleanup UNKNOWN也不能交付finite_pass。最后4秒保留结果落盘/外层接账；fsync/内核若仍晚到，根capture必须按自己的原deadline判UNKNOWN，不能仅凭磁盘result签通过。RP本身已有15秒请求context，不据此声称它有独立CGT实现：本driver监督其整个存活期，并在原窗口内终止/Wait。

## 环境、联网输入与资源

RP使用完全新建的五项环境：固定`PATH=/usr/bin:/bin`、`LANG=C`、`HOME/TMPDIR=本attempt私密目录`、固定`AUTHOVA_DEMO_CONFIG=该attempt/rp.json`。不读父环境的values，不继承provider/token/proxy/SSL或任意AUTHOVA变量；纯检查只注入自己合成canary。不会把配置口令当env值或消息输出。

prepare/build/up由根cleanenv capture提供受审环境，不能使用登录shell的完整继承环境。其白名单仅包含根已核的可执行搜索路径、独立HOME/TMP/LANG、明确Go缓存目录、明确本机Docker context/config定位及原始CGT元数据等必要字段；具体值由根capture绑定，不自动保留任意环境名。provider/token、任意proxy、SSL覆盖、npm凭据不得因父进程有值而进入。wrapper只补固定fixture参数（development、43200–43202、MySQL、镜像tag、GOMAXPROCS=2/-p=2），不能替代这一外层白名单。

`up`已改为`--no-build --pull never`；缺image必须失败，不隐式下载。两次build显式`--pull=false`，**仅禁止主动刷新base，不保证缺base不会拉取，也不禁止Dockerfile RUN联网**；禁止把它描述为离线构建。本轮既未核OCI缓存，也无实际下载授权。后继需要根明确允许的输入包括：Dockerfile固定digest的Go/Alpine基础层，compose里MySQL/Valkey/Mailpit镜像；Go module proxy/checksum与可能的Go toolchain输入；Alpine APK CA包与Console npm lock依赖（registry.npmjs.org及lock里明确地址）。缓存命中未知；若要严格离线，须根在现有capture/受审构建环境施加无网络边界并验证所需缓存，否则不运行build，不临时安装/关校验/扩大联网。

请求知港之后一个串行增量预算**4GiB提案**，不当硬保证。六新常驻容器硬限合计2432MiB；初始化SQL客户端128MiB、migrate/bootstrap384MiB按既有依赖完成；宿主临时RP建议另留256MiB但不是硬容器限额。构建峰值未知，磁盘建议预留6GiB未实测。Go并行2。根执行前必须重新核Docker VM可用内存和现存服务、43200–43203占用；六容器新增可能不足，不能用历史617MiB单点采样做峰值承诺，也不能停别的服务腾空间。

## 独立状态与真实协议范围

wrapper从任意cwd定位本仓，复用`compose.test.yaml`但状态固定新`.local-test/real-login-v1`（0700/0600），幂等创建随机`authova-login-v1-<hex>` project名、独立主密钥、Console key、Valkey mTLS/ACL fixtures、平台bootstrap身份。MySQL/Mailpit卷只归新project，不借Lab/旧迁移/个人实例配置与密钥，不重建旧数据、不`down -v`。通用.env模板的有效URL/端口由wrapper固定覆盖，必须使用wrapper保持一致。

- Core `http://127.0.0.1:43200`，Console `http://127.0.0.1:43201`，Mailpit `http://127.0.0.1:43202`；验收期间宿主临时RP `http://127.0.0.1:43203`。
- 内部Core8080、Console8090、MySQL3306、Valkey6379、Mailpit SMTP1025/UI8025；DB/cache不开放宿主端口。
- Core/独立Worker/Console/MySQL/Valkey/Mailpit完成up后常驻供联调；accept退出只终止自己的临时RP，不能停止Compose。`down`另行安排且保卷。
- 受限运行账号仅本schema DML；DDL由migrate持有；Valkey关闭default且强制mTLS/ACL；Console不持Core DB/主密钥。v1/001/checksum及已有业务文件不变。

accept经真实服务执行平台password+TOTP、Console独立password+新TOTP、me/CSRF拒绝/合法logout/匿名拒绝；新合成App与独立confidential Client；已有Go RP生成state/nonce/S256；Authova flow邮箱challenge→独立Worker→本地Mailpit真实投递→verify/register设置随机密码→consent→真实RP回调；然后全新CookieJar真实password再授权，与注册subject比对。Mailpit只是本地收件器，不代表外部厂商成功。

`cmd/demo-rp`复用go-oidc/oauth2验证RS256签名、精确issuer/client audience、有效期、nonce、ID/access-token绑定与UserInfo subject，不新增手写JWT verifier、不把ID Token作为API凭据。driver额外检查flow CSRF、RP HttpOnly/Lax Cookie、callback/state重放拒绝。跨origin显式Authorization/Cookie/Proxy-Authorization/CSRF等敏感header拒绝；CookieJar源请求的unredirected Cookie绝不转发，目标请求交CookieJar按目标path重新选择，保正常RP→Core→RP（没有显式敏感header的）流程。

每次attempt私密文件使用O_EXCL/0600及file+parent fsync，既有失败不覆盖；result包含安全check/phase/cleanup和原始时钟元数据，不保存Cookie/token/密码/raw响应。RP配置/合成用户文件含秘密但仅0600；RP日志为私密xb新建，禁止复制进公开feed。

**范围仍为Console平台管理员password/TOTP + 普通用户独立RP OIDC。** `console/cmd/authova-console/app_oidc.go:appOAuth/appLogin`的私有Core URL与canonical issuer可达性、显式App管理角色/MFA是后继真实产品缺口，不以普通RP通过宣称Console App管理员OIDC完成，不把合成用户自动提权。HTTP开发Cookie不Secure，保留HttpOnly/Lax/Origin/CSRF；生产HTTPS/CA/可达canonical issuer必须另行验收，禁止skipTLS。RP内存session随退出失效，非生产BFF或全局SSO退出实现。示例页Mailpit footer仍是旧演示端口，人工使用上述43202，本轮不改前端。

## 纯检查、失败历史与交付 pins

本轮实际执行：Shell `sh -n`、Python AST、16项纯检查（真实Request+mock跨origin负控、CookieJar源Cookie不转发、own-canary环境、缺deadline拒绝、原预算/HTTP/睡眠/alarm、正句柄bounded cleanup与晚到/缺Wait UNKNOWN、O_EXCL/fsync、phase失败保留等）。没有启动HTTP监听器或实际RP/DB/容器，不把mock cleanup当真实进程回收成绩。

保留历史：原4项离线检查通过；最初Ruby2.6不接受aliases参数，再次旧Psych不能解析Compose既有plain scalar，均失败；不强改旧Compose，Compose config依赖后继真实Docker CLI。此次扩充初次12项出现一个Mock无context-manager错误，修正纯测试stub后，最终16项通过。工程CI公开证据SHA为`3f776cea83ba58238e093c7670bf4b1a3ff3ebd904e2123e5cb898c2ff72b50a`，四job成功，不重新请求GitHub或运行CI。

本轮无init/build/install/OCI/DB/真实HTTP/重型suite/浏览器、无commit/push；HEAD仍55484837。本仓器林AGENTS/.agents及安装lock保留，不归本任务stage。脚本三份SHA如下；本文原SHA由owner进度和本次回执持有（避免自引用hash）：

- `scripts/real-login-local.sh`: `18a58de2113dde1a2cfea28e53a276e9c605365a6d5b46cd593c2cf84538c5bd`

- `scripts/real_login_local.py`: `c2cda003c2741e5705edad5454964730f9b72f56d220530776417580cbbc7c8e`

- `scripts/tests/test_real_login_local.py`: `19cb287160af27e1309cd9a3a5742b4714f00a24e14388b55dde519df8aaa8de`
