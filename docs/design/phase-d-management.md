# 阶段 D：用户管理与系统设置

依据 [PRD §5.2–5.7](../requirements/backend-v1-prd.md)、[API 契约](../api/frontend-compatibility.md) 及旧 Java `f7d5947ec387cb17170b9a876d9cb71bd775b468` 的实际实现。前置阶段 C 已通过 CI 和独立审查，以 `fcecb5d` 合并；目标生产 SMTP 验证仍为切换条件。

## 边界及任务

| 编号 | 交付范围 | 实现及验收边界 |
| --- | --- | --- |
| D-01 | 登录渠道查询/修改 | `settings` 模块；四开关、参数/权限、并发关闭互斥、缺失配置和事务回滚 |
| D-02 | 系统用户管理 | 先交付分页、创建、编辑、状态、密码；ID 1 保护、authVersion 与在线状态；删除与头像实存储联动 |
| D-03 | 管理端普通用户 | 先交付分页和资料替换；字符串 ID、联系方式唯一性；启停的版本失效语义待确认 |
| D-04 | 服务商设置 | 短信选择及阿里云/腾讯云/SMTP 配置；密钥加密、留空保留、不回传、TLS-only |
| D-05 | 短信模板登记 | 分页筛选、增改删、唯一键与字段校验；不提交云端审核 |
| D-06 | 阶段验收 | 真实 PostgreSQL/Redis、完整 CI、独立审查、前端契约；头像实际文件生命周期随 E 实现，不能用桩冒充 |

各切片独立提交与验证，不把尚未实现的任务写成已完成。阶段 D 未全部验收前不宣称进入阶段 E。

## D-01 设计及测试

- 路由沿用 `GET /api/sys-user/auth-channels` 和 `PUT /api/sys-user/auth-channels/{channel}`；由已实现的系统用户鉴权中间件保护。Handler 校验请求体、两个非空布尔值和大小写不敏感的 phone/email 参数；响应使用既有包装。
- 四个开关直接读取 `sys_config`，不加缓存，认证下次读取即生效。缺失或格式错误返回真实服务器错误，不转为 false。
- Service 显式开启 GORM 事务，Repository 按固定键顺序锁定两个总开关，防止同时关闭手机与邮箱。先判断最终至少一个开启，再更新所选渠道的两个字段；影响行数异常导致事务回滚，不允许隐式插入修补配置。
- 沿用 `40018`（两个渠道不能同时关闭）；`40000` 参数错误；认证失败与越权交给 auth。代码开关关闭不影响密码登录。
- 用真实独占迁移库验证读写、只修改目标行、并发关闭恰好成功一次、配置缺失/非法、第二行写入失败时第一行回滚。HTTP 验证成功包装、非法/缺失参数及认证隔离。测试不用目标生产服务。
- CI 增加独占 settings 测试库，继续使用镜像内 Goose 初始化，不修改已发布迁移。缺环境跳过需明确报告；CI 必须实际执行集成测试。

## D-02 系统账号表单与版本失效

