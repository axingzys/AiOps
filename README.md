<p align="center">
  <img src="docs/images/aiops-logo.svg" alt="AiOps 平台 Logo" width="430"/>
</p>

<h1 align="center">AiOps 平台</h1>

<p align="center">
  <b>全链路智能研判驱动的企业级全栈基础设施、数据库治理与云原生一体化运维平台</b>
</p>

<p align="center">
  <a href="https://www.bilibili.com/video/BV1C6SFzUEma/"><img src="https://img.shields.io/badge/Bilibili-4%E5%88%86%E9%92%9F%E5%85%A8%E6%99%AF%E5%AE%9E%E6%88%98%E6%BC%94%E7%A4%BA-FB7299?style=flat-square&logo=bilibili&logoColor=white" alt="Bilibili 演示视频"></a>
  <img src="https://img.shields.io/badge/Go-1.25.7-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go">
  <img src="https://img.shields.io/badge/Vue-3.5-4FC08D?style=flat-square&logo=vue.js&logoColor=white" alt="Vue">
  <img src="https://img.shields.io/badge/TypeScript-5.9-3178C6?style=flat-square&logo=typescript&logoColor=white" alt="TypeScript">
  <img src="https://img.shields.io/badge/Kubernetes-client--go%200.35-326CE5?style=flat-square&logo=kubernetes&logoColor=white" alt="Kubernetes">
  <img src="https://img.shields.io/badge/AIOps-5--Layer%20Graph%20%C2%B7%20Gemini%204%20%7C%20DeepSeek-8A2BE2?style=flat-square" alt="Full-Chain AIOps">
  <img src="https://img.shields.io/badge/Deploy-Compose%20%7C%20Helm%20%7C%20Offline-2496ED?style=flat-square&logo=docker&logoColor=white" alt="Deploy">
  <img src="https://img.shields.io/badge/License-MIT-10B981?style=flat-square" alt="License">
</p>

<p align="center">
  <a href="#项目简介">项目简介</a> ·
  <a href="#功能演示视频">4 分钟实战视频</a> ·
  <a href="#为什么选择-aiops-平台">核心壁垒</a> ·
  <a href="#系统架构">系统架构</a> ·
  <a href="#核心能力全景">核心能力全景</a> ·
  <a href="#界面全景展示">界面画廊</a> ·
  <a href="#技术栈与组件">技术栈</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#项目结构">项目结构</a>
</p>

---

## 项目简介

**AiOps 平台** 是一款面向运维工程师、SRE、DBA 与平台工程团队打造的**企业级自托管一体化智能运维底座**。平台采用 **Go + Vue 3** 现代前后端分离架构，以 **「核心安全底座 + 全链路 AIOps 研判引擎 + 五大可插拔业务插件 + 跨平台 Agent / 跨网段站点网关」** 为核心设计，将分散在多套孤岛系统中的主机与专网纳管、零信任终端与远程桌面、数据库与中间件深度治理、全栈可观测性、多 Kubernetes 集群运维、合规审计与自动化作业收敛至同一控制平面。

区别于“把单条告警文本喂给大模型”的浅层聊天套壳，**AiOps 平台**依托同一底座内已实时贯通的全栈遥测与变更数据，构建了真正面向生产现场的 **五层全链路并发穿透取证 + 四维交叉排他研判 + 10 大自主排障工具链（含 2s 进程/FD 增量探针与 AST 白名单只读 SSH） + 生产严格只读 / 开发测试受控修复分级治理**，让复杂故障从“跨五六个窗口人工拼线索”升级为“秒级穿透、证据确凿、安全闭环”。

| 5 层 | 10 大 | 15 类 | 25+ 种 | 19 类 | 5 级 |
| :---: | :---: | :---: | :---: | :---: | :---: |
| **全链路 AIOps 拓扑穿透取证** | **AI 排障与环境分级工具链** | **多引擎数据库与 SQL IDE** | **多协议拨测与服务自动发现** | **K8s 资源统一探索与 CRD** | **AIOps 细粒度权限与配额** |

> **工程命名说明**：本平台对外产品名称为 **AiOps 平台**；仓库代码、CLI 二进制、Docker 镜像、Helm Chart 与环境变量前缀统一沿用 `opshub` / `OPSHUB_*` 工程规范，所有部署脚本开箱即用。

---

## 🎬 功能演示视频

<table>
  <tr>
    <td>
      <b>🎥 【AiOps 平台】企业级全链路智能运维平台 4 分钟全景实战演示</b><br/><br/>
      完整演示从 <b>全息运维指挥舱</b>、<b>15s 热更新高频采集与 2s 进程/FD 探针</b>、<b>跨网段隔离专网站点网关</b>，到 <b>Gemini 4 全链路 AIOps 多轮工具取证与正常对照组根因报告</b>、<b>中间件深度诊断（慢 SQL / Session Kill）</b>、<b>零信任终端桌面录屏审计</b> 以及 <b>K8s 紧凑型 Loki 日志 ↔ Tempo 暗夜指挥舱流光 APM 拓扑（外部依赖反向爆炸半径）</b> 的端到端闭环。<br/><br/>
      <a href="https://www.bilibili.com/video/BV1C6SFzUEma/">
        <img src="https://img.shields.io/badge/Bilibili-%E7%AB%8B%E5%8D%B3%E8%A7%82%E7%9C%8B%204%20%E5%88%86%E9%92%9F%E5%AE%9E%E6%88%98%E6%BC%94%E7%A4%BA-FB7299?style=for-the-badge&logo=bilibili&logoColor=white" alt="观看 B 站演示视频"/>
      </a>
      &nbsp;&nbsp;<code>https://www.bilibili.com/video/BV1C6SFzUEma/</code><br/><br/>
      <sub><b>⏱️ 视频空降导览：</b> <code>00:00</code> 全息指挥舱 · <code>00:18</code> 15s 高频采集与 2s 进程探针 · <code>00:49</code> 专网网关与 SQL IDE · <code>01:22</code> 全链路 AIOps 研判与分级治理 · <code>02:19</code> 中间件深度诊断与 Session Kill · <code>02:48</code> 密钥环与会话录屏审计 · <code>03:07</code> K8s 日志与暗夜流光 APM 拓扑</sub>
    </td>
  </tr>
