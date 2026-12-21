<p align="center">
  <img src="web/public/logo.png" alt="OpsCenter Logo" width="220"/>
</p>

<h2 align="center">OpsCenter</h2>

<p align="center">
  <b>全链路 AIOps 驱动的企业级全栈基础设施、数据库治理与云原生一体化运维平台</b>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.25.7-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go">
  <img src="https://img.shields.io/badge/Vue-3.5-4FC08D?style=flat-square&logo=vue.js&logoColor=white" alt="Vue">
  <img src="https://img.shields.io/badge/TypeScript-5.9-3178C6?style=flat-square&logo=typescript&logoColor=white" alt="TypeScript">
  <img src="https://img.shields.io/badge/Kubernetes-client--go%200.35-326CE5?style=flat-square&logo=kubernetes&logoColor=white" alt="Kubernetes">
  <img src="https://img.shields.io/badge/AIOps-5--Layer%20Graph%20%C2%B7%20Gemini%204%20%7C%20DeepSeek-8A2BE2?style=flat-square" alt="Full-Chain AIOps">
  <img src="https://img.shields.io/badge/Deploy-Docker%20Compose%20%7C%20Helm%20%7C%20Offline-2496ED?style=flat-square&logo=docker&logoColor=white" alt="Deploy">
  <img src="https://img.shields.io/badge/License-MIT-10B981?style=flat-square" alt="License">
</p>

<p align="center">
  <a href="#项目简介">项目简介</a> ·
  <a href="#功能演示视频">演示视频</a> ·
  <a href="#系统架构">系统架构</a> ·
  <a href="#核心能力全景">核心能力全景</a> ·
  <a href="#界面全景展示">界面展示</a> ·
  <a href="#技术栈与组件">技术栈</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#项目结构">项目结构</a>
</p>

---

## 项目简介

**OpsCenter** 是一款面向运维工程师、SRE、DBA 与平台工程团队打造的**企业级自托管一体化智能运维平台**。平台采用 **Go + Vue 3** 现代前后端分离架构，以 **「核心底座 + 全链路 AIOps 引擎 + 五大可插拔业务插件 + 跨平台 Agent / 跨网段站点网关」** 为核心设计，将分散在多套孤岛系统中的资产纳管、零信任终端与桌面、数据库与中间件治理、全栈可观测性、多 Kubernetes 集群运维、安全审计与自动化作业深度融合成统一控制平面。

区别于只做“单条告警喂给大模型”的浅层问答套壳，OpsCenter 依托同一底座内已贯通的全栈实时数据，构建了真正面向生产一线的 **五层全链路拓扑穿透取证 + 四维交叉排他研判 + 10 大自主排障与受控修复工具链（含 2s 进程/FD 增量探针与 AST 只读 SSH） + 生产只读/开发测试受控修复分级治理**，让复杂故障从“多窗口人工拼线索”升级为“秒级穿透、证据确凿、安全闭环”。

| 5 层 | 10 大 | 15 类 | 25+ 种 | 19 类 | 5 级 |
| :---: | :---: | :---: | :---: | :---: | :---: |
| **全链路 AIOps 拓扑穿透取证** | **AI 排障与环境分级工具链** | **多引擎数据库与 SQL IDE** | **多协议拨测与服务自动发现** | **K8s 资源统一探索与 CRD** | **AIOps 细粒度权限与配额治理** |

> **命名说明**：本平台产品展示名称为 **OpsCenter**；仓库代码、CLI 二进制、Docker 镜像、Helm Chart 与环境变量前缀统一沿用 `opshub` / `OPSHUB_*` 工程命名规范。

---

## 🎬 功能演示视频

<table>
  <tr>
    <td>
      <b>🎥 【OpsCenter AI 研判】全链路拓扑穿透与自主排障实战演示</b><br/><br/>
      直观展示 OpsCenter 在真实微服务与容器生产场景下的智能排障闭环：从异常信号出发，AI 自主调度 <b>APM 调用拓扑与外部依赖爆炸半径分析</b>、<b>K8s 工作负载/Pod 崩溃日志穿透</b>、<b>配置变更与审计比对</b> 及 <b>主机实时遥测</b>，结合正常依赖对照组排除干扰，秒级输出带日志原文与结构化表格的精准根因结论。<br/><br/>
      <a href="https://www.bilibili.com/video/BV1PKCkzHErE/">
        <img src="https://img.shields.io/badge/Bilibili-立即观看实战演示视频-FB7299?style=for-the-badge&logo=bilibili&logoColor=white" alt="观看 B 站演示视频"/>
      </a>
      &nbsp;
      <code>https://www.bilibili.com/video/BV1PKCkzHErE/</code>
    </td>
  </tr>
</table>

<p align="center">
  <img src="docs/images/screenshots/dashboard-holo.png" alt="OpsCenter 全息运维指挥舱" width="100%"/>
  <br/>
  <sub><b>OpsCenter 全息运维指挥舱</b>：实时运行脉冲 · AI 快捷研判入口 · 全栈资产全景矩阵 · 快捷启动坞 · 待办风险治理雷达 · 最近工作续接</sub>
</p>

---

## 为什么选择 OpsCenter？

