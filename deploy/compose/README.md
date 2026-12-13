# OpsHub Docker Compose 部署

## 文件说明

- `docker-compose.yml`: 单机交付用编排文件
- `.env.example`: 环境变量模板
- `nginx.conf`: 前端容器使用的 Nginx 配置
- `prometheus/prometheus.yml`: Prometheus 配置
- `deploy.sh`: 一键部署脚本
- `ensure-credential-keyring.sh`: 凭据 keyring 生成、校验与轮换脚本（不回显密钥）
- `ensure-desktop-gateway.sh`: 初始化桌面 Gateway 签名密钥与 CredSSP 证书，重复执行复用现有身份
- `configure-logging-readonly.py`: 为已有 Loki 生成专用身份、受限 RBAC 和执行器配置
- `configure-tempo-readonly.py`: 给现有专用只读身份接入指定 Tempo Service，保留已有 Loki 和其他集群配置
- `check-capability-readonly.sh`: 使用待部署后端镜像验证凭据挂载、集群身份和 Loki 连通性
- `install-offline.sh`: 目标主机离线安装脚本
- `package-offline-bundle.sh`: 构建机构建完整离线部署包
- `package-migration-bundle.sh`: 从当前运行中的 OpsHub 实例导出迁移包
- `install-migration-bundle.sh`: 在目标主机恢复数据库并启动容器
- `export-baseline.sh`: 重新导出数据库基线 SQL
- `sql/bootstrap.sql`: 一键部署导入的数据库基线
- `sql/schema.sql`: 表结构导出
- `sql/seed.sql`: 初始化数据导出

## 首次使用

```bash
cp deploy/compose/.env.example deploy/compose/.env
sudo bash deploy/compose/ensure-credential-keyring.sh \
  /var/lib/opshub/secrets/credential-keyring.json
./deploy/compose/deploy.sh
```

`deploy.sh` 只校验 `.env` 中 `OPSHUB_CREDENTIAL_KEYRING_HOST_FILE` 指向的现有文件，
不会隐式生成或覆盖生产密钥。若不使用默认 `/var/lib/opshub`，请先把 `.env` 改为仓库外的
绝对路径，再用同一路径执行生成脚本。keyring 以 `0600` 保存，后端仅通过只读 bind mount 读取。

可选参数：

```bash
./deploy/compose/deploy.sh --with-desktop --with-monitoring
./deploy/compose/deploy.sh --force-reinit-db
./deploy/compose/deploy.sh --image-tag v1.0.0
./deploy/compose/deploy.sh --with-logging
```

## 浏览器远程桌面

桌面采用 IronRDP Web/WASM 和 `devolutions/devolutions-gateway:2026.3.2`。`deploy.sh --with-desktop` 自动初始化 `runtime/desktop-gateway/`，启动仅在 Docker 网络内监听的 `desktop-gateway`。浏览器 WebSocket 经后端校验会话和桌面权限后转发，不开放 Gateway 宿主机端口，也不启用它的独立 WebApp。安装主机需有 `openssl` 和 `flock`。

初始化会生成独立 RSA 签名密钥和 CredSSP 证书：后端只读挂载签名私钥，Gateway 只读挂载对应公钥和 CredSSP 私钥。Gateway 自身数据库保存在独立的可写 `state/` 目录。密钥不写入环境变量，不打印在日志里；重复部署不会重新生成已有密钥。备份时保留整个 `runtime/desktop-gateway/`。

新录像由浏览器捕获画面并上传到后端，保存在 `runtime/desktop-recordings/`，用于操作回放；原始 WebM 可能缺少时长索引，快速跳转取决于浏览器。录制源在浏览器，不能作为服务端独立、不可绕过的审计录像。当前 Gateway Web RDP 路径要求资产明确允许忽略目标 RDP 证书；要求严格证书校验的资产会被拒绝连接，避免静默降低该策略。