</table>

<p align="center">
  <a href="https://www.bilibili.com/video/BV1C6SFzUEma/">
    <img src="docs/images/screenshots/dashboard-holo.png" alt="AiOps 平台 全息运维指挥舱（点击前往 B 站观看演示视频）" width="100%"/>
  </a>
  <br/>
  <sub><b>AiOps 平台 · 全息运维指挥舱</b>：实时运行脉冲 · AI 快捷研判入口 · 五大域资产全景矩阵 · 快捷启动坞 · 待办风险治理雷达 · 7 日变更脉搏（点击图片可直达 B 站视频）</sub>
</p>

---

## 为什么选择 AiOps 平台？

| 传统运维常见痛点 | AiOps 平台的工程级解法 |
| :--- | :--- |
| **“AI 运维”沦为单条告警聊天套壳**，缺乏现场上下文、幻觉重、不敢进生产 | **确定性五层并发取证 + 四维交叉排他研判**：Go 引擎数秒拉齐第一现场快照、发版变更、日志/APM、宿主机与外部依赖证据，自动引入零报错**正常对照组**；支持 **10 大工具链（含 2s 进程/FD 探针与 AST 白名单只读 SSH）**，实行 **生产严格只读 / 开发测试受控修复 + 5 级 RBAC**，且**纯离线无大模型亦可独立取证**。 |
| **5+ 套工具割裂**（堡垒机、Zabbix/Prom、K8s 面板、SQL 审计、拨测各自为政） | **一套底座全栈收敛**：统一贯通主机/虚拟化/网络设备/多云、零信任多屏 SSH & 免客户端浏览器桌面、15 类数据库与 **多标签 SQL IDE**、25+ 协议拨测、多 K8s 集群与 **Loki + Tempo APM**，资产与权限天然同源。 |
| **政企隔离专网纳管难**，无公网 IP、开防火墙策略繁琐、跳板机层层嵌套 | **内置跨网段站点网关（`opshub-site-gateway`）**：部署于隔离内网主动加密回连中心平台，免公网暴露、免手工跳板机，一站式中继 SSH、IronRDP 远程桌面、Windows 文件传输、Agent 心跳与 Prometheus 指标。 |
| **数据库与中间件排障靠登机敲命令**，裸连风险高、阻塞止血慢 | **中间件深度诊断 + 页内 SQL IDE**：免登服务器洞察吞吐、慢 SQL Top 排行与锁等待链，支持受控终止阻塞会话（**Session Kill**）并联动评估上游 **APM 微服务爆炸半径**；SQL 查询自动 `LIMIT` 保护，DML/DDL 强制预检与行数门禁。 |
| **凭据散落配置文件、事后审计缺证据**，清理历史日志怕误删故障现场 | **企业级零信任合规底座**：仓库外 `0600` **AES-256-GCM 密钥环**信封加密、TOTP MFA / LDAP / 8h 滑动会话续期、四维角色矩阵 + 个人临时授权、SSH `asciinema` 与远程桌面 `WebM` 全程录像回放，以及**自动识别并保护关联故障证据**的分类留存清理引擎。 |

---

## 系统架构

<p align="center">
  <img src="docs/images/architecture.svg" alt="AiOps 平台 企业级全链路智能运维系统架构图" width="100%"/>
</p>

<details>
<summary><b>展开查看可编辑 Mermaid 总线架构源码</b></summary>

```mermaid
flowchart TB
    subgraph L1["L1 · 接入与指挥展现层（Vue 3.5 · TypeScript 5.9 · ECharts 5.6）"]
        direction LR
        Cockpit["全息运维指挥舱 · NOC 暗色值班大屏 · 公开状态页"]
        Workbench["云原生 8 标签保活工作台 · 紧凑型 Loki · 暗夜流光 APM · 多标签 SQL IDE"]
        RemoteUI["零信任连接工作台（四宫格同步 SSH · IronRDP WASM 浏览器桌面）"]
    end

    Gateway["Nginx 统一安全接入网关（HTTPS · WebSocket 终端/桌面隧道 · SSE 流式推理通道）"]

    subgraph L2["L2 · 核心控制平面 · 全链路 AIOps 引擎 · 五大内置插件（Go 1.25 · Gin · GORM）"]
        direction LR
        Core["统一资产与安全治理底座<br/>主机/专网/虚拟化/网络/多云 · 15 类数据库与 SQL IDE · AES-256-GCM 密钥环 · 四维 RBAC/MFA/LDAP · 全链路审计与留存"]
        AIOps["全链路 AIOps 智能研判引擎<br/>五层并发取证 · 第一现场快照 · 四维排他研判 · 10 大工具链（2s 进程/FD 探针 & AST 只读 SSH） · 生产只读/开发测试受控修复"]
        Plugins["五大可插拔插件：Kubernetes 容器与 Arthas · 监控与中间件诊断(Session Kill) · Nginx 分析 · SSL 证书 · 任务与 Ansible"]
    end

    subgraph L3["L3 · 数据存储 · 可观测遥测 · 多模型智能路由"]
        direction LR
        Infra["MySQL 8.0+ · Redis 7+ · Prometheus · Grafana Loki · Grafana Tempo / OTel · Devolutions RDP Gateway"]
        LLM["多模型智能代理路由（可选 · 离线亦可独立取证）<br/>Google Gemini 4 · DeepSeek · 通义千问 · 内网 Ollama/vLLM · overseas_only 海外智能分流"]
    end

    subgraph L4["L4 · 边缘探针 · 跨网段站点网关 · 受管全栈基础设施"]
        direction LR
        Agent["opshub-agent（Linux / Windows · amd64 / arm64）<br/>15s 热更新高频采样 · 本机服务自动发现纳管 · 日志补传 · 主动拨测"]
        SiteGW["opshub-site-gateway（隔离专网主动回连穿透）<br/>统一中继 SSH / IronRDP / 文件传输 / Agent / Prometheus 指标"]
    end

    Targets["受管全栈目标：Linux/Windows 主机 · 多 K8s 集群 · 15 类数据库与消息队列 · 防火墙/交换机/VPN · ESXi/PVE · 多云"]

    L1 --> Gateway --> L2
    Core <--> AIOps
    L2 <--> L3
    L2 <--> Agent
    SiteGW -->|"主动加密回连"| L2
    SiteGW <--> Agent
    Agent --> Targets
```