- **🧠 真正懂生产现场的全链路 AIOps**：先由确定性 Go 并发穿透引擎在数秒内拉齐 **实例/第一现场快照 → 变更与人为活动 → 日志与 APM 调用链 → 节点与宿主机/虚拟化资源 → 网络与下游依赖资产** 五层上下文图谱，再结合 **四维交叉排他研判** 与 **10 大多轮工具链（含 2 秒进程/FD 增量探针、AST 语法白名单只读 SSH 与开发/测试环境受控修复）** 精准定位并闭环处置根因；原生支持 **Google Gemini 4、DeepSeek、通义千问与内网 Ollama/vLLM 多模型智能正向代理路由**，实行 **生产严格只读 / 开发测试受控修复 + 5 级细粒度权限与每日配额治理**；即使在完全离线、未配置大模型的私有环境中，五层取证与拓扑事件簇仍可独立运行。
- **🌐 一体化全栈基础设施纳管**：覆盖 Linux/Windows 主机（支持 **15s 在线热更新高频采样** 与直连导入向导）、网络设备（防火墙/交换机/路由器与 NAT 清单）、VMware ESXi / Proxmox VE 虚拟化、多云账号与云费用账单、15 类数据库与消息中间件以及多 Kubernetes 集群。
- **🔐 零信任远程访问与跨网段穿透**：Web SSH 支持 **多宫格分屏、多会话同步输入广播、侧栏实时监控、单次不透明 Ticket、HostKey 校验与 asciinema 录像**；无客户端浏览器远程桌面采用 **IronRDP Web/WASM + Devolutions Gateway**，支持本地与远程剪贴板/文件直粘、断点续传、文件夹拖拽与 WebM 录屏；内置 **跨网段站点网关** 主动回连穿透隔离专网，统一中继 SSH、RDP、Agent 与监控指标。
- **📡 深度可观测、中间件会话治理与全新 SQL IDE**：整合统一监控大盘与 **NOC 暗色值班大屏**、**5 大类 25+ 协议可用性拨测（支持从本机 Agent 自动发现服务并批量纳管）与公开状态页**、**升级版中间件深度诊断工作台（支持慢 SQL / 锁等待洞察、阻塞会话受控 Session Kill 与 APM 爆炸半径联动）**、**页内多标签 SQL IDE**、网络设备 SNMP/SSH 与华为 SSL VPN 监控、主机应用日志监控（Agent + Loki）、文件备份监控，并在容器模块打通 **紧凑型 Loki 日志 ↔ Tempo/OTel APM 拓扑（含外部中间件虚拟节点与反向爆炸半径） ↔ 离线 Java 17/Arthas 诊断** 多标签保活联动。
- **🛡️ 企业级权限治理与全链路合规审计**：提供双视图用户治理、Master-Detail 角色权限工作台、**四维细粒度权限 + AIOps 5 级权限/资源作用域隔离 + 用户级临时个人授权**、滑动活跃会话自动续期、仓库外 `0600` **AES-256-GCM 密钥环**信封加密、TOTP MFA / LDAP 集成、全链路审计以及保护关联故障证据的分类授权留存清理引擎。
- **🚀 全场景灵活交付**：同时支持源码开发、Docker Compose 一键部署、单机生产交付、**全离线安装包 / 整库迁移包** 以及 **Kubernetes Helm Chart**。

---

## 系统架构

```mermaid
flowchart TB
    subgraph Client["接入与指挥展现层"]
        Web["OpsCenter Web 控制台（Vue 3 · TypeScript · Element Plus · ECharts）"]
        Cockpit["全息运维驾驶舱 · NOC 暗色值班大屏 · 公开服务状态页（/status/:slug）"]
        RemoteUI["零信任交互工作台（xterm.js 多屏 SSH · IronRDP WASM 浏览器桌面）"]
    end

    subgraph Core["核心控制平面 · AIOps 引擎 · 五大内置插件"]
        Nginx["Nginx 反向代理 · WebSocket 隧道 · SSE 流式网关"]
        Server["opshub 核心服务（Go / Gin / GORM）：资产 · 凭据密钥环 · 数据库治理与 SQL IDE · 虚拟化 · 网络设备 · 巡检 · 云费用 · 四维 RBAC · MFA/LDAP · 合规审计与留存治理"]
        AIOps["全链路 AIOps 引擎：五层并发取证 · 四维排他研判 · 10 大工具链（2s 进程/FD 探针 & AST 只读 SSH） · 生产只读/开发测试受控修复 · 5 级权限与配额治理"]
        Plugins["五大内置插件：Kubernetes 容器管理 · 监控中心（含中间件深度诊断 & Session Kill） · Nginx 统计 · SSL 证书 · 任务中心"]
    end

    subgraph Infra["数据存储 · 可观测底座 · 智能推理"]
        MySQL[("MySQL 8.0 业务与审计库")]
        Redis[("Redis 7 缓存与实时态势")]
        Prom["Prometheus 时序指标与告警"]
        Loki["Grafana Loki 容器与主机日志"]
        Tempo["Grafana Tempo / OTel APM 链路追踪"]
        RDPGW["Devolutions Gateway 浏览器 RDP 网关"]
        LLM["多模型智能代理路由（Google Gemini 4 · DeepSeek · 通义千问 · 内网 Ollama/vLLM）"]
    end

    subgraph Edge["边缘采集 · 跨网段站点网关 · 受管全栈基础设施"]
        Agent["opshub-agent（Linux / Windows · amd64 / arm64）"]
        SiteGW["opshub-site-gateway（隔离专网穿透：SSH / RDP / Agent / 指标中继）"]
        Targets["受管全栈目标：Linux/Windows 主机 · 15 类数据库与中间件 · 防火墙/网络设备/VPN · ESXi/PVE · 多 K8s 集群 · 多云"]
    end

    Web --> Nginx
    Cockpit --> Nginx
    RemoteUI --> Nginx
    Nginx --> Server
    Server <--> AIOps
    Server <--> Plugins
    AIOps <--> Plugins
    AIOps -.->|"可选 · 离线亦可独立取证"| LLM
    Server --> MySQL
    Server --> Redis
    Server <--> Prom
    Server <--> Loki
    Server <--> Tempo
    Server <--> RDPGW
    Server <--> Agent
    Server <--> SiteGW
    SiteGW <--> Agent
    Agent --> Targets
    Server --> Targets
```

---

## 核心能力全景

### 1. 全链路智能运维（Full-Chain AIOps）

采用 **「统一智能研判工作台（`/monitor/aiops`）+ 全平台业务现场一键唤起抽屉 + 全局 AI 调查入口」** 双轨体验，贯穿 K8s Pod/工作负载/节点、监控大盘、主机告警、数据库诊断、主机巡检与任务失败归因全场景：

