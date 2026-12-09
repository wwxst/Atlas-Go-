# 文件存储需求

## 1. 支持范围

第一阶段只支持两种存储方式：

- local：服务器本地目录。
- aliyun：阿里云 OSS。

缩略图、水印、私有文件签名 URL 和通用网盘不属于第一阶段。

## 2. 全局配置

- storage.type 表示后续新上传使用的存储方式。
- 本地存储根目录由部署配置指定，不写入数据库。
- 阿里云凭据由服务端保存并加密；密钥由部署环境提供。
- 配置查询只返回 configured 状态，不返回 AccessKeyId、Secret 或其他明文凭据。
- 切换存储方式前，必须验证目标方式的必要配置可用。

## 3. OSS 空间管理

- Atlas 只绑定和管理已有 Bucket，不负责创建或删除云端 Bucket。
- 绑定时校验 Bucket 名称、真实 Region 和实际 ACL。
- 当前前端契约只提供公共读（PublicRead）选项；Go 版本不得擅自开放公共读写或私有模式。
- 默认空间只能有一个。
- 默认空间或仍被文件引用的空间禁止删除。
- 删除 Atlas 中的绑定记录不得删除云端 Bucket。
- 自定义访问域名必须为 HTTPS 域名，不接受任意请求 URL、Object Key 或查询参数。

## 4. 文件记录与访问

文件记录至少保存：

- 文件 ID。
- 实际存储 provider。
- OSS 空间 ID（本地文件为空）。
- 存储路径或 Object Key。
- MIME 类型。
- 文件字节数。
- 创建和更新时间。

文件的读取、删除必须依据文件记录中的实际 provider、空间和路径，不能依据当前全局 storage.type 推断。

## 5. 上传与清理

- 校验文件真实内容，不信任客户端声明的 MIME 和扩展名。
- 头像仅接受当前接口契约支持的 JPG、PNG、WEBP，限制文件大小和像素数量。
- 远程文件写入和数据库事务分开处理，避免长时间占用数据库事务。
- 文件写入成功但元数据保存失败时，清理新文件。
- 新头像引用提交成功后，才清理旧头像。
- 物理删除失败时保留文件元数据，不能伪装成已删除。
- 清理异常不得覆盖最初的业务失败原因。

## 6. 安全要求

- 浏览器不得获得 OSS AccessKey。
- 服务端 OSS 凭据采用最小权限。
- 公共读取只开放头像等明确允许公开访问的对象。
- 不允许匿名写入或删除对象。
- 生产 Bucket 的 ACL、Bucket Policy 和 RAM 权限必须在真实云账号中审核；代码检查不能替代云端审计。
- 文件访问响应应设置正确 Content-Type、Content-Length 和 X-Content-Type-Options: nosniff。


## 7. 现有数据约束参考

以下约束来自旧后端 PostgreSQL schema 和存储设计；Go 实现迁移时应逐项核对真实 schema：

- 本地文件根目录由 UPLOAD_DIR 指定。
- 阿里云凭据加密密钥由 STORAGE_ENCRYPTION_KEY 提供，Base64 解码后为 32 字节。
- 旧实现使用 AES-256-GCM；每次加密生成 12 字节随机 nonce，并保留认证标签。
- 加密主密钥不得写入 PostgreSQL；配置查询不得回传凭据明文。
- Bucket 名称唯一；Region 保存云厂商真实 Region ID。
- storage_file.storage_key 限制为 1–1023 个 UTF-8 字节，size_bytes 不得为负数。
- 本地文件记录 provider=local 且 space_id 为空；OSS 文件记录 provider=aliyun 且 space_id 非空。
- 旧头像接口只接受 JPG、PNG、WEBP，最大 2 MB、最多 1600 万像素；Go 实现若要调整限制，必须同步前端和 API 契约。
- 头像访问只开放 GET/HEAD；OSS 头像以 HTTPS 地址重定向。

旧存储文档和后续实施记录在部分细节上曾出现差异。当前前端实际只暴露 PublicRead 选项，因此本文件以公共读为第一阶段契约；任何放宽 ACL 的改动都必须先核对真实前端代码、后端实现和云端权限，不得只根据旧计划文档开放公共写入。