文件上传通过 Windows Agent 写入选定的 `C:\` 或 `D:\` 目录，不经过 Gateway 映射盘。需要升级 Agent 到支持文件协议 v2 的版本，并授予用户该资产的文件权限；后端必须能访问 Agent 的文件服务端口（默认 `19100`）。

从 Guacamole 升级时先结束活动桌面会话，备份数据库、凭据 keyring、旧录像目录和部署文件，然后部署匹配版本的前后端与 Gateway。新 Compose 已移除 `guacamole`、`guacd` 服务和 `/guacamole/` 代理；常规 `deploy.sh` 不会自动删除已有孤立旧容器，确认新桌面可用后再移除它们。`runtime/guacamole/` 仍以只读方式挂载到原 `/var/lib/guacamole`，用于读取旧 `.guac` 录像，不能删除或重命名。迁移脚本不打包录像和 Gateway 私钥目录，跨机器时通过私有备份恢复这些目录；迁移包只支持已经升级到 IronRDP 的源应用镜像。

直接使用仓库根目录 Compose 时，先执行 `bash deploy/compose/ensure-desktop-gateway.sh ./data/desktop-gateway`，将现有 `.env` 中 `OPSHUB_DESKTOP_ENABLED` 设为 `true`，再使用 `docker compose --profile desktop up -d`。根目录部署的旧录像保留在 `data/guacamole/`，新录像位于 `data/desktop-recordings/`。`GUACAMOLE_PORT`、`GUACAMOLE_JSON_SECRET_KEY`、`GUACD_IMAGE` 和 `GUACAMOLE_IMAGE` 不再参与新部署。

## 离线部署

如果目标主机能直接拉取 MySQL、Redis 等依赖，或者你只打算手工传前后端镜像：

```bash
./build-images.sh --save
```

把 `deploy/compose/` 目录和镜像包一起传到目标主机后执行：

```bash
sudo bash deploy/compose/ensure-credential-keyring.sh \
  /var/lib/opshub/secrets/credential-keyring.json
./deploy/compose/install-offline.sh \
  --images ./dist/opshub-images-latest.tar \
  --host 192.168.1.10
```

如果目标主机上的镜像不是默认名字，例如带私有仓库前缀，可以显式指定：

```bash
./deploy/compose/install-offline.sh \
  --images ./dist/opshub-images-v1.0.0.tar \
  --backend-image registry.example.com/opshub/opshub-api:v1.0.0 \
  --frontend-image registry.example.com/opshub/opshub-web:v1.0.0
```

如果目标主机完全离线，建议在构建机直接导出完整 bundle：

```bash
./deploy/compose/package-offline-bundle.sh
./deploy/compose/package-offline-bundle.sh --without-monitoring
```

把生成的 `dist/opshub-offline-bundle-<tag>.tar.gz` 传到目标主机，解压后执行：

```bash
tar -xzf opshub-offline-bundle-latest.tar.gz
cd opshub-offline-bundle-latest
sudo bash deploy/compose/ensure-credential-keyring.sh \
  /var/lib/opshub/secrets/credential-keyring.json
./deploy/compose/install-offline.sh \
  --images ./dist/opshub-images-latest.tar \
  --with-desktop \
  --with-monitoring \
  --host 192.168.1.10 \
  --strict-offline