</details>

---

## 核心能力全景

### 1. 全链路智能运维（Full-Chain AIOps）

采用 **「统一智能研判工作台（`/monitor/aiops`）+ 全平台业务现场一键唤起抽屉 + 顶部全局 AI 调查入口」** 协同体验，贯穿 K8s Pod/工作负载/节点、监控大盘、主机告警、中间件诊断、主机巡检与作业失败归因全场景：

| 核心模块 | 工程能力详解 |
| :--- | :--- |
| **五层全链路并发取证引擎** | Go 并发取证器数秒内自动拉齐：**L1** 实例编排与第一现场快照 → **L2** 发版 / ConfigMap Diff / K8s 审计 / SSH 风险命令 / 任务变更 → **L3** 容器 `--previous` 崩溃日志 / Loki 聚类 / Tempo 异常 Span → **L4** Node→宿主机→ESXi 母机资源与 Top 争抢进程 → **L5** 网卡丢包错包 / Endpoints / 外部数据库与中间件对账。 |
| **告警瞬间第一现场定格快照** | 在主机阈值/守护告警、应用日志告警、可用性拨测首次触发或升级为紧急时，旁路异步定格瞬时指标、Top CPU/RSS/IO 进程、监听端口、挂载点水位与脱敏错误日志，彻底解决“进程闪退或重启后查无对证”难题，且零阻塞原告警通知通道。 |
| **四维排他研判 & 多模型智能路由** | 围绕 **配置与发版变更 / 节点与宿主机资源 / 网络与下游依赖 / 应用代码与运行时** 逐项交叉核验并引入正常依赖对照组，通过 **SSE 流式**输出思考链与结构化 GFM 报告。原生支持 **Google Gemini 4（`gemini-4-hydrogen` / `neon` / `carbon`）、DeepSeek、通义千问 DashScope、内网 Ollama/vLLM 与自定义接口**，支持 **按供应商独立加密记忆 API Key** 与 **智能正向代理路由**（`disabled` / `overseas_only` 仅海外模型走代理 / `always`）。 |
| **10 大自主排障与受控修复工具链** | 支持自然语言多轮深度调查，AI 按需自主编排：① 检索资产与活跃告警、② 读取主机实时指标与快照、③ **2 秒 Linux 进程 CPU/RSS/FD 句柄增量探针**（捕捉瞬时毛刺与句柄泄漏）、④ **AST 语法白名单校验的受控只读 SSH 上机排查**、⑤ 核查 K8s 资源与容器日志、⑥ 分析 APM 拓扑/关键路径与外部依赖爆炸半径、⑦ 读取数据库会话/慢 SQL/锁等待、⑧ 检索近期风险变更审计、⑨ **开发/测试受控主机修复**、⑩ **开发/测试受控 K8s 工作负载修复**。 |
| **环境分级治理、5 级 RBAC 与配额** | **生产严格只读 · 开发/测试受控修复**：依托资产与集群环境标签硬边界隔离，所有上机探针与受控修复统一留痕于 **上机与变更执行审计**；内置 **5 级 AIOps 功能权限**（单次研判 / 调查对话 / 只读 SSH / 案例管理 / 开发测试修复），叠加用户资源作用域隔离、每日调用配额与三级 SSH 探针策略。 |
| **拓扑事件簇、主动巡航与案例记忆** | 在线将同一站点网关、宿主机或同 K8s 应用关联告警聚合成 **拓扑事件簇**，支持恢复完整性核查与 **未告警盲区亚健康主动巡航**；10 秒结单提取故障指纹沉淀至 **案例记忆库（Case Memory）**，并支持一键跳转预填只读命令的 WebSSH 或定位风险前 5 秒终端录像。 |

---

### 2. 全息运维指挥舱与统一监控大盘

- **全息运维指挥舱（`/dashboard`）**：紧凑 Bento 驾驶舱布局，支持 **晶透亮舱 / 全息暗舱** 主题切换与 **`Ctrl+K` / `⌘K` 全息指令面板**；一屏集成实时健康脉冲仪、AI 快捷研判栏与灵感胶囊、五大域资产矩阵、可收藏快捷启动坞、待办风险治理雷达、7 日运维变更脉搏（自动过滤机器心跳噪音）及最近工作一键重连。
- **统一监控大盘与 NOC 暗色值班大屏（`/monitor/overview`）**：聚合全网综合运行健康度评分、活跃故障作战台（告警明细 / 拓扑聚合双视图）、跨区域站点网关采集拓扑、主机实时负载与离线/挂载热点榜（支持 CPU/内存/磁盘/IO/网络切换与就地展开趋势曲线）、集群资源包络趋势与五大业务域下钻卡片，支持一键切入全屏 **NOC 暗色值班大屏**。

---

### 3. 全栈资产中心、跨网段专网网关与零信任远程连接

