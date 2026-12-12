# Atlas API 兼容契约（旧 Java 后端基线）

> 状态：迁移基线。本文档以现有前端类型、旧 Java 后端实际实现和旧接口文档交叉核对；Go 后端完成实现并通过真实联调前，不代表 Go 已支持这些接口。

## 基础约定

- 基础地址：`http://localhost:8080`
- 请求和响应编码：UTF-8
- 登录、注册、Refresh、发送验证码和重置密码接口，以及 GET/HEAD `/files/{id}` 公开访问；其他接口需要 `Authorization: Bearer <accessToken>`。
- 系统用户接口使用 `SCOPE_admin`，普通用户接口使用 `SCOPE_user`。
- 资源接口只接受 Access Token，Refresh 接口只接受 Refresh Token。
- 普通用户 `id` 由后端生成 Snowflake ID，个人资料、用户列表及编辑响应统一返回十进制字符串（如 `"9007199254740993"`）。客户端保留字符串并原样传入路径参数，不能转换为 JavaScript `number`；系统用户及存储 ID 仍使用原有数字契约。

## 统一响应

成功响应：

```json
{
  "code": 200,
  "msg": null,
  "data": {}
}
```

失败响应：

```json
{
  "code": 40101,
  "msg": "账号或密码错误",
  "data": null
}
```

分页接口的 `data` 结构：

省略 `page`、`pageSize` 时使用默认值；显式传入空值、非数字或越界值返回 400，不转换为服务器错误。

```json
{
  "total": 1,
  "page": 1,
  "pageSize": 10,
  "records": []
}
```

## Token 与会话

两类账号共用一套 Token 机制。

| Token | 默认有效期 | 用途 |
|-------|------------|------|
| Access Token | 30 分钟 | 调用业务接口 |
| Refresh Token | 30 天 | 换取新的 Access Token |

公共 claims：

| claim | 值 |
|-------|----|
| `sub` | 账号主键的字符串形式 |
| `accountType` | `SYS_USER` 或 `USER` |
| `sessionId` | 当前登录会话 |
| `scope` | `admin` 或 `user` |
| `tokenType` | `access` 或 `refresh` |

普通用户 Token 额外包含 `passwordVersion`；系统用户 Token 额外包含 `authVersion`。系统用户的 `auth_version` 在重置密码或更改状态时递增，Access Token 每次访问管理接口都与数据库中的当前状态和版本核对；状态禁用或版本过期返回统一 401。Refresh 同时校验 Token、Redis Session 和数据库版本。密码重置、停用以及之后重新启用都会使所有旧设备的 Access/Refresh Token 失效，重新启用后必须重新登录。

- 每次登录或注册生成新的 `sessionId`，会话写入 `auth:session:{accountType}:{sessionId}`，TTL 为 Refresh Token 有效期。
- Refresh Token 在同一个 Session 生命周期内保持不变，不做轮换。
- 退出登录删除当前 Redis Session；已签发的 Access Token 和 Refresh Token 在后续受保护请求中立即失效（已经通过鉴权的并发在途请求不被追溯中断）。Logout 路由只跳过资源服务器的会话检查，控制器仍验证 Access Token 签名、issuer、有效期和账号类型，因此同一未过期 Token 重复退出仍返回成功；其他受保护请求均检查 Redis 会话，Redis 不可用时不能绕过校验。
- 修改或重置密码会递增 `password_version`，旧 Refresh Token 因版本不一致无法续期。

### 超级管理员

全新数据库初始化 SQL 将第一条系统用户记录写入空的自增表，因此初始管理员 ID 为 `1`。ID `1` 固定为超级管理员，不能停用或删除；后端以统一 `40000` 业务错误响应并提示原因，管理端同时禁用对应操作。不会通过重设已有数据库的自增值来变更账号 ID。

## 系统用户

系统用户以数据库表 `sys_user` 为命名基准，后端请求与响应类型统一使用 `SysUser` 前缀，使用用户名和密码登录。

旧版开发环境曾使用固定初始管理员凭据。Go 版本不得在源码、迁移或公开文档中写入可复用默认密码；首次初始化必须通过受控方式设置管理员凭据。