```

如果你把多个 tar 包一起放在 `dist/` 目录，也可以直接让脚本逐个导入：

```bash
./deploy/compose/install-offline.sh --images ./dist --with-desktop --with-monitoring --host 192.168.1.10
```

脚本会自动：

- 导入镜像
- 生成 `deploy/compose/.env`
- 写入后端、前端镜像名
- 可选写入主机地址、端口、密码
- 调用现有 `deploy.sh` 完成数据库初始化和服务启动

安装脚本不会把 keyring 打进离线包，也不会在部署时隐式换钥。首次安装需显式执行一次
`ensure-credential-keyring.sh`；重复执行会校验并复用原文件。

推荐做法：

- 如果目标主机能联网拉取 `mysql`、`redis` 等基础镜像，只传 `deploy/compose/` 和你打好的前后端镜像 tar 即可
- 如果目标主机完全离线，用 `package-offline-bundle.sh` 生成完整包最稳，不要只传镜像 tar
- `package-offline-bundle.sh` 默认会把桌面和监控镜像一起打进去；只有在明确不需要时才传 `--without-desktop` 或 `--without-monitoring`
- 打包进 bundle 不等于部署时自动启用；安装时仍要传 `--with-desktop --with-monitoring`

常用参数：

- `--host`: 把前端和后端访问地址写入 `.env`
- `--frontend-port` / `--backend-port`: 覆盖默认端口
- `--mysql-root-password` / `--redis-password`: 覆盖默认密码
- `--strict-offline`: 要求 MySQL、Redis、Devolutions Gateway、Prometheus 等镜像都已在本机存在，不允许部署时联网拉取

## 迁移当前运行实例到新节点

如果你的目标不是“全新初始化”，而是把当前节点正在运行的 OpsHub 连同数据库一起迁到另一台机器，使用下面这套脚本。

源节点执行：

```bash
./deploy/compose/package-migration-bundle.sh
```

脚本会直接读取当前运行中的这些容器并打包：

- `opshub-backend`
- `opshub-frontend`
- `opshub-mysql`
- `opshub-redis`
- 如果存在，还会自动带上 `opshub-desktop-gateway`、`opshub-prometheus`

打包内容包括：

- 当前实际运行的镜像
- 当前 `.env` 中的部署参数
- MySQL 整库导出
- `docker-compose.yml`、`nginx.conf`、Prometheus 配置
- 目标节点恢复脚本 `install-migration-bundle.sh`

把生成的 `dist/opshub-migration-bundle-<timestamp>.tar.gz` 传到目标节点后执行：

```bash
tar -xzf opshub-migration-bundle-<timestamp>.tar.gz
cd opshub-migration-bundle-<timestamp>
# 通过独立安全通道恢复源节点的同一份 keyring，不能生成新 keyring
sudo install -d -m 700 /var/lib/opshub/secrets
sudo install -m 600 /secure/backup/credential-keyring.json \
  /var/lib/opshub/secrets/credential-keyring.json
./deploy/compose/install-migration-bundle.sh --host 192.168.1.10
```

可选参数：

- `--scheme https`: 对外地址写成 HTTPS
- `--frontend-port` / `--backend-port`: 覆盖默认端口
- `--mysql-root-password` / `--redis-password`: 在目标节点改成新密码
- `--skip-image-load`: 镜像已经提前 `docker load` 过时可跳过

说明：

- 这套迁移脚本不会走旧的 `bootstrap.sql` 初始化逻辑，而是直接导入当前 MySQL 导出的整库数据
- 迁移包故意不包含凭据 keyring；必须通过独立安全通道传输，并与数据库备份配套恢复。恢复脚本缺少 keyring 时会安全失败
- 源后端已配置专用只读执行器时，迁移清单会记录 `WITH_CAPABILITY_READONLY=1`。执行器目录也需通过独立安全通道恢复；目标安装会在停止服务和导入数据库之前检查它，缺失或连通性检查失败就中止
- Redis 不做数据迁移，目标节点会直接启动新 Redis；对 OpsHub 来说这通常没问题
- 如果你还要迁移桌面录屏、Prometheus 历史数据之类的卷数据，需要额外复制对应目录或卷

## 日志查询专用只读配置

日志查询需要已有 Loki、目标 OpsHub 的集群记录，以及独立的 ServiceAccount 凭据。
页面录入的管理员 kubeconfig 不会自动成为日志执行器凭据。镜像文件也不包含这些部署凭据。
主目录和交付目录的 Compose 均使用同一约定：

| 配置 | 值 |
| --- | --- |
| 宿主机目录 | `OPSHUB_CAPABILITY_READONLY_DIR`，默认 `/etc/opshub/capability-readonly` |
| 容器只读挂载 | `/run/secrets/opshub/capability-readonly` |
| 后端环境变量 | `OPSHUB_CAPABILITY_READONLY_EXECUTOR_CONFIG=/run/secrets/opshub/capability-readonly/executors.json` |
| 必须恢复已有凭据 | `.env` 设置 `OPSHUB_CAPABILITY_READONLY_REQUIRED=true` |
| 必须启用日志的集群 | `.env` 设置 `OPSHUB_LOGGING_REQUIRED_CLUSTER_IDS=1,2`，使用目标 OpsHub 数据库中的集群 ID |

首次接入时，在装有 Python 3、kubectl 且具有集群管理权限的机器上执行：

```bash
sudo python3 deploy/compose/configure-logging-readonly.py \
  --kubeconfig /root/.kube/config \
  --cluster-id 1 --namespace logs --service loki-stack --port 3100 \
  --output-dir /etc/opshub/capability-readonly
