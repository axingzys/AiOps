# OpsHub 全新离线安装

本发布包用于在 `192.168.1.30` 独立部署当前版本 OpsHub。包内包含固定版本的所有镜像、Compose 和干净的数据库初始化 SQL。业务数据、旧数据卷、旧凭据和旧 keyring 均不迁入。

目标主机需要 Linux x86_64、Docker，以及 bash、openssl、sha256sum、gzip、curl、flock、python3。缺少 Docker Compose v2 插件时，安装器会使用包内 `tools/docker-compose` 安装到 `/usr/local/lib/docker/cli-plugins/`；已存在可用插件时直接复用。应用已经在镜像中编译完成，目标主机无需 Go、Node.js 或访问镜像仓库。

| 服务 | 宿主机端口 | 容器端口 |
| --- | --- | --- |
| Web / API 代理 | 42880 | 80 |
| 后端 API | 42881 | 9876 |
| MySQL | 42882 | 3306 |
| Redis | 42883 | 6379 |
| Desktop Gateway | 不发布 | 7171 |
| Prometheus | 42885 | 9090 |

项目名为 `opshub-clean30`，使用自己的网络和 named volumes，不占用其他项目的数据卷。浏览器桌面由 IronRDP 与 Devolutions Gateway 2026.3.2 提供。Gateway 仅在 Docker 网络内提供服务，所有浏览器连接都经过后端会话授权，不启用独立 WebApp。

## 安装

解压发布包并进入解压后的目录，先核验整个发布包，再运行安装器：

```bash
sha256sum --check --strict checksums.sha256
bash install.sh --host 192.168.1.30
```

安装器会再次验证校验和、加载 `images.tar.gz`、确认所有固定版本镜像均在本地，并启动所有服务。Compose 的 `pull_policy: never` 和安装器的 `--pull never` 禁止联网拉镜像。

首次安装自动生成独立的 MySQL / Redis 密码、JWT 密钥、Gateway 签名密钥和 CredSSP 证书与凭据 keyring，`.env` 和私钥权限均为 `0600`；它们不会出现在安装器输出中。管理员账号为 `admin`，随机初始密码仅保存于 `secrets/initial-admin-password`（权限 `0600`），由服务器管理员在本机读取。再次运行会复用现有 `.env`、keyring、Gateway 身份、初始化密码与数据卷，不重新导入 SQL，也不删除数据库。

桌面录像由浏览器采集并上传，用于回放，不属于服务端独立审计录像。当前 Web RDP 仅支持明确允许忽略目标 RDP 证书的资产；严格校验资产拒绝连接。文件直接上传到 Windows 指定目录需要文件协议 v2 Agent、用户文件权限以及后端到 Agent 文件端口的连通性。新录像保存在 `runtime/desktop-recordings/`；升级时保留 `runtime/guacamole/` 的旧 `.guac` 录像只读挂载，并备份 `runtime/desktop-gateway/` 中的密钥。旧 Guacamole 容器在确认新桌面可用后手工移除。

安装成功后访问：

- 前端：<http://192.168.1.30:42880>
- API 健康检查：<http://192.168.1.30:42881/health>
- Swagger：<http://192.168.1.30:42881/swagger/index.html>
- Prometheus：<http://192.168.1.30:42885>

## 数据库初始化与持久化

安装器保留发布包中 `sql/bootstrap.sql` 的原始内容与校验和，使用镜像内的密码散列工具将唯一管理员密码改成随机密码，并生成私有的 `runtime/bootstrap.sql`。MySQL 的全新 named volume 首次启动时读取此文件的只读挂载，创建当前版本所需表和管理员、角色、菜单等系统基础数据。MySQL 健康检查使用 TCP 查询 `sys_user`，只有初始化脚本执行完成后的正式 MySQL 服务才会通过。后端等待 MySQL / Redis 健康后启动，并执行自身的幂等数据库迁移。

MySQL / Redis / Prometheus 各自使用独立 named volume；应用日志、Nginx 日志、数据库备份、终端录像、桌面文件和监控发现文件保存在本目录的 `runtime/` 中。凭据 keyring 位于 `secrets/credential-keyring.json` 并只读挂载给后端。备份数据库时必须同时保存对应 keyring。复制发布文件升级时保留 `.env`、`secrets/` 与整个 `runtime/`。

只读日志执行器默认未配置。后续需要连接已有 Loki / Kubernetes 时，在 `runtime/capability-readonly/` 中配置该新部署的专用只读身份；不要复制旧环境业务数据来启用它。

## 可选服务与运维

桌面与监控默认启用，首次安装也可以选择关闭：

```bash
bash install.sh --without-desktop --without-monitoring
```

安装器将选项写入 `.env`、保持后端功能开关一致，并停止本项目中对应的可选服务。关闭桌面后，Nginx 仍能启动。重新启用时，将 `.env` 的 `COMPOSE_PROFILES` 改成 `desktop,monitoring`，再运行安装器。

所有运维命令均指定本发布包的配置文件和项目名：

```bash
docker compose --project-name opshub-clean30 --env-file release.env --env-file .env -f docker-compose.yml ps
docker compose --project-name opshub-clean30 --env-file release.env --env-file .env -f docker-compose.yml logs --tail 100 backend
docker compose --project-name opshub-clean30 --env-file release.env --env-file .env -f docker-compose.yml stop
docker compose --project-name opshub-clean30 --env-file release.env --env-file .env -f docker-compose.yml start
```

停止容器不会删除数据卷。请勿使用 `down -v`，该命令会删除本项目数据库及其他 named volumes。