| 模块 | 核心能力 |
| :--- | :--- |
| **主机管理与高频采集工作台** | Linux（SSH）/ Windows（WinRM）直连导入向导与 Excel 批量导入、**环境分级标签（生产/测试/开发）**、**分组 / 虚拟化拓扑 / 站点网关 / 标签** 多视角导航、物理机/虚拟机自动识别；升级版采集工作台提供 **15m / 1h / 6h / 24h 多周期趋势**、实时资源快照（含 LVM `dm-*` 与 Windows 磁盘 IO、inode、IO Wait）、**挂载点到高占业务进程关联穿透**、实时进程/端口/JVM 清单与 SFTP 文件管理。 |
| **零信任统一连接工作台** | • **Web SSH 多屏终端**：支持四宫格分屏、多会话同步输入广播、右侧栏实时主机监控（CPU/内存/磁盘/多网卡）、跟随终端目录的文件浏览上传、单次不透明 Ticket、HostKey 校验与 `asciinema` 全程录像。<br/>• **免客户端浏览器远程桌面**：基于 **IronRDP Web/WASM + Devolutions Gateway**，支持本地与远程剪贴板文本/图片/流式文件直粘、**IndexedDB 断点续传**、文件夹拖拽与 `WebM` 全程录屏审计。 |
| **Agent 热更新治理与跨网段站点网关** | 一键部署/升级跨平台 Agent（Linux/Windows `amd64`/`arm64`），支持 **采集周期在线热更新（Hot-Reload）与 15 秒高频本地采样**；内置 **站点网关（`opshub-site-gateway`）** 部署于隔离专网主动回连中心，统一中继 SSH/RDP 隧道、Windows 文件上传、Agent 心跳与指标，支持网关自监控趋势与 Windows 签名在线升级。 |
| **凭据密钥环与自动化主机巡检** | **凭据中心**采用仓库外 `0600` **AES-256-GCM 密钥环**信封加密托管 10+ 类凭据（支持密钥轮换与绑定防误删）；**主机巡检中心**支持单机/批量/跨站点定时巡检、版本化模板、历史差异对比与问题复检，自动导出 **DOCX 巡检报告** 并投递邮件或飞书卡片。 |
| **网络设备、虚拟化与多云账单** | 统一纳管防火墙/交换机/路由器（SNMP v2c/v3 + SSH、**防火墙 NAT 映射清单**、**华为 SSL VPN** 在线监控）、**VMware ESXi / vCenter & Proxmox VE**（拓扑、电源、快照与一键转主机资产）以及阿里/腾讯/华为/AWS/京东云主机导入与多云费用对账。 |

---

### 4. 数据库全生命周期治理、多标签 SQL IDE 与中间件深度诊断

数据库与中间件治理清晰划分为 **资产 → 数据库管理**、**监控中心 → 中间件监控**（`/monitor/databases`）与 **操作审计 → 数据库操作** 三大协同视角：

- **中间件监控与深度诊断工作台**：一屏统揽 **MySQL、PostgreSQL（支持已核验节点集群分组与按库 Per-Database 指标/容量/告警）、Redis 集群、Elasticsearch 分片健康** 以及 **RabbitMQ 节点与队列积压 / Kafka / MQTT** 主动探针；下钻 **深度诊断工作台** 即可洞察实时 QPS/TPS 与缓冲池命中率、**高耗时慢 SQL Top 排行、活跃会话与锁等待链、阻塞死锁会话受控终止（Session Kill）**、主从复制延迟，并原生联动评估 **上游 APM 微服务调用爆炸半径**。
- **页内一体化数据库工作台与全新多标签 SQL IDE**：重构为页内多面板工作台（实例概览、结构与数据字典、多标签 SQL IDE、集群与主从拓扑），支持 10 项实例级细粒度对象权限；**SQL IDE** 内置专业代码编辑器与多引擎诊断模板库，默认开启只读自动 `LIMIT` 保护，支持格式化、`EXPLAIN` 执行计划与结果导出；DML/DDL 变更默认关闭，开启后强制语法预检、影响行数阈值保护、原因必填与二次确认审计。

<details>
<summary><b>展开查看 15 类数据库与中间件分级支持矩阵</b></summary>

| 引擎类型 | 连接预检 | 结构 / 对象浏览 | SQL IDE / 命令工作台 | 深度诊断与容量 | 拓扑 / 复制治理 |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **MySQL / MariaDB** | ✅ | ✅ | ✅（含 DML/DDL 门禁） | ✅（含慢 SQL & Session Kill） | ✅ |
| **PostgreSQL** | ✅ | ✅（含多库对象浏览） | ✅（含 DML/DDL 门禁） | ✅（含集群分组/按库治理 & Session Kill） | ✅ |
| **Redis** | ✅ | ✅（逻辑 DB / Key） | ✅（受控命令查询） | ✅（内存/键空间/慢日志洞察） | ✅ |
| **Elasticsearch / OpenSearch** | ✅ | — | — | ✅（集群分片就绪度与索引巡检） | ✅ |
| **SQL Server / ClickHouse / Oracle** | ✅ | ✅ | ✅ | 基础诊断与容量 | — |
| **TiDB / OceanBase / openGauss / Kingbase** | ✅ | ✅ | ✅（只读兼容） | 容量采集 | — |
| **MongoDB** | — | — | — | — | ✅（拓扑治理） |
| **达梦 Dameng** | 预留建档 | 预留 | 预留 | 预留 | 预留 |

</details>

---

### 5. 全栈可观测性、Agent 服务自动发现与统一告警