```

`--cluster-id` 必须是**目标 OpsHub 数据库中的集群 ID**。API 地址必须能从 OpsHub 节点访问；
如管理员 kubeconfig 使用本机地址，可用 `--api-server https://<可达地址>:6443` 指定证书支持的地址。
脚本读取集群 UID 和 CA 指纹，在 Loki 命名空间创建 `opshub-loki-reader-<ID>` 身份，
仅授予读取 `kube-system` 身份信息、GET 指定 Loki Service 代理的权限。
Pod、命名空间候选等业务授权仍使用登录用户自己的 Kubernetes 身份。

脚本先验证专用身份的集群 UID、`/ready` 和标签接口，再原子保存 `executors.json`；
kubeconfig 文件按凭据版本命名，权限为 `0600`，目录为 `0700`。重复执行复用同一身份，
保留其他集群条目；发现同一 ID 已绑定不同集群或目标时拒绝覆盖。它不修改 Loki、Promtail 或 OpsHub 数据库。

如果生成配置的机器不是 OpsHub 节点，通过独立安全通道把整个目录恢复到 OpsHub 节点，保持权限；
在目标 `deploy/compose/.env` 中填写目录并设置 `OPSHUB_CAPABILITY_READONLY_REQUIRED=true`，然后执行：

```bash
./deploy/compose/deploy.sh --with-logging --force-recreate-backend
# 离线安装也支持同样的参数
./deploy/compose/install-offline.sh --images ./dist/opshub-images-latest.tar --with-logging
```

必须同时更新后端镜像与部署文件，新版镜像提供 `opshub capability-readonly check` 命令。
部署检查运行于待启动后端的同一 Compose 挂载和网络环境中，复用正式凭据加载器，检查文件权限、
API 地址、CA、context、集群 UID、Loki ready 和 labels。`--with-logging` 还要求 Loki Service 白名单非空。
多集群部署应设置 `OPSHUB_LOGGING_REQUIRED_CLUSTER_IDS=1,2`：每个指定 ID 都必须存在且有 Loki 授权；
缺少任意一个集群会在网络探测、停止服务或导入数据库前失败。未指定 ID 时只能验证注册表中的现有条目，
不能证明所有需要日志的集群都已配置。迁移打包自动记录源注册表中启用 Loki 的集群 ID（源机器需安装 Python 3），
目标安装合并该清单和目标 `.env` 的要求，防止只恢复部分集群凭据。
没有接入日志的全新安装可以不传此参数；脚本会明确提示未配置日志，不会将 HTTP 健康检查作为日志验收。

完成后，在「日志查询 → 连接设置」选择同一集群和 Service，确认独立/共享数据范围，测试并保存连接。
部署脚本不自动假设日志只来自一个集群。通过完整数据库迁移恢复的既有连接可继续使用。

同一集群、同一 OpsHub 数据库迁移时可复用凭据目录；更换 Kubernetes 集群或 OpsHub 集群 ID 时必须重新生成。
原有手工注册表若使用目录挂载之外的路径，须先整理到上述容器目录，并更新 `kubeconfigPath`，部署检查会校验实际文件。

