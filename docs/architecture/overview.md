# Atlas Go 总体架构

## 1. 架构结论

第一阶段采用**模块化单体**：一个 Go 服务进程、一个 PostgreSQL 主数据库、一个 Redis 实例。按业务域划分内部包，保持依赖方向清晰，但不把每个模块拆成独立服务。

选择单体的原因是当前业务规模和团队协作方式不需要分布式部署。微服务会额外引入服务发现、网络故障、分布式事务、部署编排和观测成本，不是第一阶段的收益点。

## 2. 逻辑结构

~~~text
Atlas Console (React)
        |
        | HTTP + JSON
        v
Gin Router / Middleware
        |
        v
HTTP Handler
        |
        v
Application Service
   |          |
   |          +------ Redis
   |
   +---------------- PostgreSQL (GORM / SQL)
   |
   +---------------- External Providers
                          |-- SMTP
                          |-- Aliyun SMS
                          |-- Tencent SMS
                          |-- Aliyun OSS
~~~

当前最小工程骨架已实现 cmd/api、app、config、platform/database、platform/cache、platform/logging 和 platform/httpserver。业务 Handler、Service、Repository 与具体业务模块按需求逐步增加，不预先创建空目录。Handler 负责 HTTP 边界；Service 负责业务规则和事务；Repository 负责数据库访问。Redis、短信、邮件和 OSS 通过明确的基础设施接口接入，不允许 Handler 直接操作外部依赖。

## 3. 建议目录

目录是实现时的起点，不要求为了目录齐全而预先创建空包。

~~~text
cmd/
  api/
    main.go
internal/
  app/                 启动装配和生命周期
  config/              环境变量与配置校验
  transport/
    http/
      handler/
      request/
      response/
  platform/
    database/          GORM 与 PostgreSQL 连接
    cache/              Redis 客户端
    logging/            slog 结构化日志
    httpserver/         Gin 路由与健康检查
      middleware/
    mail/
    sms/
    oss/
  auth/                登录、Token、Session、验证码
  admin/               系统用户管理
  user/                普通用户管理与个人资料
  settings/            登录渠道、短信和邮件配置
  storage/             本地文件、OSS 和文件元数据
  audit/               必要的登录与管理员操作记录
migrations/            Goose SQL migrations
configs/               非敏感默认配置示例
docs/
~~~

每个实际存在的业务模块都必须维护 README.md，记录模块职责、入口、调用关系、依赖、数据/API 边界和测试方式。不要机械创建所有目录或空 README；只有出现真实代码和调用方时再创建相应包。不要用一个无边界的 common、utils 包收纳业务逻辑。

## 4. 模块职责

| 模块 | 职责 |
| --- | --- |
| auth | 两类账号认证、验证码、JWT、Refresh、Logout、Redis Session |
| admin | 系统用户列表、创建、编辑、状态、密码重置、头像 |
| user | 普通用户注册、登录后的资料、密码、联系方式和管理端维护 |
| settings | 手机/邮箱登录开关、短信服务商、SMTP、短信模板 |
| storage | 本地文件、OSS 凭据、空间绑定、文件元数据和头像访问 |
| audit | 必要的登录记录和管理员关键操作记录 |
| platform | 数据库、Redis、日志、外部服务客户端和公共配置 |
| transport/http | 路由、中间件、请求绑定、响应和 HTTP 错误映射 |

## 5. 依赖方向

~~~text
HTTP Handler
     |
     v
Application Service
     |
     +---- Repository interface ----> PostgreSQL implementation
     |
     +---- Cache interface ---------> Redis implementation
     |
     +---- Provider interface -------> SMTP / SMS / OSS implementation
~~~

- Handler 不包含业务事务和 SQL。
- Service 不依赖 Gin 的 Context；使用标准 context.Context。
- Repository 不依赖 HTTP 请求或响应类型。
- 业务模块不直接读取环境变量。
- 接口在需要隔离外部依赖或有真实替换点时定义，避免为每个 struct 都机械创建 interface。
- 依赖由启动装配层构造并注入，不在业务函数中创建全局连接。

## 6. 数据与状态边界

- PostgreSQL 是账号、系统配置、文件元数据和业务记录的事实来源。
- Redis 保存有过期时间的登录 Session、验证码、发送频率控制等临时状态。
- 文件字节保存在本地目录或 OSS；PostgreSQL 只保存文件元数据和实际位置。
- 不将 Redis 当作唯一持久化数据库。
- 不将外部服务调用放在长数据库事务中。
- 跨 PostgreSQL 和 Redis 的操作明确处理部分失败，不宣称存在不存在的分布式事务。

## 7. 运行与部署

Go 后端作为一个独立服务部署，配置通过环境变量或部署注入的配置文件提供。数据库和 Redis 由部署环境提供；本地开发可以使用 Docker Compose，但生产数据卷不得被开发或测试脚本清理。

健康检查至少区分：
- liveness：进程是否存活。
- readiness：PostgreSQL、Redis 等关键依赖是否满足服务接流量的条件。

第一阶段不建设自动更新平台。构建、镜像和部署方式在 Go 服务启动实现时再依据现有 Atlas 部署环境确定。
