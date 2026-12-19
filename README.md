# banana-note API

本机单人笔记存储：Go / Gin / Gorm / PostgreSQL。三个接口为创建、读取和带修订检查的手动保存。接口设计源在文档工作区 `docs/api/notes.md`；本仓库测试样例是验证证据。

## 本地启动（PowerShell）

1. 复制 `.env.example` 为 `.env`，设置本地密码和 `DATABASE_URL`。URL 中的密码需按 URI 编码，数据库环境变量中的密码保留原值。`.env` 不提交。
2. 启动 Docker Desktop，运行 `docker compose up -d postgres`。
3. 运行 `./scripts/dev.ps1 tools` 安装固定 goose v3.27.0 到 `.tools/`。
4. 运行 `./scripts/dev.ps1 migrate`，再用 `./scripts/dev.ps1 status` 核对版本。
5. 运行 `./scripts/dev.ps1 run`。服务监听 `127.0.0.1:8080`，web 的 Vite 转发 `/api`。

脚本固定 Go 1.25.0，并把构建缓存、临时文件放到本仓库忽略目录。服务本身从环境变量读取配置，不自动迁移。PostgreSQL 使用 18.3，数据卷挂到 `/var/lib/postgresql`；重建容器不删除卷。不要使用 `docker compose down -v` 清理笔记。

## 验证

`./scripts/dev.ps1 test` 执行单元测试、HTTP 测试及 vet。真实数据库测试需要先创建专用库 `banana_note_test` 并对其运行同一迁移，然后设置 `TEST_DATABASE_URL`；未设置时集成测试会明确跳过，不能当成验证通过。集成测试只接受 `127.0.0.1/banana_note_test`，只清理它们生成的随机 ID。

备份使用 `pg_dump -Fc`，恢复使用 `pg_restore` 到另一个空测试库并核对内容。首个迁移禁用自动 down，防止误删正文；有数据后应先备份再审议迁移/恢复。

日志包含路由、状态码与耗时，不记录正文或连接地址。API 仅接受本机 Host 和配置的本机写请求 Origin，不适合直接对公网开放。