| 核心模块 | 能力详解 |
| :--- | :--- |
| **五层全链路上下文穿透引擎** | 后端 Go 并发取证器在数秒内自动拉齐 **L1 实例/编排与第一现场快照 → L2 发版/ConfigMap Diff/K8s 审计/SSH 风险命令/任务变更 → L3 容器 `--previous` 崩溃日志/Loki 聚类/Tempo 异常 Span → L4 Node→宿主机资产→ESXi 母机资源与 Top 争抢进程 → L5 网卡丢包错包/Endpoints/外部中间件与数据库对账** 五层完整证据图谱。 |
| **告警瞬间第一现场定格快照** | 在主机阈值/守护告警、应用日志告警、可用性拨测首次触发或升级为紧急时，旁路异步定格瞬时指标、按告警类型智能排序的 Top CPU/RSS/IO 进程、监听端口、挂载点水位与脱敏错误日志，彻底解决“进程闪退后查无对证”难题，同时绝不阻塞原告警投递通道。 |
| **四维交叉排他研判 + 多模型智能代理路由** | 强制围绕 **配置与发版变更 / 节点与宿主机资源 / 网络与下游依赖 / 应用代码与运行时** 四个维度逐一核验（已确认 / 高度疑似 / 已排除 / 证据不足），支持 **SSE 流式**实时呈现取证进度、思考链与结构化 GFM 研判报告。原生内置 **Google Gemini 4（如 `gemini-4-hydrogen` / `gemini-4-neon` / `gemini-4-carbon`）、DeepSeek 官方、通义千问 DashScope、内网私有 Ollama/vLLM 与自定义兼容接口**，支持 **按供应商独立加密记忆 API Key** 与 **智能正向代理路由**（`disabled` / `overseas_only` 仅海外模型自动走代理 / `always`）。 |
| **AI 交互式排障对话与 10 大工具链** | 支持自然语言多轮深度排障，AI 按需自主编排 **10 大平台工具**：① 检索平台资产与活跃告警、② 读取主机实时指标与进程/端口快照、③ **2 秒 Linux 进程 CPU/RSS/FD 文件描述符增量探针**（精准捕捉瞬时毛刺与句柄泄漏）、④ **受控只读 SSH 上主机排查**（内置 AST 语法级白名单校验，支持多管道与 `2>/dev/null` 安全过滤）、⑤ 穿透核查 K8s 资源与容器日志、⑥ 查询 APM 调用拓扑/关键路径压缩与外部依赖爆炸半径、⑦ 读取数据库实时会话/慢 SQL/锁等待、⑧ 检索近期风险操作与任务变更审计、⑨ **开发/测试环境受控主机修复执行**、⑩ **开发/测试环境受控 K8s 工作负载修复执行**。 |
| **环境分级治理、5 级 RBAC 与配额策略** | **生产环境严格只读、开发/测试环境可受控修复**：依托资产与集群环境标签实施硬边界隔离，所有上机探针与受控修复操作统一留痕于 **上机与变更执行审计** 页签；提供 **5 级 AIOps 功能权限**（单次研判 `aiops:diagnose`、调查对话 `aiops:chat`、只读 SSH `aiops:ssh:execute`、案例管理 `aiops:case:manage`、开发测试受控修复 `aiops:remediate:devtest`），叠加登录用户资源作用域隔离、每日个人调用配额（`DailyQuotaPerUser`）及三级 SSH 探针策略（会话授权 / 每次人工审批 / 全局禁用）。 |
| **拓扑事件簇与亚健康主动巡航** | 无侵入在线聚合同一站点网关、虚拟化宿主机、同主机多源或同 K8s 应用关联告警为 **拓扑事件簇**（清晰区分共因连锁故障与并发独立异常）；支持链路恢复后的 **恢复完整性核查** 与 **未告警盲区亚健康隐患主动巡航**。 |
| **案例记忆闭环与安全红线** | 10 秒极简结单归档已确认根因，自动提取故障特征指纹并在下次命中相似故障时自动提示历史经验（Case Memory）；严格继承当前登录用户 RBAC 权限与资源边界，内置语义保留式精准脱敏，支持一键跳转 **真 WebSSH 预填只读命令**、**容器日志上下文** 与 **SSH 录屏风险前 5 秒精准定位**。 |

---

### 2. 全息运维指挥舱与统一监控大盘

- **首页全息运维驾驶舱（`/dashboard`）**：全新 Bento 紧凑驾驶舱设计，支持 **晶透亮舱 / 全息暗舱** 一键切换、**`Ctrl+K` / `⌘K` 全息指令面板**、实时运行脉冲仪、顶部直达 AI 快捷研判输入框与场景灵感胶囊、五大域全景资产矩阵（主机与专网、容器与云原生、数据库与虚拟化、网络与证书凭据、巡检与自动化作业）、可置顶收藏的快捷启动坞、待办风险治理雷达、7 日运维变更脉搏（自动过滤机器心跳噪音）及最近工作续接一键重连。
- **统一监控大盘与 NOC 暗色值班大屏（`/monitor/overview`）**：一站式聚合全网综合运行健康度评分、活跃故障作战台（支持 **告警明细 / 拓扑聚合** 切换、按域筛选、一键 AI 研判/曲线/排障）、多站点网关与中心直连采集拓扑、主机实时负载与离线/挂载热点榜（支持 CPU/内存/磁盘/IO/网络/离线切换与就地展开趋势曲线）、集群资源包络趋势以及五大业务域健康卡片闭环下钻，并支持一键进入 **全屏 NOC 暗色值班大屏模式**。

---

### 3. 全栈资产中心、跨网段网关与零信任远程访问

