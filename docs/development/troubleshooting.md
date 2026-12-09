# Atlas Go 后端排障手册

## 排查顺序

1. 先拿到发生问题的时间、接口、版本号和响应头中的 X-Request-ID。
2. 使用 request_id 搜索同一次请求的访问日志和业务日志。
3. 查看服务启动日志，确认配置校验和依赖初始化是否成功。
4. 根据错误定位 PostgreSQL、Redis、SQL 查询或业务模块。
5. 先在测试环境复现并增加测试，再修改代码。

## PostgreSQL 连接失败

检查：

- ATLAS_DATABASE_URL 是否正确，网络和 DNS 是否可达。
- 数据库用户是否有目标 schema 的必要权限。
- PostgreSQL 是否达到连接数上限。
- TLS、证书和连接参数是否符合部署环境。
- 连接池 MaxOpenConns、MaxIdleConns 和 ConnMaxLifetime 是否合理。

不要把完整连接串复制到工单或日志，因为其中可能包含密码。

## Redis 连接失败

Redis 当前为可选依赖。若配置了 ATLAS_REDIS_ADDR，启动时会执行 PING；连接失败会导致启动失败。检查地址、密码、DB 编号和网络策略。

## 数据库迁移失败

- 停止后续应用部署。
- 查看 Goose 输出和数据库日志。
- 不删除 Goose 迁移记录，不直接修改已执行迁移。
- 确认失败迁移是否在事务中回滚，以及是否留下非事务性 DDL 影响。
- 在隔离数据库复现，修复后新增迁移或制定向前修复方案。

## HTTP 请求问题

检查 X-Request-ID 是否在响应头中，日志是否包含相同 request_id。对外响应不应包含 SQL、堆栈、密码或内部连接信息。