| 模块 | 核心能力 |
| :--- | :--- |
| **主机监控与精准均值告警** | 基于 Agent + Prometheus 的主机实时指标（融合内核 `cpu_seconds_total` 全周期采样精准判定均值 CPU 告警）、进程与端口守护；主机告警自动附带 **所属客户与专网站点网关上下文**，支持规则模板、活跃对账与故障确认（Ack/Unack）。 |
| **25+ 协议拨测与本机服务自动发现** | 覆盖 **5 大类 25+ 协议探针**（中心探测 + 普通 Agent 主动拨测与随主机上报同步），支持 **从本机 Agent 自动发现运行服务并预览一键批量纳管**、按 **主机 / 站点网关 / 业务分组** 三维视图管理、24h 心跳条、维护窗口、Uptime Kuma 导入导出及 **公开服务状态页**（`/status/:slug`）。 |
| **应用日志监控与文件备份监控** | Agent 自动采集主机日志上报 Loki（支持 14 天积压补传、关键词告警与在线阅读器）；文件备份监控支持本地或远程 SSH/SFTP 备份周期校验、缺失/过期告警与安全下载。 |
| **多通道统一告警路由** | 汇聚主机、可用性、日志、备份、主机巡检与 K8s 告警事件，支持 **邮件、企业微信、钉钉、飞书、Webhook** 分组路由、连通性测试与发送审计。 |

<details>
<summary><b>展开查看可用性监控支持的 5 大类 25+ 协议探针明细</b></summary>

- **网络与网站**：HTTP(S)、HTTP Keyword、HTTP JSON（JSON Pointer 断言）、Real Browser（内置 Chromium 真实渲染探测）、Ping（ICMP）、TCP、DNS、NTP、SFTP、SMTP、WebSocket、gRPC
- **数据库**：MySQL、PostgreSQL、SQL Server、MongoDB、Oracle、Redis
- **消息中间件**：Kafka、Kafka Consumer Lag、Kafka Producer、RabbitMQ、RabbitMQ 队列积压、MQTT
- **主机与设备**：Docker 容器存活、Systemd 系统服务、PM2 进程（Agent 侧探测）、SNMP v2c/v3
- **状态与汇总**：Push 被动心跳上报、Group 分组聚合、Manual 人工状态

</details>

---

### 6. 云原生 Kubernetes 多集群管理与暗夜流光 APM

- **多集群治理与 19 类资源探索器**：统一纳管多 K8s 集群；资源探索器覆盖 **19 类核心与扩展资源**（分组式 CRD 目录、全命名空间检索、脱敏 YAML、Service/Ingress 拓扑关系图）；支持节点 Cordon & Drain / Node Shell、**工作负载 Pod 自动实时刷新与陈旧异常（Stale）Pod 一键清理恢复**、Revision 对比回滚、Pod Shell / 容器文件浏览器 / 临时 Debug 容器、存储工作台（PVC/PV/CSI/VolumeSnapshot）及用户 KubeConfig 签发吊销。
- **三大云原生排查工作台 + 8 标签并行保活（`InvestigationTabs`）**：
  - **紧凑型 Loki 容器日志工作台**：高信息密度暗色视图、快捷分面筛选、时间分布直方图、JSON 高亮与异常堆栈自动折叠、实时 Tail 流与分享导出；
  - **Tempo / OTel 暗夜指挥舱流光服务拓扑**：按目标抓取命名空间自检 Spans 健康度，提供 **Sugiyama 分层流光服务拓扑**（一键聚焦 **异常与慢路径** 高亮高失败率边与 P95 耗时）、**外部中间件虚拟节点自动发现**（自动关联集群外宿主机水位与已纳管 PostgreSQL/Redis 资产）、**单服务反向爆炸半径分析**、关键路径 Trace 压缩，并与同请求 Loki 上下文日志同屏联动；
  - **离线 Java 17 + Arthas 4.0.2 诊断工作台**：镜像内置离线诊断包，无需外网即可执行 JVM 线程/内存分析、反编译 `jad`、火焰图与 `trace` / `watch` 实时追踪。

---

### 7. 运维效率插件与企业级安全合规底座

- **内置效率插件**：**Nginx 统计分析**（主机 Nginx 与 K8s Ingress-Nginx 访问日志采集、PV/UV、GeoIP 地域分布、性能与安全规则分析）、**SSL 证书自动化**（ACME `lego` 自动签发续期，支持阿里云/Route53/Cloudflare/华为云 DNS-01 验证并自动部署至 Nginx 或 K8s Secret）、**任务中心**（批量脚本执行、文件分发与 Ansible 编排）。
- **认证与四维细粒度权限**：本地账号安全策略 + **8 小时滑动活跃会话自动续期** + **TOTP MFA 两步验证** + **LDAP / LDAPS** 企业目录集成；Master-Detail 角色权限工作台统一编排 **菜单按钮（含 AIOps 5 级权限） / 主机 7 位掩码 / 数据库 10 项对象权限 / K8s 集群命名空间** 四维矩阵，支持资源权限反查、有效权限合并预览与带过期时间的**个人临时授权**。
- **全链路审计与保护证据的数据留存治理**：完整覆盖登录归属地、业务变更、SQL 执行、SSH 命令与录像、IronRDP 桌面录像、**AI 上机与变更执行审计** 及 K8s 操作；内置按类别独立授权的分层留存策略、**清理预览草稿校验（自动识别并保护关联故障证据）**、定时清理追踪、经核验的 Prometheus 留存联动及 `storage-maintenance` 审批式清理 CLI。

---

## 界面全景展示

> 以下截图均来自 **AiOps 平台** 最新版本真实运行环境，已对公网 IP、内部域名及专网客户名称完成严格脱敏处理。