当前后端只接受直接 bearer token，因此脚本使用手工创建的 ServiceAccount token Secret。
需要轮换时，由集群管理员删除对应 `<ServiceAccount>-token` Secret 后重新运行脚本，再安全同步目录、
重建后端；旧 token 的撤销由 Kubernetes 处理。确认新配置生效后可清理旧版本 kubeconfig。
参见 [Kubernetes ServiceAccount 管理](https://kubernetes.io/docs/reference/access-authn-authz/service-accounts-admin/)。

只读执行器目录不进入离线包、迁移包或镜像。打包脚本附带配置工具与检查工具，迁移清单保留恢复要求。
可单独运行检查（无需启动数据库）：

```bash
docker compose --env-file deploy/compose/.env -f deploy/compose/docker-compose.yml \
  run --rm --no-deps -T --entrypoint /app/opshub backend \
  capability-readonly check --probe --require-loki --cluster-ids 1,2
```

日志连接设置会先检查当前集群的只读配置。缺少配置时显示该集群 ID 和配置步骤，暂停测试和保存；
已配置时可选择该集群注册表中已授权的 Service。命名空间和 Service 不再预填固定值。
例如开发集群 ID 1 已接入，并不代表生产集群 ID 2 已接入：应使用生产集群 kubeconfig，
指定 `--cluster-id 2 --namespace logs --service loki-stack --port 3100` 单独生成配置，再重启后端加载。
页面的错误码分别区分 `LOGGING_READONLY_NOT_CONFIGURED`（缺配置）、`LOGGING_READONLY_CONFIG_INVALID`（配置加载失败）、
`LOGGING_READONLY_CREDENTIAL_INVALID`（凭据认证失败）、`LOGGING_READONLY_PERMISSION_DENIED`（只读授权不足）、
`LOGGING_SERVICE_NOT_ALLOWED`（目标不在授权范围）、`LOGGING_SERVICE_NOT_FOUND`（Service 或接口不存在）和 Loki 不可达/超时。

## Keyring 轮换与旧版密文迁移

轮换前先同时备份数据库和 keyring。下面的第一步新增唯一活动 key，但保留旧 key；重启后端时，
启动迁移会把当前凭据及版本记录重包到新活动 key。确认后端健康启动、迁移无报错并完成凭据完整性验证后，
才执行清理步骤：

```bash
sudo bash deploy/compose/ensure-credential-keyring.sh --rotate \
  /var/lib/opshub/secrets/credential-keyring.json
./deploy/compose/deploy.sh --force-recreate-backend
sudo bash deploy/compose/ensure-credential-keyring.sh --retire-inactive \
  /var/lib/opshub/secrets/credential-keyring.json
```

`--rotate` 和 `--retire-inactive` 都使用同目录临时文件原子替换，保持 `0600`，且不会输出任何
密钥内容。原子替换会产生新 inode，因此轮换后必须用 `--force-recreate-backend` 让容器重新挂载。
`--retire-inactive` 不可在数据库重包完成前执行，否则旧密文将永久无法解密。

从仍使用 V1 密文的旧版本首次升级时，可在受保护的 `.env` 中临时填写
`OPSHUB_CREDENTIAL_LEGACY_KEY`（必须为原 32 字节密钥）。仅启动一次完成 V1→V2 迁移，确认成功后
立即删除该值或恢复为空；不要把它放进命令行、工单、日志或版本库。

## 导出数据库基线

```bash
./deploy/compose/export-baseline.sh
```

脚本会启动临时 MySQL、Redis 容器，并通过本机 Go 启动当前版本后端，导入当前仓库的初始化 SQL，再让后端执行运行时迁移，最后导出最新基线到 `deploy/compose/sql/`。

说明：

- 新主机做全新安装时，`deploy.sh` 实际导入的是 `deploy/compose/sql/bootstrap.sql`
- 只有当你最近又改了数据库结构、初始化数据、运行时迁移，才需要重新执行 `export-baseline.sh`
- 不建议把线上业务数据直接导成“初始化 SQL”再用于新环境首装，除非你的目标就是复制整库数据
