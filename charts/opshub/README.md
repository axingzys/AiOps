# OpsHub Helm Chart

OpsHub 的官方 Helm Chart，用于在 Kubernetes 上部署 OpsHub 运维管理平台。

## 前置条件

- Kubernetes 1.24+
- Helm 3.0+
- PV provisioner（如需持久化存储）
- Ingress Controller（如需外部访问）

## 安装

### 方式一：本地安装

```bash

# 克隆项目
git clone https://github.com/ydcloud-dy/opshub.git
cd opshub

# 先创建由外部密钥系统管理的凭据密钥环 Secret（推荐）
kubectl create namespace opshub
kubectl -n opshub create secret generic opshub-credential-keyring \
  --from-file=credential-keyring.json=/secure/path/credential-keyring.json

# 安装时显式引用 Secret
helm install opshub ./charts/opshub \
  --namespace opshub \
  --set credentialEncryption.existingSecret=opshub-credential-keyring

# 使用自定义配置安装
helm install opshub ./charts/opshub \
  --namespace opshub \
  -f my-values.yaml \
  --set credentialEncryption.existingSecret=opshub-credential-keyring
```

### 方式二：指定参数安装

```bash
helm install opshub ./charts/opshub \
  --namespace opshub \
  --create-namespace \
  --set ingress.hosts[0].host=opshub.mycompany.com \
  --set mysql.auth.rootPassword=MySecurePassword \
  --set server.jwtSecret=my-jwt-secret-key \
  --set credentialEncryption.existingSecret=opshub-credential-keyring
```

## 卸载

```bash
helm uninstall opshub -n opshub
kubectl delete namespace opshub
```

## 配置参数

### 全局配置

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `global.storageClass` | 全局存储类 | `""` |
| `global.imagePullPolicy` | 镜像拉取策略 | `IfNotPresent` |
| `global.imagePullSecrets` | 镜像拉取密钥 | `[]` |

### 后端配置

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `backend.replicaCount` | 副本数 | `2` |
| `backend.image.repository` | 镜像仓库 | `ydcloud/opshub-backend` |
| `backend.image.tag` | 镜像标签 | `latest` |
| `backend.resources.requests.memory` | 内存请求 | `256Mi` |
| `backend.resources.requests.cpu` | CPU 请求 | `100m` |
| `backend.resources.limits.memory` | 内存限制 | `512Mi` |
| `backend.resources.limits.cpu` | CPU 限制 | `500m` |

### 前端配置

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `frontend.replicaCount` | 副本数 | `2` |
| `frontend.image.repository` | 镜像仓库 | `ydcloud/opshub-frontend` |
| `frontend.image.tag` | 镜像标签 | `latest` |
| `frontend.resources.requests.memory` | 内存请求 | `64Mi` |
| `frontend.resources.requests.cpu` | CPU 请求 | `50m` |

### 凭据加密密钥环

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `credentialEncryption.existingSecret` | 引用预先创建、由外部密钥系统管理的 Secret | `""` |
| `credentialEncryption.secretKey` | Secret 内保存完整 keyring JSON 的键名 | `credential-keyring.json` |
| `credentialEncryption.keyringJSON` | 受保护的离线渲染可显式传入完整 keyring JSON；不能与 `existingSecret` 同时配置 | `""` |

必须且只能配置 `existingSecret` 或 `keyringJSON` 之一。Chart 不会读取集群状态，也不会在
`helm template` / Argo CD / Flux 渲染期间随机生成密钥，因此相同输入会得到稳定输出；缺少密钥环时
模板会直接失败。生产环境应备份凭据数据库与 keyring Secret，并将两者作为同一恢复单元管理。
丢失 keyring 将导致历史凭据永久无法解密。

推荐预先创建 Secret，再通过 `credentialEncryption.existingSecret` 引用：

```bash
sudo bash deploy/compose/ensure-credential-keyring.sh \
  /secure/path/credential-keyring.json
kubectl -n opshub create secret generic opshub-credential-keyring \
  --from-file=credential-keyring.json=/secure/path/credential-keyring.json

helm upgrade --install opshub ./charts/opshub \
  --namespace opshub --create-namespace \
  --set credentialEncryption.existingSecret=opshub-credential-keyring
```

确需离线生成包含 Secret 的清单时，用 `--set-file` 从受保护文件读取，避免把密钥放进命令行或
普通 values 文件。渲染结果本身含有 Secret，必须按敏感文件保护且不得提交到 Git：

```bash
helm template opshub ./charts/opshub \
  --namespace opshub \
  --set-file credentialEncryption.keyringJSON=/secure/path/credential-keyring.json \
  > /secure/path/opshub-rendered.yaml
```

### MySQL 配置

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `mysql.enabled` | 是否启用内置 MySQL | `true` |
| `mysql.auth.rootPassword` | root 密码 | `OpsHub@2024` |
| `mysql.auth.database` | 数据库名 | `opshub` |
| `mysql.persistence.enabled` | 是否启用持久化 | `true` |
| `mysql.persistence.size` | 存储大小 | `20Gi` |

### Redis 配置

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `redis.enabled` | 是否启用内置 Redis | `true` |
| `redis.auth.password` | 密码 | `OpsHub@Redis` |
| `redis.persistence.enabled` | 是否启用持久化 | `false` |

### 外部数据库配置

当 `mysql.enabled=false` 时使用：

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `externalDatabase.host` | 主机地址 | `""` |
| `externalDatabase.port` | 端口 | `3306` |
| `externalDatabase.database` | 数据库名 | `opshub` |
| `externalDatabase.username` | 用户名 | `root` |
| `externalDatabase.password` | 密码 | `""` |

### 外部 Redis 配置

当 `redis.enabled=false` 时使用：

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `externalRedis.host` | 主机地址 | `""` |
| `externalRedis.port` | 端口 | `6379` |
| `externalRedis.password` | 密码 | `""` |

### 服务器配置

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `server.mode` | 运行模式 | `release` |
| `server.httpPort` | HTTP 端口 | `9876` |
| `server.jwtSecret` | JWT 密钥 | `opshub-jwt-secret-...` |
| `server.jwtExpire` | JWT 过期时间 | `24h` |

### Ingress 配置

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `ingress.enabled` | 是否启用 Ingress | `true` |
| `ingress.className` | Ingress 类名 | `nginx` |
| `ingress.hosts[0].host` | 主机域名 | `opshub.example.com` |
| `ingress.tls` | TLS 配置 | `[]` |

## 常见配置示例

### 使用外部数据库

```yaml
mysql:
  enabled: false

externalDatabase:
  host: mysql.example.com
  port: 3306
  database: opshub
  username: opshub
  password: your-password
```

### 启用 HTTPS

```yaml
ingress:
  enabled: true
  hosts:
    - host: opshub.example.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: opshub-tls
      hosts:
        - opshub.example.com
```

### 生产环境配置

```yaml
backend:
  replicaCount: 3
  resources:
    requests:
      memory: "512Mi"
      cpu: "200m"
    limits:
      memory: "1Gi"
      cpu: "1000m"

frontend:
  replicaCount: 3

mysql:
  persistence:
    size: 100Gi

server:
  jwtSecret: "your-very-long-random-secret-key"
```

## 升级

```bash
helm upgrade opshub ./charts/opshub -n opshub -f values.yaml
```

## 故障排查

```bash
# 查看 Pod 状态
kubectl get pods -n opshub

# 查看 Pod 日志
kubectl logs -f deployment/opshub-backend -n opshub
kubectl logs -f deployment/opshub-frontend -n opshub

# 查看 Pod 详情
kubectl describe pod <pod-name> -n opshub
```