- 依据 PRD §5.2、API 基线、旧 Java `SysUserController`、`SysUserServiceImpl`、管理 DTO、`SysUserMapper.xml` 与前端 `features/systemUsers/api.ts`。在系统用户鉴权组实现 `/sys-users` GET/POST、`/{id}` PUT、`/{id}/status` PATCH、`/{id}/password` PATCH；列表、创建与编辑返回安全资料（数字 ID，已关联头像的 URL，UTC 无后缀时间），状态和密码修改成功返回 null。不挂载需真实文件清理的删除和头像上传。
- 列表默认 page=1/pageSize=10，最多 100；账号/昵称用参数化 ILIKE 搜索，默认 ID 升序，显式时间排序按 ID 同向打破并列；只查展示字段。与普通用户列表共享已核对的查询边界（关键词长度不同），按页批量读取在线标记。创建/编辑回显时单键查询，错误和写后读取失败回滚。
- 创建用数据库 identity、bcrypt 和既有不区分大小写的唯一索引；原值限制用户名20、昵称30、密码8–24 UTF-16单元且最多72字节，再按旧 Java 的 `String.trim()` 处理用户名/昵称，不处理密码首尾空白。写入表单先拒绝非法 UTF-8 和未配对的代理项转义，避免解码替换密码或账号字符。编辑只改用户名和昵称，允许停用账号，用户名冲突/不存在为 `40000`；主键碰撞是数据库错误。响应不应含密码或版本，日志不打印驱动错误原文。
- 拒绝 ID 1 停用。状态写入或密码重置分别用原子 UPDATE 同时递增 `auth_version`，重复状态写入也更新版本，沿用旧 Java 语义；不扩大权限或改变认证校验。bcrypt 在事务之外生成。旧 Session 无需批量删除，鉴权和刷新继续校验账号状态、版本及实际 Session。
- 用真实已迁移 PostgreSQL/Redis 验证分页、并列顺序、在线展示、归一化、大小写唯一、停用/启用与重复写、密码重置、旧 Access/Refresh 失效和 ID 1 保护。仅用可丢弃库和合成凭据；无历史迁移修改。

## D-04 设计及测试

- 本切片接续已验收但被工具审批阻止合并的 D-01；独立分支从 `0681a1b` 切出，不把未合并称为 main 已支持。仅扩展 settings、应用组装、测试和事实文档。
- 核对旧 Java `LoginProviderSettingsController/Service`、四个 UpdateDTO、三个配置 VO 及前端 `features/settings/api.ts`。新增既有 `/login-settings`、`/login-providers/sms/aliyun`、`/login-providers/sms/tencent`、`/login-providers/email` GET/PUT；全部复用系统用户鉴权及有界 JSON 读取。
- 登录方式修改先按与 D-01 一致的顺序锁定两个总开关，再锁短信服务商行；只改两个总开关及服务商，保留验证码开关。至少一个总开关开启，否则 `40018`。GET 解析现存布尔值；PUT 可覆盖旧非法值，但缺行回滚，与旧 Java 一致。
- 服务商配置由独立 `ProviderService` 承担，避免把渠道 Service 扩成万能服务。多行配置在显式 GORM 事务中按键排序锁定、逐行更新；每行必须影响一条，不插入缺失配置。普通字段按旧 DTO 校验与 trim；Secret 必须是非 null 字符串，可空白保留已有密文，非空按原字符串加密，不 trim 密码。
- 复用现有 AES-256-GCM Cipher 与部署凭据密钥。GET/PUT 响应只返回普通配置及 configured 标志，不解密、不返回 Secret 或密文；标志表示配置字段已填写，不表示已经向云端/SMTP 实投。更新失败不写入候选普通字段或密钥。保存配置不发外部消息。
- SMTP PUT 仅允许已确认的 SSL/STARTTLS；旧 NONE 记录可 GET 展示但 `configured:false`，须修改后才能使用，不做静默迁移。端口 1–65535、主机字符、邮箱、长度及用户名/发件人名称控制字符在 HTTP 边界校验。
- 验证正常保存、首次密钥必填、留空保留、随机密文及兼容解密、部署密钥缺失/非法失败、缺行/晚期更新失败全回滚、GET 无密钥、非法配置、权限与 Redis 故障，以及登录设置和单渠道接口交叉并发。测试仅使用可丢弃迁移库、合成凭据和真实 Redis，不访问外部提供商。
- 新用例接入现有 settings 独占库的同一测试生命周期，避免包内多个测试互相修改配置；本机缺依赖时明确 SKIP，真实数据库/Redis/race 门禁仍须最终提交 CI。

## D-05 设计及测试