### 登录

```http
POST /api/sys-user/auth/login
Content-Type: application/json
```

请求：

```json
{
  "username": "admin",
  "password": "password"
}
```

成功响应 `data`：

```json
{
  "accessToken": "<accessToken>",
  "refreshToken": "<refreshToken>"
}
```

登录失败返回 `40101`。账号被禁用返回 `40302`。登录 IP 或账号窗口限流、或 BCrypt 并发保护达到上限时返回 HTTP `429` 和业务码 `42901`；该响应不携带 Token。

登录成功后由管理端再调用 `GET /api/sys-user/auth/me` 获取资料。

### 登录保护指标

```http
GET /api/sys-user/auth/login-metrics
Authorization: Bearer <accessToken>
```

仅 `SCOPE_admin` 可调用。返回当前 BCrypt 校验并发数、校验次数、累计校验耗时、Semaphore 拒绝次数和 Redis 限流次数；不包含账号、IP、密码或 Token。

### 刷新 Access Token

```http
POST /api/sys-user/auth/refresh
Content-Type: application/json
```

请求：

```json
{ "refreshToken": "<refreshToken>" }
```

成功响应 `data`：

```json
{ "accessToken": "<newAccessToken>" }
```

Refresh Token 无效、过期或会话已失效统一返回 `40104`。

### 退出登录

```http
POST /api/sys-user/auth/logout
Authorization: Bearer <accessToken>
请求必须携带当前系统用户的有效 Access Token。Session 已删除时，使用同一个未过期 Token 重复调用仍返回成功；Refresh Token、普通用户 Token 和无效/过期 Token 均拒绝。
```

无请求体。删除当前会话，接口保持幂等。成功响应 `data` 为 `null`。

### 当前系统用户

```http
GET /api/sys-user/auth/me
Authorization: Bearer <accessToken>
```

成功响应 `data`：

```json
{
  "id": 1,
  "username": "admin",
  "nickname": "系统管理员"
}
```

### 系统用户列表

```http
GET /api/sys-user/sys-users?page=1&pageSize=10&keyword=admin&status=1
Authorization: Bearer <accessToken>
```

查询参数：

| 参数 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `page` | 否 | `1` | 页码，最小值 `1` |
| `pageSize` | 否 | `10` | 每页数量，范围 `1-100` |
| `keyword` | 否 | 空 | 按账号或昵称模糊搜索，最多 30 个字符 |
| `status` | 否 | 空 | `0` 禁用，`1` 正常；不传查询全部 |
| `createdAtOrder` | 否 | 空 | `asc` 创建时间升序，`desc` 降序；不传按 ID 升序。同一创建时间按 ID 同向排序 |

`records` 对应 `SysUserListVO`，字段为 `id`、`username`、`nickname`、`avatar`、`status`、`online`、`createdAt`、`updatedAt`。`online` 为布尔值，不会返回密码字段。

### 新增系统用户

```http
POST /api/sys-user/sys-users
Authorization: Bearer <accessToken>
Content-Type: application/json
```

```json
{
  "username": "operator",
  "password": "password123",
  "nickname": "运营人员",
  "status": 1
}
```

密码必须为 8 到 24 个字符；登录账号由数据库唯一约束保证唯一。

### 编辑系统用户

```http
PUT /api/sys-user/sys-users/{id}
Authorization: Bearer <accessToken>
Content-Type: application/json
```

请求体为 `username`、`nickname`，不修改状态和密码；状态通过启停用接口维护。

### 上传系统用户头像

```http
POST /api/sys-user/sys-users/{id}/avatar
Authorization: Bearer <accessToken>
Content-Type: multipart/form-data
```

表单字段 `file` 接收真实可解码的 JPG、PNG 或 WEBP 文件，最大 2MB、最多1600万像素。以实际图片内容判断格式，不信任请求 MIME 或文件后缀。成功响应返回更新后的系统用户数据，其中 `avatar` 为 `/files/{id}`，数据库保存对应文件 ID。上传根据全局配置选择本地或默认 OSS 空间；切换方式后旧头像仍使用原目的地。