| 模块 | 核心能力 |
| :--- | :--- |
| **主机资产管理** | Linux（SSH）/ Windows（WinRM）直连导入向导与 Excel 批量导入、**环境分级标签（生产/测试/开发）**、**多视角资产导航**（分组树 / 虚拟化拓扑 / 站点网关 / 标签）、行内分组管理与批量移动、物理机/虚拟机形态自动识别与锁定；升级版主机采集工作台提供 **15m / 1h / 6h / 24h 多周期性能趋势**、**实时资源快照（含 LVM `dm-*` 与 Windows 磁盘 IO、磁盘压力、inode、IO Wait、Load、多网卡读写）**、**磁盘到业务进程关联分析**、资产清单、监控守护工作台与 SFTP 文件管理。 |
| **零信任统一连接工作台** | 统一汇聚 Web SSH 与浏览器远程桌面（最近连接与收藏）：<br/>• **Web SSH 多屏终端**：支持单窗口与 **多宫格分屏**、**多会话同步输入广播**、**右侧栏实时主机监控（CPU/负载/内存/磁盘/多网卡）**、跟随终端目录的文件浏览器与快速上传、单次不透明 Ticket、HostKey 校验与 asciinema 录像审计。<br/>• **无客户端浏览器远程桌面**：基于 **IronRDP Web/WASM + Devolutions Gateway**，支持固定分辨率与会话诊断、**本地到远程直接粘贴文本/图片/流式文件**、远程剪贴板自动同步、**断点续传（IndexedDB 刷新/克隆标签自动恢复）**、文件夹拖拽传输、剪贴板审计与 WebM 录屏回放。 |
| **Agent 治理与跨网段站点网关** | 一键部署/重装/卸载跨平台 Agent（Linux/Windows `amd64`/`arm64`），支持 **自定义采集上报周期在线热更新（Hot-Reload）与 15 秒高频本地指标采样**、版本心跳治理与连通性预检安全升级；内置 **站点网关（`opshub-site-gateway`）**，部署于隔离专网主动回连中心平台，中继 SSH/RDP 隧道、Windows 文件上传、Agent 上报与 Prometheus 指标，支持网关本机自巡检、自监控趋势及 Windows 签名在线升级。 |
| **凭据中心** | 按主机、数据库、中间件、平台分类管理（密码、SSH 密钥、WinRM、DB/Redis ACL、Bearer/Basic、SASL、X.509、SNMP v3）；仓库外 `0600` **AES-256-GCM 密钥环**信封加密，支持密钥轮换、只写凭据轮换、绑定关系防误删与操作审计。 |
| **主机巡检中心** | 单机、批量与跨站点网关巡检，支持版本化巡检模板（含允许暴露端口与排除日志规则）、定时计划、历史报告差异对比、告警/可用性/日志多源联动、问题复检闭环，自动生成 **DOCX 巡检报告** 并支持邮件附件与飞书卡片交付重试。 |
| **网络设备统一工作台** | 防火墙、交换机、路由器台账、监控与配置一体化工作台，支持 SNMP v2c/v3 与 SSH 遥测、接口流量与链路健康趋势、**防火墙 NAT 清单与端口映射预览** 以及 **华为 SSL VPN** 在线用户监控。 |
| **虚拟化平台** | 纳管 **VMware ESXi / vCenter** 与 **Proxmox VE（PVE）**，提供定时同步、平台与集群资源趋势、虚拟化拓扑视图、虚机电源管理、快照（创建/回滚/删除）、控制台入口及一键纳管为主机资产。 |
| **多云账号与云费用治理** | 支持阿里云、腾讯云、AWS、华为云、京东云账号接入与云主机一键导入；费用管理支持阿里云月账单/日明细/OSS 账单导入、腾讯云账单、高德地图账单与服务用量同步、费用分布分析与对账任务。 |

---

### 4. 数据库全生命周期治理与中间件监控控制台

数据库能力清晰划分为 **资产 → 数据库管理**（实例、权限、结构、SQL 控制台、拓扑）、**监控中心 → 中间件监控**（`/monitor/databases`）与 **操作审计 → 数据库操作**（`/audit/database-operations`）：

- **中间件监控与深度诊断工作台**：统一纳管关系型数据库（MySQL / PostgreSQL，支持 **已核验 PG 节点集群分组及按库 Per-Database 细粒度指标、容量与告警治理**）、缓存（Redis 内存/键空间/慢日志深度洞察）、搜索引擎（Elasticsearch 分片就绪度、未分配副本与索引健康）及消息队列主动拨测（RabbitMQ 节点与队列积压 / Kafka / MQTT）；进入 **深度诊断工作台** 即可查看实时吞吐与缓冲池趋势、**高耗时慢 SQL Top 排行、活跃会话与锁等待链、阻塞死锁会话受控终止（Session Kill）**、主从复制延迟，并原生联动 **上游 APM 微服务调用爆炸半径分析** 与一键 AI 联合研判。
- **页内一体化数据库工作台与精细权限**：重构为页内多面板工作台（实例概览、结构与数据字典、SQL IDE、集群与主从拓扑），按角色分配实例级 10 项对象权限（查看、查询、导出、写入、诊断、拓扑、管理、无限制查询、写计划、DDL），支持草稿态直连预检与白名单模式。
- **结构发现与对象浏览**：自动同步库/Schema/表/字段/索引/表关系，支持 **PostgreSQL 多库清单与对象浏览器**、DDL 预览与数据字典导出。
- **全新内嵌多标签 SQL IDE**：内置专业代码编辑器与多引擎常用诊断 SQL 模板库，支持多标签查询（只读自动 `LIMIT` 保护）、SQL 格式化、执行计划（`EXPLAIN`）、结果集导出、历史与收藏；写操作（DML）与结构变更（DDL）默认关闭，开启后强制预检、影响行数阈值保护、原因必填、二次确认与全量审计。

<details>
<summary><b>展开查看 15 类数据库分级支持矩阵</b></summary>

| 数据库类型 | 连接测试 | 结构同步 | SQL / 命令查询 | 诊断与容量 | 拓扑 / 复制 |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **MySQL / MariaDB** | ✅ | ✅ | ✅（含写/DDL 治理） | ✅ | ✅ |
| **PostgreSQL** | ✅ | ✅（含多库对象浏览） | ✅（含写/DDL 治理） | ✅ | ✅ |
| **Redis** | ✅ | ✅（逻辑 DB / Key） | ✅（命令查询） | ✅ | ✅ |
| **Elasticsearch / OpenSearch** | ✅ | — | — | ✅（集群分片与健康巡检） | ✅ |
| **SQL Server / ClickHouse / Oracle** | ✅ | ✅ | ✅ | 基础诊断与容量 | — |
| **TiDB / OceanBase / openGauss / Kingbase** | ✅ | ✅ | ✅（只读兼容） | 容量采集 | — |
| **MongoDB** | — | — | — | — | ✅（拓扑治理） |
| **达梦 Dameng** | 预留建档 | 预留 | 预留 | 预留 | 预留 |

</details>

---

### 5. 全栈可观测性与统一告警通知