### 一、全链路 AIOps 智能研判（Gemini 4 引擎）与深度可观测大盘

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/aiops-gemini4-report.png" alt="全链路 AIOps · Gemini 4 环境分级治理与排他根因报告"/>
      <br/><sub><b>全链路 AIOps 智能研判工作台（Gemini 4 + 环境分级治理）</b><br/>22 步现场取证自动输出带 TraceID、资源水位表与 PG/Redis 正常对照组的根因报告</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/aiops-chat-conclusion.png" alt="AI 调查对话 · 多轮工具编排与爆炸半径取证"/>
      <br/><sub><b>AI 调查对话 · 自主编排跨层工具链</b><br/>并发串联 APM 拓扑、外部依赖爆炸半径、K8s 容器日志与受控只读 SSH</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/monitor-overview.png" alt="统一监控大盘与 NOC 值班大屏"/>
      <br/><sub><b>统一监控大盘（支持一键切换 NOC 暗色值班大屏）</b><br/>全网健康评分、活跃故障作战台、多区域专网网关连通拓扑与实时热点下钻</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/middleware-monitoring.png" alt="一体化中间件监控控制台"/>
      <br/><sub><b>一体化中间件监控控制台</b><br/>同屏观测 MySQL、PostgreSQL、Redis 集群、ES 未分配分片预警与 MQ 队列积压</sub>
    </td>
  </tr>
</table>

### 二、暗夜指挥舱流光 APM 服务拓扑、紧凑型 Loki 日志与中间件深度诊断

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/apm-dark-topology.png" alt="暗夜指挥舱 · 30 微服务分层流光 APM 拓扑"/>
      <br/><sub><b>暗夜指挥舱 · Sugiyama 分层流光服务拓扑</b><br/>30 微服务与 14 外部依赖分层流光呈现，一键聚焦“异常与慢路径”高亮 50% 失败边</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/apm-blast-radius.png" alt="单服务反向爆炸半径与集群外中间件穿透"/>
      <br/><sub><b>单服务聚焦与跨层外部依赖爆炸半径穿透</b><br/>自动穿透至集群外宿主机实时水位及已纳管的核心 PostGIS / Redis 7.2 虚拟节点</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/k8s-loki-compact.png" alt="紧凑型 Loki 容器日志查询工作台"/>
      <br/><sub><b>紧凑型 K8s Loki 容器日志工作台（多标签保活）</b><br/>高密度 JSON 字段高亮、快捷分面过滤、堆栈折叠，一键跳转关联 Tempo 调用链</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/middleware-deep-diagnosis.png" alt="中间件深度诊断工作台"/>
      <br/><sub><b>中间件深度诊断工作台（支持慢 SQL 与 Session Kill）</b><br/>免登机洞察多周期吞吐与缓冲池曲线、慢 SQL Top 排行、锁等待终止与主从复制</sub>
    </td>
  </tr>
</table>

### 三、全栈主机遥测、多屏零信任终端、数据库治理与多集群容器管理

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/hosts-management.png" alt="主机资产管理"/>
      <br/><sub><b>全栈主机资产管理</b><br/>分组/拓扑/站点/标签多视角导航、环境分级、实时资源水位与直连能力</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/host-detail-metrics.png" alt="主机 15s 高频采集详情与性能趋势"/>
      <br/><sub><b>主机高频采集详情与磁盘进程穿透</b><br/>15s 热更新采样、15m~24h 多周期资源包络曲线与挂载点到业务进程关联分析</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/web-terminal-grid.png" alt="Web SSH 四宫格分屏终端"/>
      <br/><sub><b>零信任 Web SSH 四宫格分屏终端</b><br/>支持多会话同步输入广播、资产树直连、快速文件上传与全程录像审计</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/web-terminal-monitor.png" alt="Web SSH 侧栏实时主机监控"/>
      <br/><sub><b>Web SSH 侧栏实时遥测联动</b><br/>终端敲命令排障同时实时观测目标主机 CPU 负载、内存、磁盘与多网卡吞吐</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/database-schema.png" alt="数据库治理与多标签 SQL IDE"/>
      <br/><sub><b>数据库全生命周期治理与 SQL 工作台</b><br/>15 类引擎纳管、结构数据字典浏览、自动 LIMIT 保护与高危 DML/DDL 门禁</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/k8s-nodes.png" alt="Kubernetes 多集群节点管理"/>
      <br/><sub><b>Kubernetes 多集群容器管理</b><br/>节点水位矩阵、异常 Pod 恢复、19 类资源探索、存储工作台与离线 Arthas 诊断</sub>
    </td>
  </tr>
</table>

---

## 技术栈与组件

### 后端与边缘组件栈

| 类别 | 技术 / 组件 | 版本与工程说明 |
| :--- | :--- | :--- |
| 语言与服务框架 | Go / Gin / GORM | Go `1.25.7` · Gin `1.11` · GORM `1.31` · Cobra · Viper · Zap |
| 业务与缓存存储 | MySQL / Redis | MySQL `8.0+` · Redis `7+`（`go-redis/v9`） |
| 智能运维推理路由 | 多模型协议 + SSE + 智能正向代理 | Google Gemini 4 · DeepSeek（Chat / Reasoner）· 通义千问 DashScope · 内网 Ollama / vLLM |
| 容器与云原生诊断 | client-go / Helm / Arthas | `k8s.io/client-go 0.35` · `helm v3.19` · 内置离线 Java 17 + Arthas `4.0.2` |
| 可观测性生态 | Prometheus / Loki / Tempo / OTel | Prometheus `2.54` · Grafana Loki `3.7` · Grafana Tempo / OTLP |
| 零信任远程与安全 | SSH / WinRM / IronRDP / Keyring | `x/crypto/ssh` · `winrm` · Devolutions Gateway `2026.3` · JWT · TOTP MFA · LDAP · AES-256-GCM |
| 多协议采集与拨测 | 数据库 / 网络 / 虚拟化 / 云 / 浏览器 | `pgx` / `go-mssqldb` / `clickhouse-go` / `go-ora` · `gosnmp` · `govmomi` · 多云 SDK · `lego` · `chromedp` |

### 前端技术栈