### 文件访问

GET/HEAD `/files/{id}` 无需 Token。本地头像返回图片原始字节、真实 MIME、Content-Length 和 `X-Content-Type-Options: nosniff`；OSS 头像返回 302，指向空间的 HTTPS 访问域名或默认 OSS 域名。文件记录、本地文件或记录引用的存储空间不存在均返回 404。该公开入口只服务系统头像上传文件，不提供通用文件上传。

## 存储管理

以下接口均要求 `SCOPE_admin`，前缀 `/api/sys-user/storage`，沿用统一响应。

| 方法 | 路径 | 请求 | 响应 data |
| --- | --- | --- | --- |
| GET | `/settings` | 无 | `{storageType}` |
| PUT | `/settings` | `{storageType: "local"或"aliyun"}` | `{storageType}` |
| GET | `/oss/credentials` | 无 | `{configured: boolean}`，不回传 AccessKeyId 或 Secret |
| PUT | `/oss/credentials` | `{accessKeyId,accessKeySecret}` | `{configured: true}` |
| GET | `/spaces` | `page`、`pageSize` | `PageResult<StorageSpaceVO>` |
| POST | `/spaces` | `{bucketName,regionId,accessPermission[,accessKeyId,accessKeySecret]}` | `StorageSpaceVO` |
| POST | `/spaces/sync` | 无 | `{syncedCount}`，本次新增及地域更新的绑定数 |
| PUT | `/spaces/{id}/default` | 无 | `StorageSpaceVO` |
| PATCH | `/spaces/{id}/domain` | `{accessDomain}` | `StorageSpaceVO` |
| DELETE | `/spaces/{id}` | 无 | null |

当请求同时携带 `accessKeyId` 和 `accessKeySecret` 时，服务端先用候选凭据验证账户、新 Bucket 及所有已绑定空间的地域和访问权限，再在同一事务中提交凭据与绑定；验证或绑定失败不会保存候选凭据。未携带凭据时沿用已保存凭据。

`StorageSpaceVO` 字段为 `id`、`bucketName`、`regionId`、`accessDomain`、`isDefault`、`createdAt`、`updatedAt`。默认页码1、每页15条，页码至少1，每页1～100；显式空值或越界值返回400。地域输入接受 `cn-hangzhou` 或 `oss-cn-hangzhou`，保存及返回统一为 `oss-cn-hangzhou`，只支持页面已列出的30个标准地域。

凭据两个字段均必填、最多128个可见 ASCII 字符，保存前验证账号能查询 Bucket，并验证新凭据可访问全部已绑定空间（地域一致即可；同步绑定的私有 Bucket 不因 ACL 使凭据更新失败）；启用 OSS 时默认空间还必须为公共读。若验证期间绑定空间或地域发生变化，本次更新要求刷新后重试。Secret 用部署密钥加密后保存，任何查询均不返回凭据明文。部署密钥缺失或非法时，凭据保存返回500及明确的中文配置说明，本地功能仍可使用。

绑定只接入现有 Bucket，必填 accessPermission；当前前端只提供 `public-read`，服务端只允许实际 ACL 为公共读（`public-read`），禁止公共读写和匿名写入。必须校验真实地域及 ACL，不创建或删除云端 Bucket，也不修改云端 ACL。设置默认空间和切换为 OSS 时重新校验凭据、默认空间、地域及公共读权限；同一时间只有一个默认空间。未配置凭据或未选择空间不能切换 OSS。

同步遍历云端 Bucket 分页，不自动删除已有绑定、不改变默认空间或自定义域名。非支持地域的 Bucket 不加入新绑定；已绑定 Bucket 地域变化时，有文件引用则拒绝同步，无引用则更新真实地域。未变化的绑定不计入 `syncedCount`。

访问域名可为空（null或空字符串）；非空须为 HTTPS origin，可带末尾斜杠或443端口，保存时规范化，不允许路径、查询参数、片段或登录凭据。只用于图片重定向，不作为 OSS SDK 请求地址。默认空间或仍有文件引用的空间不能删除；删除只解除本系统绑定。