| 模块 | 核心能力 |
| :--- | :--- |
| **主机监控与模板化告警** | 基于 Agent + Prometheus 的主机实时指标（融合内核 `cpu_seconds_total` 全周期采样精准计算均值 CPU）、历史趋势、进程与端口守护；主机告警自动携带 **所属客户与专网站点网关上下文**，支持规则模板、预览、版本历史、活跃告警自动对账与故障单确认（Ack/Unack）。 |
| **统一可用性监控、服务发现与状态页** | 支持 **5 大类 25+ 协议探针**（中心服务端 + 普通 Agent 主动拨测与随主机上报同步），内置 **从本机 Agent 自动发现运行服务并预览批量纳管**，支持按 **主机 / 站点网关 / 业务分组** 三维视图治理、24h 绿色心跳条、维护窗口、依赖抑制、Uptime Kuma 格式导入导出以及 **对外公开服务状态页**（`/status/:slug`）。 |
| **应用日志监控（Agent + Loki）** | Agent 自动发现并采集主机应用日志上报至 Loki，支持规则模板、批量接入、启停生命周期控制、14 天积压历史补传、关键词告警规则与在线日志阅读器。 |
| **文件备份监控** | 监控本地目录或远程主机（SSH/SFTP + HostKey 固定）备份产物，支持命名与周期策略校验、过期/缺失告警与归档安全下载。 |
| **统一告警路由与日志** | 汇集主机、可用性、日志、文件备份、主机巡检与 K8s 巡检告警事件，支持 **邮件、企业微信、钉钉、飞书、Webhook** 通道连通性测试、接收人分组路由与全量告警发送审计日志。 |

<details>
<summary><b>展开查看可用性监控支持的 5 大类 25+ 协议探针</b></summary>

- **网络与网站**：HTTP(S)、HTTP Keyword、HTTP JSON（JSON Pointer 断言）、Real Browser（内置 Chromium 真实浏览器探测）、Ping（ICMP）、TCP、DNS、NTP、SFTP、SMTP、WebSocket、gRPC
- **数据库**：MySQL、PostgreSQL、SQL Server、MongoDB、Oracle、Redis
- **消息中间件**：Kafka、Kafka Consumer Lag、Kafka Producer、RabbitMQ、RabbitMQ 队列积压、MQTT
- **主机与设备**：Docker 容器存活、Systemd 系统服务、PM2 进程（Agent 侧探测）、SNMP v2c/v3
- **状态与汇总**：Push 被动心跳上报、Group 分组聚合、Manual 人工状态

</details>

---

### 6. 云原生 Kubernetes 管理与深度 APM 可观测

- **多集群治理与全新资源探索器**：多集群统一纳管；**重构后的资源探索器**覆盖 **19 类核心与扩展资源**（已整合分组式 CRD 目录、全命名空间查询、脱敏 YAML、快速检查抽屉与 Service/Ingress 拓扑关系图）；**应用与故障证据工作台**支持团队共享、可视化资源绑定及主机/数据库跨层关联。
- **节点、工作负载与发布治理**：节点详情/镜像/标签污点/Cordon & Drain/Node Shell；**工作负载 Pod 状态自动实时刷新与陈旧异常（Stale）Pod 一键恢复**、YAML 干跑、历史 Revision 对比回滚、批量操作；Pod Shell、容器文件浏览器、临时 Debug 容器；Helm 只读浏览与变更计划；目标作用域 CI 发布凭证；集群批量巡检与报告导出。
- **云原生三大排查工作台 + 多标签保活（`InvestigationTabs`）**：顶部胶囊式排查页签支持多达 8 个日志/链路会话并行保活与一键跨视图联动：
  - **紧凑型 Loki 容器日志工作台**：高信息密度紧凑布局、快捷分面筛选、本地正则检索、智能摘要、异常堆栈自动折叠、时间分布直方图、实时 Tail 流、保存查询与分享导出；
  - **Tempo / OTel APM 链路追踪与暗色作战室拓扑**：支持按目标抓取命名空间精准自检 Spans 健康度、按 Trace ID 或服务/耗时/错误搜索、多维性能视图、**暗色作战室风 Sugiyama 分层流光服务拓扑**（边级 P95 耗时与侧栏检查器）、**外部中间件虚拟节点自动发现**（自动关联 K8s Endpoints、宿主机与已纳管数据库资产）、**反向爆炸半径分析**、关键路径 Trace 压缩，并同屏联动关联 Loki 上下文日志；
  - **离线 Java 17 + Arthas 4.0.2 应用诊断**：平台自带离线诊断运行时，支持线程/堆栈/JVM/内存分析、反编译 `jad`、火焰图与实时 `trace` / `watch` / `monitor`。
- **网络、存储与多租户安全**：Service/Ingress/Endpoints/NetworkPolicy 与入口流量只读治理；**存储工作台**（PVC/PV/StorageClass/CSI/VolumeSnapshot 容量与策略计划引擎）；平台成员绑定、用户 KubeConfig 签发与彻底吊销、命名空间授权与终端会话审计回放。

---

### 7. 运维工具插件生态

- **Nginx 统计分析**：同时支持 **主机 Nginx（SSH）** 与 **K8s Ingress-Nginx** 访问日志采集（定时/手动/历史补采/文件与 URL 导入），提供 PV/UV、GeoIP 地域与设备分布、Top URL/IP 分析、数据日报与定时订阅、性能分析、安全分析与动作规则、会话路径追踪与解析规则在线测试。
- **SSL 证书全自动治理**：集成 ACME（`lego`）自动申请与续期、阿里云云证书同步、手动导入；DNS-01 验证支持 **阿里云 DNS、AWS Route53、Cloudflare、华为云 DNS**；支持自动部署到 **主机 Nginx（SSH）** 与 **Kubernetes Secret** 并记录完整任务流水。
- **任务中心**：批量脚本与命令执行、可复用任务模板、多主机文件分发、Ansible 作业编排与执行记录导出。

---

### 8. 企业级安全、四维权限治理与数据合规审计

- **认证与账号安全**：本地账号（bcrypt、密码复杂度、Redis 图形验证码、失败锁定、**滑动活跃会话自动续期与默认 8 小时空闲超时**）、**TOTP MFA 两步验证**（支持全员强制与信任设备）、**LDAP / LDAPS / StartTLS** 企业目录集成与首次登录自动建号。*(注：`identity` 模块已预置 OAuth2/OIDC 与应用门户架构，默认关闭。)*
- **四维细粒度权限治理工作台**：
  - **双视图用户治理工作台**：支持安全态势分面筛选、批量操作、入职凭据单与详情抽屉；
  - **全页 Master-Detail 角色权限工作台**：统一编排平台三级菜单/按钮 RBAC（含 **AIOps 5 级功能权限与环境分级受控修复授权**）、主机 7 位掩码权限（查看/编辑/删除/终端/文件/采集/桌面）、数据库实例 10 项对象权限、Kubernetes 集群/命名空间权限，内置 **资源权限反查** 与 **用户有效权限合并预览**；
  - **用户级个人临时授权**：支持向个人授予带过期时间的主机/菜单补充权限及一键权限克隆。