| 类别 | 技术 / 组件 | 版本与工程说明 |
| :--- | :--- | :--- |
| 核心框架 | Vue / TypeScript / Vite | Vue `3.5` · TypeScript `5.9` · Vite `5.4` · Pinia `3.0` · Vue Router `4.6` · Node.js `20` |
| UI 与数据可视化 | Element Plus / ECharts / Sass | Element Plus `2.13` · ECharts `5.6` · Sugiyama 流光拓扑渲染 |
| 远程交互与回放 | xterm.js / IronRDP / asciinema | `@xterm/xterm 6.0` · `@devolutions/iron-remote-desktop` · `asciinema-player` · `jsPDF` · `js-yaml` |
| 自动化质量保障 | Vitest / Playwright / axe | 组件单测、Mock E2E 回归与无障碍自动化校验 |

### 多二进制组件清单（`cmd/`）

| 二进制组件 | 职责说明 |
| :--- | :--- |
| `opshub`（`cmd/server` / `config` / `version` / `capabilityreadonly`） | 平台核心控制平面服务端，内置配置校验、版本查询与只读可观测能力前置检查子命令。 |
| `opshub-agent`（`cmd/agent`） | 跨平台边缘采集 Agent（Linux/Windows `amd64`/`arm64`），支持 15s 热更新指标采集、本机服务自动发现、日志补传、主动拨测与文件传输 v2。 |
| `opshub-site-gateway`（`cmd/site-gateway`） | 跨网段隔离专网站点网关，主动加密回连中心实现 Agent 中继、SSH/RDP 隧道穿透、指标中继与 Windows 签名在线升级。 |
| `arthas-client`（`cmd/arthas-client`） | Kubernetes Java 17 / Arthas 诊断辅助组件，随离线诊断包内置打包。 |
| `storage-maintenance`（`cmd/storage-maintenance`） | 先生成 SHA256 预览计划、再经审批执行的数据库历史数据分批清理 CLI。 |
| `passwordhash`（`cmd/passwordhash`） | 离线安装初始化专用的管理员密码 bcrypt 哈希生成工具。 |

---

## 快速开始

### 环境要求

- **容器化部署**：Docker `24+`、Docker Compose `v2+`
- **本地源码开发**：Go `1.25.7+`、Node.js `20+`、MySQL `8.0+`、Redis `7+`

### 方式一：Docker Compose 一键部署（推荐）

首次启动前在项目根目录创建 `.env` 文件，显式配置强密码与 JWT 密钥：

```bash
git clone https://github.com/axingzys/AiOps.git
cd AiOps

cat > .env <<'EOF'
MYSQL_ROOT_PASSWORD=<请替换为数据库强密码>
REDIS_PASSWORD=<请替换为缓存强密码>
OPSHUB_SERVER_JWT_SECRET=<至少32位随机密钥>
OPSHUB_BOOTSTRAP_ADMIN_PASSWORD=<首次登录管理员强密码>
EOF
```

构建镜像（自动交叉编译多平台 Agent、站点网关与离线 Java 诊断包）并启动服务：

```bash
bash build-images.sh
bash scripts/compose.sh
```

按需启用免客户端浏览器远程桌面网关或内置 Prometheus 监控组件：

```bash
# 启用 IronRDP 远程桌面网关（首次需生成签名密钥与 CredSSP 证书）
bash deploy/compose/ensure-desktop-gateway.sh ./data/desktop-gateway
# 在 .env 中设置 OPSHUB_DESKTOP_ENABLED=true 后启动：
bash scripts/compose.sh --profile desktop up -d

# 启用 Prometheus 与站点网关指标接收器
bash scripts/compose.sh --profile monitoring up -d
```

> **🔐 凭据密钥环备份提醒**：`scripts/compose.sh` 首次启动会在仓库外的 `${XDG_STATE_HOME:-$HOME/.local/state}/opshub/secrets/credential-keyring.json` 生成权限为 `0600` 的凭据加密 keyring（可通过 `OPSHUB_CREDENTIAL_KEYRING_HOST_FILE` 自定义路径）。**请务必将 MySQL 数据与该 keyring 文件作为同一恢复单元共同备份**。

> **🧠 启用全链路 AIOps 推理**：管理员登录后进入 **系统管理 → 系统配置 → 智能运维配置**，选择预设供应商（Google Gemini 4 / DeepSeek / 通义千问 / 内网 Ollama·vLLM / 自定义接口），按需配置智能正向代理（支持 `overseas_only` 仅海外模型走代理）与每日个人配额，填入 API Key（各供应商独立加密记忆）即可开启；**即使不配置大模型，五层拓扑穿透取证与事件簇聚合仍可纯离线独立运行**。

### 方式二：离线安装包 / 单机生产交付 / Kubernetes Helm

- **生产单机、全离线安装包与整库迁移**：支持 `--with-desktop`、`--with-monitoring`、`--with-logging`、离线打包（`package-offline-bundle.sh` / `install-offline.sh --strict-offline`）与实例迁移，详见 [deploy/compose/README.md](deploy/compose/README.md)。
- **Kubernetes Helm Chart**：支持内置或外部 MySQL/Redis、Ingress、录像 PVC 与 GitOps 确定性渲染（通过 `credentialEncryption.existingSecret` 注入外部密钥），详见 [charts/opshub/README.md](charts/opshub/README.md)。

### 方式三：本地源码开发

```bash
# 1. 克隆仓库并初始化数据库
git clone https://github.com/axingzys/AiOps.git
cd AiOps
mysql -u root -p -e "CREATE DATABASE opshub CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
mysql -u root -p opshub < migrations/init.sql

# 2. 配置并启动 Go 后端服务
cp config/config.yaml.example config/config.yaml
export OPSHUB_BOOTSTRAP_ADMIN_PASSWORD="<管理员强密码>"
go run main.go server

# 3. 另开终端启动 Vue 3 前端开发服务
cd web && npm install && npm run dev
```

### 默认服务端口速查