### 启用或停用系统用户

```http
PATCH /api/sys-user/sys-users/{id}/status
Authorization: Bearer <accessToken>
Content-Type: application/json

{"status": 0}
```

`status` 必填，`0` 停用，`1` 启用。非法状态、目标不存在或尝试停用 ID 1 返回 `40000`。成功返回 `code: 200, data: null`；即使状态未变，也递增 `auth_version`，使旧 Access Token 与 Refresh Token 失效。

### 重置系统用户密码

```http
PATCH /api/sys-user/sys-users/{id}/password
Authorization: Bearer <accessToken>
Content-Type: application/json
```

```json
{ "password": "new-password123" }
```

### 删除系统用户

```http
DELETE /api/sys-user/sys-users/{id}
Authorization: Bearer <accessToken>
```

删除目标不存在时返回 `40000`；初始超级管理员 ID 1 不能被删除。删除成功后同步清理该账号引用的头像文件，清理失败不影响账号删除结果，但会记录告警。

### 普通用户列表

```http
GET /api/sys-user/users?page=1&pageSize=10&keyword=138&status=1
Authorization: Bearer <accessToken>
```

由系统用户访问，查询参数为 `page`、`pageSize`、`keyword`、`status`、`createdAtOrder`，分页结构与系统用户列表相同；`keyword` 最多 50 个字符，匹配用户号码、手机号、邮箱或昵称；`createdAtOrder` 支持 `asc` 创建时间升序和 `desc` 降序，不传时按创建时间倒序。同一创建时间按 ID 同向排序。`records` 对应 `UserAccountListVO`，字段为 `id`、`userNo`、`phone`、`email`、`nickname`、`avatar`、`status`、`online`、`createdAt`、`updatedAt`，不会返回密码和密码版本字段。

### 管理端编辑普通用户

```http
PUT /api/sys-user/users/{id}
Authorization: Bearer <accessToken>
Content-Type: application/json
```

```json
{
  "nickname": "新昵称",
  "phone": "13800138000",
  "email": null
}
```

仅 `SCOPE_admin` 可调用，允许编辑禁用的普通用户。昵称去除首尾空白后必填，最多 50 个字符；
手机号、邮箱为完整替换值，`null`、空字符串或纯空白均表示清空，必须至少保留一种联系方式。
手机号按现有规则校验 11 位中国大陆号码；邮箱去除首尾空白、转为小写，最多 100 个字符并校验格式。
管理员直接修改联系方式无需验证码；用户本人仍通过原换绑接口验证旧、新联系方式验证码。
该接口不受认证渠道开关限制，也不会修改 `id`、`userNo`、`status`、密码、密码版本、头像或创建时间。

成功响应 `data` 为与列表相同的 `UserAccountListVO`，包含数据库实际保存的资料和更新时间。
重复提交相同值成功。用户不存在返回 `40000` / `用户不存在`；格式或缺少联系方式返回 `40000`；
手机号或邮箱被其他账号占用返回 `40017` / `该手机号或邮箱已被绑定`，整次更新不生效。

系统用户和普通用户列表的 `online` 字段均表示账号最近 3 分钟内是否有经过认证的 API 活动。该状态按账号共享，多设备共用同一在线状态；已停用账号返回 `false`。

### 启用或停用普通用户

```http
PATCH /api/sys-user/users/{id}/status
Authorization: Bearer <accessToken>
Content-Type: application/json

{"status": 0}
```

仅 `SCOPE_admin` 可调用。`status` 必填，`0` 表示停用，`1` 表示启用。每次成功写入（包括重复提交相同状态）都原子更新状态并递增 `password_version`；不改密码或其他用户资料。成功返回 `code: 200, data: null`；非法状态或用户不存在返回 `40000`。

停用后不能登录、访问受保护的用户接口或续期。旧 Access Token 和 Refresh Token 在重新启用后也不会恢复，必须重新登录。接口不主动批量删除 Redis Session；与状态修改重叠的认证请求以实际读到的数据库状态和版本为准。

## 渠道配置

`sys_config` 保存 4 个布尔配置：