- **全链路审计与分类留存存储治理**：覆盖操作日志、登录归属地日志、数据变更日志、SQL 级数据库操作审计、SSH 命令与 asciinema 录像、桌面 WebM 录像（兼容旧 `.guac` 回放）、**AI 上机与变更执行审计**、K8s 终端/文件/CRD 审计与虚拟化审计；内置 **按类别独立授权的分层留存策略、清理草稿预览校验（自动识别并保护关联故障证据）、定时清理任务追踪、经核验的 Prometheus 留存策略联动与作用域化 Nginx 清理任务**，并提供先预览后审批的 `storage-maintenance` 历史清理 CLI。

---

## 界面全景展示

> 以下界面截图均来自当前最新版本真实运行环境，已对公网出口 IP、内部站点名称与组织信息完成脱敏处理。

### 一、全链路 AIOps 智能研判与统一监控大盘

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/aiops-chat-conclusion.png" alt="AI 智能研判 · 自主工具调用与根因结论"/>
      <br/><sub><b>AI 调查对话 · 多步现场取证与根因结论</b><br/>自主串联 APM 拓扑、外部依赖爆炸半径与 K8s 日志，输出结构化故障研判</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/aiops-chat-evidence.png" alt="AI 智能研判 · 跨层深度证据链"/>
      <br/><sub><b>AI 调查对话 · 深度证据链与日志原文核验</b><br/>自动拉取正常依赖对照组、容器日志原文、发版变更态与资产告警交叉佐证</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/monitor-overview.png" alt="统一监控大盘"/>
      <br/><sub><b>统一监控大盘（支持 NOC 暗色值班大屏）</b><br/>全网健康度评分、活跃故障作战台、多站点网关拓扑、主机负载热点与域级下钻</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/middleware-monitoring.png" alt="中间件监控控制台"/>
      <br/><sub><b>中间件监控控制台</b><br/>统一观测 Elasticsearch 分片、PostgreSQL、Redis 深度指标与 RabbitMQ/MQTT 24h 拨测</sub>
    </td>
  </tr>
</table>

### 二、基础设施、主机深度遥测与零信任安全终端

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/hosts-management.png" alt="主机资产管理"/>
      <br/><sub><b>主机资产管理</b><br/>分组/拓扑/站点/标签多视角导航、形态识别、实时资源水位与连接能力</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/host-detail-metrics.png" alt="主机采集详情与性能趋势"/>
      <br/><sub><b>主机采集详情与性能趋势</b><br/>实时资源快照（CPU/内存/磁盘压力/IO Wait/inode）与多周期历史趋势</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/web-terminal-grid.png" alt="Web SSH 四宫格分屏终端"/>
      <br/><sub><b>Web SSH 多屏终端</b><br/>支持四宫格分屏并行运维、多会话同步输入广播、资产树直连与快速文件上传</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/web-terminal-monitor.png" alt="Web SSH 侧栏实时监控"/>
      <br/><sub><b>Web SSH 侧栏实时主机监控</b><br/>终端排障同步观测目标主机多网卡吞吐、CPU 负载、内存与各挂载点水位</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/agents.jpg" alt="Agent 治理与跨网段站点网关"/>
      <br/><sub><b>Agent 治理与跨网段站点网关</b><br/>全网版本与心跳治理、预检批量安全升级、隔离专网站点网关接入</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/login.jpg" alt="企业级登录认证"/>
      <br/><sub><b>企业级安全认证</b><br/>支持本地账号、LDAP/LDAPS 目录集成、Redis 图形验证码与 TOTP 两步验证</sub>
    </td>
  </tr>
</table>

### 三、数据库治理、全栈可观测与云原生 Kubernetes

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/database-schema.png" alt="数据库管理与结构浏览"/>
      <br/><sub><b>数据库治理工作台</b><br/>15 类数据库纳管、实例对象权限、结构/DDL 浏览、受控 SQL 控制台与拓扑</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/availability.png" alt="统一可用性监控"/>
      <br/><sub><b>统一可用性监控</b><br/>5 大类 25+ 协议探针、24h 心跳条、维护窗口与对外公开服务状态页</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/monitor-logs.jpg" alt="主机应用日志监控"/>
      <br/><sub><b>主机应用日志监控</b><br/>Agent 自动采集上报 Loki、规则模板、批量接入、积压补传与关键词告警</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/k8s-nodes.png" alt="Kubernetes 节点与容器管理"/>
      <br/><sub><b>Kubernetes 多集群容器管理</b><br/>节点/工作负载/19 类资源探索/存储/网络/访问控制/Java 应用诊断一站式治理</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/k8s-logging.jpg" alt="K8s Loki 容器日志工作台"/>
      <br/><sub><b>容器日志查询工作台（Loki）</b><br/>快捷分面、时间直方图、上下文检索、异常堆栈折叠、实时 Tail 与导出</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/images/screenshots/k8s-tracing.jpg" alt="K8s Tempo APM 链路追踪工作台"/>
      <br/><sub><b>容器链路追踪与 APM 工作台（Tempo）</b><br/>调用链瀑布图、暗色作战室服务拓扑、外部中间件穿透与关联日志双向联动</sub>
    </td>
  </tr>
</table>

---

## 技术栈与组件

### 后端技术栈

| 类别 | 技术 / 组件 | 版本 / 说明 |
| :--- | :--- | :--- |
| 语言与核心框架 | Go / Gin / GORM | Go `1.25.7` · Gin `1.11` · GORM `1.31` · Cobra · Viper · Zap |
| 平台存储与缓存 | MySQL / Redis | MySQL `8.0+` · Redis `7+`（`go-redis/v9`） |
| 智能运维推理 | 多模型协议 + SSE + 智能代理路由 | Google Gemini 4 · DeepSeek（Chat / Reasoner）· 通义千问 DashScope · 内网 Ollama / vLLM |
| 容器与云原生 | client-go / Helm / Arthas | `k8s.io/client-go 0.35` · `helm v3.19` · 离线 Java 17 + Arthas `4.0.2` |
| 可观测性生态 | Prometheus / Loki / Tempo / OTel | `prometheus/client_golang` · Prometheus `2.54` · Loki `3.7` · Tempo / OTLP |
| 远程访问与安全 | SSH / WinRM / IronRDP / Keyring | `x/crypto/ssh` · `winrm` · Devolutions Gateway `2026.3` · JWT · TOTP MFA · LDAP · AES-256-GCM |
| 多协议与云生态 | 数据库 / 网络 / 虚拟化 / 云 / 探测 | `pgx` / `go-mssqldb` / `clickhouse-go` / `go-ora` · `gosnmp` · `govmomi` · 阿里/腾讯/华为/AWS/Cloudflare SDK · `lego` · `chromedp` |