- 已核对旧 Java `message/SmsTemplateController/Service`、Input/QueryDTO、VO、Mapper SQL 及前端 `features/messages/api.ts`。仅移植本地短信模板登记 CRUD，不实现业务消息通知接口，不发送短信、不向云端提交审核。
- 既有 `GET/POST /api/sys-user/sms-templates`、`PUT/DELETE .../{id}` 由系统用户鉴权保护。模板 ID 为数据库 identity 数字；新增/修改返回完整模板，删除返回 `data:null`，不存在和同服务商编号冲突为 `40000`。跨服务商相同编号允许，由现有唯一约束兜底并发。
- GET 默认 page=1/pageSize=20，page 至多 1000000、pageSize 至多100；显式空值/非法数字/枚举为400。keyword最多100 UTF-16单元，trim后对 name/template_code 做大小写不敏感 LIKE；保留旧 SQL 的通配符语义与 updated_at DESC,id DESC 顺序。空列表必须是 `records:[]`。
- HTTP 边界校验 provider/kind/reviewStatus 白名单、名称80/编号100/内容1000长度，variables为非null数组、最多20项、每项为最多50位ASCII标识符且不能重复；enabled非null必填。普通文本trim；空数组合法，不把null降级为[]。
- 独立 `TemplateService` 显式管理写事务，`templateRepository` 负责既有 GORM 持久化；写后事务内重读，确保返回真实 identity、触发器更新时间和持久化内容。时间按 UTC 解释，响应沿用 Java LocalDateTime 无时区后缀。不修改已发布迁移，不用 AutoMigrate。
- 测试覆盖分页/筛选/稳定排序、输入及身份隔离、唯一冲突/并发、零值false、完整替换、损坏variables JSON如实失败、数据库故障与回滚、删除后现有通知外键自动置空且不丢通知数据。沿用 settings 独占测试库生命周期，不向目标环境写数据。

## D-03 分页与资料编辑

- 依据 PRD §5.3.1–5.3.2、API 基线、旧 Java `UserAccountQueryDTO`、`UpdateUserAccountDTO`、`UserAccountServiceImpl`、`UserAccountMapper.xml` 和前端 `features/users/api.ts`。实现 `GET /api/sys-user/users` 和 `PUT /api/sys-user/users/{id}`，在 app 的系统用户鉴权组挂载，复用 auth 的联系方式规范化、有界 JSON、在线键和安全错误处理；管理用例为独立的小 Service，不更改登录或会话逻辑。
- 列表默认 1/10、每页至多 100、页码为旧端正 int32；按状态筛选、按 ID 与创建时间同向排序，关键词匹配四列，保留旧 LIKE 通配符；只读取安全字段。在线状态按页一次 Redis MGET，停用者离线，依赖错误不伪装为离线。
- 编辑允许停用账号，只完整替换昵称/手机号/邮箱；沿用 `40000` 不存在和 `40017` 唯一冲突。显式事务内更新安全字段、重读数据库实际时间和在线标志；在线查询失败时回滚，保持旧 Java 事务语义。JSON ID 为十进制字符串，不查出密码或密码版本到响应路径。
- 隔离 PostgreSQL/Redis 测试覆盖权限、无缓存在线/到期、停用离线、排序与分页、精确大整数 ID、规范化、部分字段不变和唯一冲突回滚。无 schema 变更或目标库写入。

### D-03 启停语义待确认

- 固定旧 Java 提交 `f7d5947` 的 `backend/src/main/resources/mapper/user/UserAccountMapper.xml` 中 `updateStatus` 每次写状态时递增 `password_version`（包括重复写入相同状态）；Go API 基线 §启用或停用普通用户明确不改版本、不主动删除 Redis Session。此事不只是响应差异：Go 认证同时检查状态和版本；按文档只写状态时，启用后仍未过期、未注销的旧 Session/Token 可以再次有效；保留 Java 行为则这些凭证不会恢复。
- 待确认以旧 Java 的撤销行为还是已确认文档的仅状态行为为准。建议保留 Java 撤销行为以免切换时旧凭证恢复；在确认前不挂载启停路由、不改文档对外契约或认证边界。分页、编辑及其他独立任务不受此项阻塞。