| key | 说明 |
|-----|------|
| `auth.phone.enabled` | 手机号注册、登录和绑定是否可用 |
| `auth.phone.code.enabled` | 手机验证码是否可用 |
| `auth.email.enabled` | 邮箱注册、登录和绑定是否可用 |
| `auth.email.code.enabled` | 邮箱验证码是否可用 |

渠道总开关关闭时，该渠道所有普通用户认证能力不可用；验证码开关关闭时，只禁止验证码能力，密码登录仍可使用。

配置缺失或格式不正确属于服务器故障，返回 500，不按渠道关闭处理。

### 查询渠道配置

```http
GET /api/sys-user/auth-channels
Authorization: Bearer <accessToken>
```

成功响应 `data`：

```json
{
  "phoneEnabled": true,
  "phoneCodeEnabled": true,
  "emailEnabled": true,
  "emailCodeEnabled": true
}
```

### 修改渠道配置

```http
PUT /api/sys-user/auth-channels/{channel}
Authorization: Bearer <accessToken>
Content-Type: application/json
```

`channel` 取 `phone` 或 `email`。

请求：

```json
{
  "enabled": false,
  "codeEnabled": false
}
```

手机和邮箱总开关不能同时关闭，否则返回 `40018`。

## 邮箱与短信登录服务商配置

以下接口均要求 `SCOPE_admin`。配置保存在 `sys_config`；SMTP 密码、阿里云 AccessKey Secret 和腾讯云 SecretKey 使用 `STORAGE_ENCRYPTION_KEY` 对应的 AES-256-GCM 密钥加密。查询接口只返回 `passwordConfigured`、`accessKeySecretConfigured` 或 `secretKeyConfigured`，不会返回密钥明文。更新时密钥字段留空表示保留已有密钥；首次配置必须填写。

### 登录方式与短信服务商选择

```http
GET /api/sys-user/login-settings
PUT /api/sys-user/login-settings
Authorization: Bearer <accessToken>
Content-Type: application/json
```

响应与请求字段：

```json
{
  "phoneLoginEnabled": true,
  "emailLoginEnabled": true,
  "smsProvider": "aliyun"
}
```

`smsProvider` 取 `aliyun` 或 `tencent`。两个登录总开关不能同时关闭；更新时在同一数据库事务中锁定并更新，验证码开关保持原值。

### 阿里云短信配置

```http
GET /api/sys-user/login-providers/sms/aliyun
PUT /api/sys-user/login-providers/sms/aliyun
Authorization: Bearer <accessToken>
Content-Type: application/json
```

PUT 请求：

```json
{
  "accessKeyId": "your-access-key-id",
  "accessKeySecret": "your-access-key-secret",
  "signName": "Atlas",
  "templateCode": "SMS_123456"
}
```

GET 响应字段为 `accessKeyId`、`signName`、`templateCode`、`accessKeySecretConfigured`、`configured`。Secret 不回传。短信发送使用阿里云 Dysmsapi `SendSms` RPC API，验证码作为 `code` 模板变量传入。

### 腾讯云短信配置

```http
GET /api/sys-user/login-providers/sms/tencent
PUT /api/sys-user/login-providers/sms/tencent
Authorization: Bearer <accessToken>
Content-Type: application/json
```

PUT 请求：

```json
{
  "secretId": "your-secret-id",
  "secretKey": "your-secret-key",
  "sdkAppId": "1400000000",
  "signName": "Atlas",
  "templateId": "100001",
  "region": "ap-guangzhou"
}
```

`region` 当前允许 `ap-guangzhou`、`ap-shanghai`、`ap-beijing`、`ap-chengdu`、`ap-hongkong`、`ap-singapore`。GET 响应字段为 `secretId`、`sdkAppId`、`signName`、`templateId`、`region`、`secretKeyConfigured`、`configured`。SecretKey 不回传。短信发送使用腾讯云 SMS `SendSms` API 和 TC3-HMAC-SHA256 签名。

### SMTP 邮箱配置

```http
GET /api/sys-user/login-providers/email
PUT /api/sys-user/login-providers/email
Authorization: Bearer <accessToken>
Content-Type: application/json
```