### 前端技术栈

| 类别 | 技术 / 组件 | 版本 / 说明 |
| :--- | :--- | :--- |
| 核心框架 | Vue / TypeScript / Vite | Vue `3.5` · TypeScript `5.9` · Vite `5.4` · Pinia `3.0` · Vue Router `4.6` · Node.js `20` |
| UI 与可视化 | Element Plus / ECharts / Sass | Element Plus `2.13` · ECharts `5.6` |
| 运维交互组件 | xterm.js / IronRDP / 回放导出 | `@xterm/xterm 6.0` · `@devolutions/iron-remote-desktop` · `asciinema-player` · `jsPDF` · `js-yaml` |
| 质量保障 | Vitest / Playwright / axe | 单元测试、Mock E2E 与无障碍自动化测试 |

### 多二进制组件清单（`cmd/`）

| 组件 | 说明 |
| :--- | :--- |
| `opshub`（`cmd/server` / `config` / `version` / `capabilityreadonly`） | 主服务端程序，包含配置校验、版本信息与只读可观测能力前置检查子命令。 |
| `opshub-agent`（`cmd/agent`） | 跨平台主机 Agent（Linux/Windows `amd64`/`arm64`），负责指标暴露（默认 `:19100`）、主机与数据库采集、应用日志上报/补传、本地拨测与文件传输 v2。 |
| `opshub-site-gateway`（`cmd/site-gateway`） | 跨平台站点网关，部署于隔离专网，主动回连中心平台实现 Agent 中继、SSH/RDP 隧道穿透、Prometheus 指标中继与 Windows 签名在线升级。 |
| `arthas-client`（`cmd/arthas-client`） | Kubernetes Java 17 诊断辅助程序，随离线诊断包打包进后端镜像。 |
| `storage-maintenance`（`cmd/storage-maintenance`） | 先生成 SHA256 预览计划、再审批执行的数据库历史数据分批清理 CLI。 |
| `passwordhash`（`cmd/passwordhash`） | 从标准输入生成管理员密码 bcrypt 哈希，用于离线安装初始化。 |

---

## 快速开始

### 环境要求

- **容器部署**：Docker 24+、Docker Compose v2+
- **源码开发**：Go `1.25.7+`、Node.js `20+`、MySQL `8.0+`、Redis `7+`

### 方式一：Docker Compose 快速部署（推荐）

首次部署前需在项目根目录创建 `.env` 文件，显式配置数据库、缓存、JWT 与初始管理员密码（切勿在生产环境使用弱密码）：

```bash
git clone https://github.com/axingzys/AiOps.git
cd AiOps

cat > .env <<'EOF'
MYSQL_ROOT_PASSWORD=<强密码>
REDIS_PASSWORD=<强密码>
OPSHUB_SERVER_JWT_SECRET=<至少32位随机密钥>
OPSHUB_BOOTSTRAP_ADMIN_PASSWORD=<首次登录管理员强密码>
EOF
```

构建前后端镜像（自动交叉编译多平台 Agent、站点网关与离线 Java 诊断包）并启动核心服务：

```bash
bash build-images.sh
bash scripts/compose.sh
```

按需启用浏览器远程桌面或 Prometheus 监控组件：

```bash
# 启用 IronRDP 远程桌面网关（首次需先生成签名密钥与 CredSSP 证书）
bash deploy/compose/ensure-desktop-gateway.sh ./data/desktop-gateway
# 在 .env 中设置 OPSHUB_DESKTOP_ENABLED=true 后启动：
bash scripts/compose.sh --profile desktop up -d

# 启用 Prometheus 与站点网关指标接收器
bash scripts/compose.sh --profile monitoring up -d
```

> **凭据密钥环安全提醒**：`scripts/compose.sh` 首次启动时会在仓库外部的 `${XDG_STATE_HOME:-$HOME/.local/state}/opshub/secrets/credential-keyring.json` 原子生成凭据加密 keyring（权限 `0600`，支持通过 `OPSHUB_CREDENTIAL_KEYRING_HOST_FILE` 指定企业密钥目录）。**请务必将数据库与 keyring 作为同一恢复单元备份**，丢失或覆盖 keyring 将导致已加密保存的凭据无法解密。

> **启用全链路 AIOps 智能研判**：服务启动后，使用管理员登录进入 **系统管理 → 系统配置 → 智能运维配置**，选择预设供应商（Google Gemini 4 / DeepSeek 官方 / 通义千问 DashScope / 内网私有 Ollama·vLLM / 自定义兼容接口），按需配置智能正向代理路由（可设为仅海外模型走代理）与每日调用配额并填入 API Key（各供应商独立加密记忆）即可开启流式研判与 AI 调查对话；**未配置大模型时，五层取证与拓扑事件簇仍可离线独立使用**。

### 方式二：生产交付 / 离线部署 / Kubernetes Helm

- **单机交付、离线安装包与实例迁移**：支持 `--with-desktop`、`--with-monitoring`、`--with-logging`、完整离线包（`package-offline-bundle.sh` / `install-offline.sh --strict-offline`）以及整库迁移包，详见 [deploy/compose/README.md](deploy/compose/README.md)。
- **Kubernetes Helm Chart**：支持内置或外部 MySQL/Redis、Ingress、录像 PVC 与 GitOps 确定性渲染（强制通过 `credentialEncryption.existingSecret` 注入外部 Secret），详见 [charts/opshub/README.md](charts/opshub/README.md)。

### 方式三：本地源码开发