| 服务组件 | 本地开发地址 | Docker Compose 默认地址 | 说明 |
| :--- | :--- | :--- | :--- |
| Web 控制台 | `http://localhost:5173` | `http://localhost` | 默认账号 `admin` + 初始化配置的密码 |
| 后端 API / WS / SSE | `http://localhost:9876` | `http://localhost:9876` | REST API、终端 WebSocket 与流式推理入口 |
| Swagger 接口文档 | `http://localhost:9876/swagger/index.html` | `http://localhost:9876/swagger/index.html` | 在线 OpenAPI 调试文档 |
| MySQL / Redis | 本机默认端口 | `23306` / `26390` | Compose 宿主机映射端口 |
| Prometheus（可选） | — | `http://localhost:19090` | 启用 `--profile monitoring` 后暴露 |

---

## 项目结构

```text
AiOps/
├── cmd/                            # 多二进制与运维 CLI 入口
│   ├── server/                     # 核心控制平面服务端、自动迁移与后台调度
│   ├── agent/                      # 跨平台 15s 热更新采集与服务发现 Agent
│   ├── site-gateway/               # 跨网段隔离专网站点网关（含 Windows 签名升级）
│   ├── arthas-client/              # K8s Java 17 / Arthas 离线诊断辅助端
│   ├── capabilityreadonly/         # Loki / Tempo 只读执行器前置校验工具
│   ├── storage-maintenance/        # 审批式数据库历史留存预览与分批清理 CLI
│   └── passwordhash/ · config/ · version/
├── config/                         # 服务配置模板（config.yaml.example）
├── internal/                       # 核心控制平面代码（biz / data / service / server）
│   ├── biz/                        # aiops · asset · database · inspection · rbac · audit · mfa · system
│   ├── service/                    # aiops(五层取证/10大工具链/2s探针/AST只读SSH/多模型路由) · 资产/数据库/权限服务
│   ├── conf/                       # Viper 配置结构与环境变量映射
│   ├── plugin/                     # 内置插件生命周期与动态菜单权限注册
│   └── pkg/docx/                   # DOCX 自动化巡检报告渲染引擎
├── pkg/                            # 跨组件公共基础库
│   ├── agentdb/ · agentfiles/ · agentgateway/ · agentlogs/ · agentmetrics/ · agentprocess/
│   ├── availabilityprobe/          # 25+ 多协议探针、本机服务发现、SNMP 与华为 SSL VPN 采集
│   ├── desktop/                    # IronRDP / Devolutions Gateway 集成封装
│   └── collector/ · logpolicy/ · middleware/ · redact/ · ssh/
├── plugins/                        # 五大内置可插拔业务插件
│   ├── kubernetes/                 # 多集群容器管理与 Loki/Tempo/Arthas 排障（独立 Go sub-module）
│   ├── monitor/                    # 监控大盘/AIOps工作台/中间件深度诊断(Session Kill)/可用性/日志/备份告警
│   ├── nginx/                      # 主机 Nginx & K8s Ingress 访问日志分析
│   ├── ssl-cert/                   # ACME SSL 证书自动签发与多目标部署
│   └── task/                       # 批量脚本、模板、文件分发与 Ansible 作业
├── web/                            # Vue 3.5 + TypeScript 5.9 前端工程
│   ├── public/                     # 静态资源
│   └── src/
│       ├── views/                  # dashboard · asset(含 SQL IDE) · monitor · kubernetes · audit · system · task
│       ├── components/aiops/       # AI 调查对话面板、抽屉与 5 级权限控制组件
│       ├── plugins/                # 前端插件工作台与路由注册
│       └── stores/                 # Pinia 状态、AI 抽屉与 8 标签保活排查工作区
├── deploy/                         # 单机生产、全离线包、迁移包、Loki 与站点网关部署脚本
├── charts/opshub/                  # Kubernetes Helm Chart
├── migrations/                     # 数据库初始化 SQL 与结构说明
├── docs/                           # 矢量架构图（architecture.svg）、插件开发文档与脱敏高清截图
├── build-images.sh                 # 一键多阶段镜像构建脚本
├── Dockerfile · Dockerfile.frontend · docker-compose.yml · Makefile
└── README.md
```

---

## 相关文档

| 文档名称 | 路径链接 |
| :--- | :--- |
| Docker Compose、全离线安装包与迁移部署指南 | [deploy/compose/README.md](deploy/compose/README.md) |
| Kubernetes Helm Chart 生产部署指南 | [charts/opshub/README.md](charts/opshub/README.md) |
| 数据库初始化与迁移说明 | [migrations/README.md](migrations/README.md) |
| 插件扩展开发指南 | [docs/plugin-development/README.md](docs/plugin-development/README.md) |
| Swagger API 在线文档（服务启动后访问） | `http://localhost:9876/swagger/index.html` |

---

## 贡献指南

欢迎通过 Issue 反馈问题、交流运维场景或提交 Pull Request 共建：

1. Fork 本仓库
2. 基于 `main` 创建特性分支：`git checkout -b feature/your-feature`
3. 提交代码改动：`git commit -m "feat: 描述你的改动"`
4. 推送分支：`git push origin feature/your-feature`
5. 发起 Pull Request

---

## 许可证与联系

- **开源协议**：本项目基于 **MIT License** 开源。
- **GitHub 仓库**：[https://github.com/axingzys/AiOps](https://github.com/axingzys/AiOps)
- **4 分钟实战演示视频**：[Bilibili — 【AiOps平台】全景实战演示](https://www.bilibili.com/video/BV1C6SFzUEma/)
- **问题与建议反馈**：[GitHub Issues](https://github.com/axingzys/AiOps/issues)

---

<p align="center">
  <b>如果 AiOps 平台对你的运维排障或架构设计有所启发，欢迎在 GitHub 点亮 Star ⭐ 与 B 站一键三连支持！</b>
</p>