PUT 请求：

```json
{
  "host": "smtp.example.com",
  "port": 465,
  "username": "sender@example.com",
  "password": "smtp-app-password",
  "fromAddress": "no-reply@example.com",
  "fromName": "Atlas",
  "security": "SSL"
}
```

Go 的 PUT 请求中 `security` 仅接受 `SSL` 或 `STARTTLS`，禁止旧 Java 支持的 `NONE`。STARTTLS 未成功升级至经过验证的 TLS 连接时必须发送失败，不得退回明文。GET 响应字段为 `host`、`port`、`username`、`fromAddress`、`fromName`、`security`、`passwordConfigured`、`configured`，不回传密码。SMTP 连接、读取和写入超时均为 5 秒。

### 短信模板登记

以下接口均要求 `SCOPE_admin`，模板必须先在阿里云或腾讯云控制台创建；这里仅登记本地模板资料，不向服务商提交审核。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/sys-user/sms-templates?page=1&pageSize=20` | 分页查询；支持 `keyword`、`provider`、`kind`、`reviewStatus` 筛选 |
| POST | `/api/sys-user/sms-templates` | 登记模板 |
| PUT | `/api/sys-user/sms-templates/{id}` | 修改模板 |
| DELETE | `/api/sys-user/sms-templates/{id}` | 删除本地模板登记 |

模板字段为 `id`、`provider`、`name`、`templateCode`、`kind`、`content`、`variables`、`reviewStatus`、`enabled`、`updatedAt`。模板 ID 由 PostgreSQL 生成并沿用数字 JSON；同一服务商的 `templateCode` 唯一，跨服务商可相同。类型分别为 `provider=aliyun|tencent`、`kind=verification|notification|marketing`、`reviewStatus=pending|approved|rejected`。

- 分页默认 `page=1,pageSize=20`，页码至多 1000000、每页至多100；keyword最多100个 UTF-16 单元，忽略首尾空白，对名称/编号作大小写不敏感 LIKE，保留 `%`/`_` 通配符语义。排序为 `updated_at DESC,id DESC`。
- 名称/编号/内容必填且分别最多80/100/1000个 UTF-16 单元，保存时 trim；variables 必须是非 null 数组，最多20个不重复的 ASCII 标识符（字母或下划线起始，后续字母/数字/下划线，最多50位），空数组合法；enabled 必须是非 null 布尔值。
- 新增/完整替换返回保存后的模板，`updatedAt` 沿用 UTC 的无时区后缀 LocalDateTime 字符串；删除成功返回 `data:null`。编号重复或目标不存在返回 `40000`；数据库故障和损坏的变量 JSON 不伪装为空列表。


### 验证码发送实现

普通用户 `POST /api/user/auth/send-code` 继续执行既有渠道开关、场景资格、60 秒发送锁、每日 10 次上限、5 分钟有效期及错误 5 次失效规则。手机号验证码通过当前选定的短信服务商发送；邮箱验证码通过 SMTP 发送。服务商未配置或发送失败时接口返回服务器错误，不会伪装成发送成功。

生产默认使用真实服务商发送。仅在显式设置环境变量 `AUTH_CODE_SENDER=dev` 时使用不发送外部消息的开发模拟实现；不得在生产环境启用该模式。

## 普通用户

普通用户使用手机号或邮箱注册、登录，不再使用用户名。联系方式在写入和查询前统一规范化：手机号去除首尾空格并校验 11 位中国大陆手机号；邮箱去除首尾空格并转为小写。

新注册账号的内部主键使用 Snowflake ID；`userNo` 保持独立生成的对外展示号码。多实例部署时必须为 `app.id-generator.datacenter-id` 和 `worker-id` 分配唯一组合，两个配置均取 `0`～`31`，单实例本地开发默认均为 `0`。

### 发送验证码

```http
POST /api/user/auth/send-code
Content-Type: application/json
```

请求：

```json
{
  "target": "13800138000",
  "targetType": "PHONE",
  "scene": "LOGIN"
}
```

`targetType` 取 `PHONE` 或 `EMAIL`；`scene` 取 `REGISTER`、`LOGIN`、`RESET_PASSWORD`、`REBIND_OLD`、`REBIND_NEW`。

场景资格：

| scene | 资格 |
|-------|------|
| `REGISTER` | 目标尚未注册 |
| `LOGIN`、`RESET_PASSWORD` | 目标已经注册 |
| `REBIND_OLD` | 目标属于当前正常用户，需携带普通用户 Access Token |
| `REBIND_NEW` | 当前用户状态正常且目标尚未绑定，需携带普通用户 Access Token |

规则：

- 同一 `scene + targetType + target` 60 秒内只能发送一次，否则返回 `40012`；
- 每个 `targetType + target` 每日最多发送 10 次，超过返回 `40013`；
- 验证码 5 分钟有效；校验成功即消费，连续错误 5 次后失效，新发送的验证码重新计算失败次数。

成功响应 `data` 为 `null`。

### 注册

```http
POST /api/user/auth/register
Content-Type: application/json
```

请求：

```json
{
  "target": "13800138000",
  "targetType": "PHONE",
  "code": "123456",
  "password": "optionalPassword"
}
```

`password` 可选；有值时长度为 8～72 个字符且 UTF-8 编码不超过 72 字节。成功响应 `data` 为双 Token：

```json
{
  "accessToken": "<accessToken>",
  "refreshToken": "<refreshToken>"
}
```

Go 服务先提交账号，再创建 Redis Session。注册返回 `500/50000` 或成功响应丢失时，不能据此判断账号是否已创建。可以先用原密码登录；未设置密码时，需重新申请 `LOGIN` 验证码，不能用 `REGISTER` 验证码登录。确认未注册时，再申请新的 `REGISTER` 验证码。不要自动重放注册或发送验证码，也不要把密码登录失败当作未注册。

已注册目标再次注册或申请 `REGISTER` 验证码返回 `400/40015`，提示使用密码或登录验证码登录。客户端按 `code` 分支，不匹配 `msg` 文案。`40015` 不证明上次请求成功，也不表示当前请求已认证。

### 登录

```http
POST /api/user/auth/login
Content-Type: application/json
```

密码登录：

```json
{
  "target": "13800138000",
  "targetType": "PHONE",
  "password": "password"
}
```

验证码登录：

```json
{
  "target": "user@example.com",
  "targetType": "EMAIL",
  "code": "123456"
}
```

`password` 与 `code` 必须且只能提供一个，否则返回 `40000`。成功响应 `data` 为双 Token。

登录失败返回 `40101`；账号被禁用返回 `40303`；没有密码的账号只能使用验证码登录。

密码登录输入最多 72 个字符且 UTF-8 编码不超过 72 字节，超限返回 `40000`；不套用创建密码时的最小长度要求。

### 刷新 Access Token

```http
POST /api/user/auth/refresh
Content-Type: application/json
```

请求与响应结构同系统用户 Refresh；失败返回 `40104`。

### 重置密码（忘记密码）

```http
POST /api/user/auth/reset-password
Content-Type: application/json
```

请求：

```json
{
  "target": "13800138000",
  "targetType": "PHONE",
  "code": "123456",
  "newPassword": "newPassword"
}
```

成功响应 `data` 为 `null`。目标未注册返回 `40016`。

### 退出登录

```http
POST /api/user/auth/logout
Authorization: Bearer <accessToken>
请求必须携带当前普通用户的有效 Access Token。Session 已删除时，使用同一个未过期 Token 重复调用仍返回成功；Refresh Token、系统用户 Token 和无效/过期 Token 均拒绝。
```

无请求体，删除当前会话，接口保持幂等。

### 个人资料

```http
GET /api/user/me
Authorization: Bearer <accessToken>
```

成功响应 `data`：

```json
{
  "id": "9007199254740993",
  "userNo": "123456",
  "phone": "13800138000",
  "email": null,
  "nickname": "普通用户",
  "avatar": null,
  "status": 1,
  "createdAt": "2026-09-10T10:00:00"
}
```

不返回密码和密码版本。

### 修改个人资料

```http
PUT /api/user/me
Authorization: Bearer <accessToken>
Content-Type: application/json
```

请求：

```json
{
  "nickname": "新昵称",
  "avatar": "https://example.com/avatar.png"
}
```

只修改 `nickname` 和 `avatar`；手机号和邮箱必须走换绑接口。`nickname` 必填，最多 50 个字符；`avatar` 最多 255 个字符，可为空。

### 修改密码

```http
PUT /api/user/me/password
Authorization: Bearer <accessToken>
Content-Type: application/json
```

请求字段与忘记密码相同（`target`、`targetType`、`code`、`newPassword`），但 `target` 必须属于当前用户。修改成功后旧 Refresh Token 失效。

### 换绑手机号

```http
PUT /api/user/me/phone
Authorization: Bearer <accessToken>
Content-Type: application/json
```

请求：

```json
{
  "oldTarget": "old@example.com",
  "oldTargetType": "EMAIL",
  "oldCode": "123456",
  "newPhone": "13900139000",
  "newCode": "654321"
}
```

服务端确认旧联系方式属于当前用户，依次校验并消费两个验证码，然后在数据库事务中更新手机号。新手机号已被绑定返回 `40017`。

### 换绑邮箱

```http
PUT /api/user/me/email
Authorization: Bearer <accessToken>
Content-Type: application/json
```

结构同换绑手机号，将 `newPhone` 改为 `newEmail`。

## 输入约束

| 字段 | 约束 |
|------|------|
| `targetType`、`oldTargetType` | `PHONE` 或 `EMAIL` |
| `code`、`oldCode`、`newCode` | 6 位数字 |
| 注册 `password`、`newPassword` | 8～72 个字符，且 UTF-8 编码不超过 72 字节 |
| 普通用户登录 `password` | 非空且不超过 72 个字符 / UTF-8 字节；短密码参与验证，错误返回 `40101` |
| 系统用户登录 `password` | 非空且不超过 24 个字符 |
| `nickname` | 最多 50 个字符 |
| `avatar` | 最多 255 个字符，可为空 |

## 错误码

| HTTP | 业务码 | 名称 | 说明 |
|------|--------|------|------|
| 400 | `40000` | `BAD_REQUEST` | 请求参数不正确 |
| 400 | `40010` | `AUTH_CHANNEL_DISABLED` | 该登录方式暂不可用 |
| 400 | `40011` | `CODE_FUNCTION_DISABLED` | 验证码功能暂不可用 |
| 400 | `40012` | `CODE_SEND_TOO_FREQUENT` | 验证码发送过于频繁 |
| 400 | `40013` | `CODE_SEND_LIMIT_EXCEEDED` | 今日验证码发送次数已达上限 |
| 400 | `40014` | `VERIFICATION_CODE_INVALID` | 验证码无效或已过期 |
| 400 | `40015` | `TARGET_ALREADY_REGISTERED` | 该手机号或邮箱已注册 |
| 400 | `40016` | `TARGET_NOT_REGISTERED` | 该手机号或邮箱尚未注册 |
| 400 | `40017` | `TARGET_ALREADY_BOUND` | 该手机号或邮箱已被绑定 |
| 400 | `40018` | `CANNOT_DISABLE_ALL_CHANNELS` | 手机号和邮箱不能同时关闭 |
| 401 | `40101` | `INVALID_CREDENTIALS` | 账号或密码错误 |
| 401 | `40102` | `LOGIN_STATUS_INVALID` | 登录状态无效或已过期 |
| 401 | `40104` | `REFRESH_TOKEN_INVALID` | 刷新令牌无效或已过期 |
| 403 | `40301` | `ACCESS_DENIED` | 没有权限访问该接口 |
| 403 | `40302` | `SYS_USER_DISABLED` | 系统用户已禁用 |
| 403 | `40303` | `USER_DISABLED` | 普通用户已禁用 |
| 500 | `50000` | `INTERNAL_SERVER_ERROR` | 服务器内部异常 |


---

迁移来源：`https://github.com/wwxst/atlas-console/blob/main/backend/docs/api.md`。本文档是兼容目标，不是 Go 版本完成状态。