```bash
# 1. 克隆代码
git clone https://github.com/axingzys/AiOps.git
cd AiOps

# 2. 初始化 MySQL 数据库
mysql -u root -p -e "CREATE DATABASE opshub CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
mysql -u root -p opshub < migrations/init.sql

# 3. 准备后端配置
cp config/config.yaml.example config/config.yaml
# 编辑 config/config.yaml 中的 MySQL、Redis 与 JWT 配置

# 4. 设置首次初始化管理员密码并启动后端
export OPSHUB_BOOTSTRAP_ADMIN_PASSWORD="<管理员强密码>"
go run main.go server
```

另开终端启动前端开发服务器：

```bash
cd web
npm install
npm run dev
```

### 默认服务端口速查

| 服务 | 本地开发地址 | Docker Compose 默认地址 | 说明 |
| :--- | :--- | :--- | :--- |
| Web 前端 | `http://localhost:5173` | `http://localhost` | 使用 `admin` 与首次配置的密码登录 |
| 后端 API | `http://localhost:9876` | `http://localhost:9876` | HTTP API、WebSocket 与 SSE 入口 |
| Swagger 文档 | `http://localhost:9876/swagger/index.html` | `http://localhost:9876/swagger/index.html` | 在线接口文档 |
| MySQL / Redis | 本机默认端口 | `23306` / `26390` | Compose 宿主机映射端口 |
| Prometheus（可选） | — | `http://localhost:19090` | 启用 `--profile monitoring` 后暴露 |

---

## 项目结构

```text
AiOps/
├── cmd/                            # 多二进制与 CLI 入口
│   ├── server/                     # 主服务端启动、自动迁移与后台调度
│   ├── agent/                      # 跨平台主机/数据库/日志采集 Agent
│   ├── site-gateway/               # 跨网段站点网关（含 Windows 签名在线升级）
│   ├── arthas-client/              # K8s Java 17 / Arthas 诊断辅助端
│   ├── capabilityreadonly/         # Loki / Tempo 只读执行器前置校验工具
│   ├── storage-maintenance/        # 数据库历史留存预览与清理 CLI
│   ├── passwordhash/               # 离线部署管理员密码哈希工具
│   └── config/ · root/ · version/  # 配置、根命令与版本信息
├── config/                         # 配置模板（config.yaml.example）
├── internal/                       # 平台核心代码（分层：biz / data / service / server）
│   ├── biz/                        # aiops · asset · database · inspection · rbac · audit · mfa · system · identity(预留)
│   ├── service/                    # aiops(五层取证/排障对话/AST校验/SSE推理) · 资产/数据库/权限核心服务
│   ├── conf/                       # Viper 配置结构与环境变量映射
│   ├── plugin/                     # 内置插件生命周期与菜单注册管理
│   └── pkg/docx/                   # DOCX 主机巡检报告生成
├── pkg/                            # 跨组件公共库
│   ├── agentdb/ · agentfiles/ · agentgateway/ · agentlogs/ · agentmetrics/ · agentprocess/
│   ├── availabilityprobe/          # 多协议可用性探针、SNMP 与华为 SSL VPN 采集
│   ├── desktop/                    # IronRDP / Devolutions Gateway 集成
│   └── collector/ · logpolicy/ · middleware/ · redact/ · ssh/
├── plugins/                        # 五大内置后端插件
│   ├── kubernetes/                 # 容器管理与 APM/Loki/Tempo/Arthas 排障（独立 Go sub-module）
│   ├── monitor/                    # 监控大盘/AIOps工作台/主机/可用性/应用日志/文件备份与告警
│   ├── nginx/                      # Nginx & Ingress-Nginx 访问日志分析
│   ├── ssl-cert/                   # ACME SSL 证书签发与自动部署
│   └── task/                       # 批量命令、模板、文件分发与 Ansible
├── web/                            # Vue 3 + TypeScript 前端工程
│   ├── public/                     # 品牌 Logo 与静态资源
│   └── src/
│       ├── views/                  # dashboard · asset · monitor · kubernetes · audit · system · task · plugin
│       ├── plugins/                # 前端插件路由、工作台与菜单动态注册
│       └── stores/                 # Pinia 状态、AI 抽屉与多标签排查工作区
├── deploy/                         # 生产单机、离线包、迁移包、Loki、站点网关与 NFS 部署脚本
├── charts/opshub/                  # Kubernetes Helm Chart
├── migrations/                     # 数据库初始化 SQL 与结构说明
├── scripts/                        # Compose 封装、镜像构建与辅助脚本
├── docs/                           # Swagger 接口文档、插件开发指南与脱敏展示截图
├── build-images.sh                 # 一键镜像构建脚本
├── Dockerfile                      # 后端三阶段构建（含多平台 Agent / 站点网关 / 诊断包）
├── Dockerfile.frontend             # 前端 Node 20 + Nginx 构建
├── docker-compose.yml              # 根目录容器编排
└── Makefile                        # 本地编译、Swagger、测试与检查命令
```

---

## 相关文档

| 文档 | 链接 |
| :--- | :--- |
| Docker Compose、离线包与迁移部署指南 | [deploy/compose/README.md](deploy/compose/README.md) |
| Kubernetes Helm Chart 部署指南 | [charts/opshub/README.md](charts/opshub/README.md) |
| 数据库初始化指南 | [migrations/README.md](migrations/README.md) |
| 插件开发指南 | [docs/plugin-development/README.md](docs/plugin-development/README.md) |
| Swagger API 文档（服务启动后访问） | `http://localhost:9876/swagger/index.html` |

---

## 贡献指南

欢迎通过 Issue 反馈问题、提出建议或提交 Pull Request 参与共建：

1. Fork 本仓库
2. 基于 `main` 创建特性分支：`git checkout -b feature/your-feature`
3. 提交更改：`git commit -m "feat: 描述你的改动"`
4. 推送分支：`git push origin feature/your-feature`
5. 提交 Pull Request

---

## 许可证与联系

- **许可证**：本项目基于 **MIT License** 开源。
- **项目仓库**：[https://github.com/axingzys/AiOps](https://github.com/axingzys/AiOps)
- **演示视频**：[Bilibili — OpsCenter AI 研判实战](https://www.bilibili.com/video/BV1PKCkzHErE/)
- **问题反馈**：[GitHub Issues](https://github.com/axingzys/AiOps/issues)

---

<p align="center">
  <b>如果 OpsCenter 对你的运维工作有所帮助，欢迎点亮 Star ⭐ 支持！</b>
</p>
