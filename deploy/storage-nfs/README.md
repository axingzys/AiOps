# NFS 单卷目录用量

采集器部署在 NFS **服务端本机**，只统计配置导出根目录下的直接子目录。OpsHub 根据用户有权读取的 PVC/PV 真实绑定匹配 `spec.nfs.server/path`，无需让采集器访问 Kubernetes，也不需要给业务容器增加组件。当前支持原生 NFS PV；其他 CSI 类型继续使用已有指标并标注范围。

## 安装

依赖 Python 3、GNU coreutils 的 `du`、systemd，以及已经被目标集群 Prometheus 抓取的 node-exporter。

1. 将 `scripts/storage-nfs-directory-collector.py` 安装到 `/usr/local/lib/opshub/`。
2. 复制 `config.example.json` 到 `/etc/opshub/nfs-directory.json`，填写服务端名称、真实导出路径与本机路径。server/path 必须与 PV 字段一致。目录必须为规范的绝对路径，不能是符号链接。
3. 建立 `/var/lib/opshub/nfs-directory` 和 `/var/lib/node_exporter/textfile_collector`；状态文件仅允许 root 读取，指标目录及 `.prom` 文件允许 node-exporter 读取。
4. 为现有 node-exporter 增加 `--collector.textfile.directory=/var/lib/node_exporter/textfile_collector`。若其通过 `/:/host:ro,rslave` 挂载主机，参数改用 `/host/var/lib/node_exporter/textfile_collector`。保留现有网络、PID、挂载、镜像与抓取配置。
5. 将此目录的 service/timer 文件安装到 `/etc/systemd/system/`，运行 `systemctl daemon-reload`、`systemctl enable --now opshub-nfs-directory.timer`，首次运行 `systemctl start opshub-nfs-directory.service`。

服务默认低 CPU / I/O 优先级、只读文件系统、单目录最多 60 秒、单轮最多 600 秒，完成后约 15 分钟再次采集。页面刷新只查询 Prometheus，不触发目录扫描。超出单轮预算的目录会按上次成功时间优先进入下一轮，避免一直无法采集。

## 指标与语义

以下 gauge 使用 `nfs_server`、`nfs_path` 标签；时间通过独立 gauge 输出，不使用 textfile 不支持的样本时间戳。

- `opshub_nfs_directory_used_bytes`：目录已分配磁盘块字节数；不跟随目录内符号链接，不跨文件系统，目录内硬链接按同一个文件计数。
- `opshub_nfs_directory_last_success_timestamp_seconds`：最近一次完整成功扫描的 Unix 时间。
- `opshub_nfs_directory_scan_status`：0 成功、1 超时、2 权限不足、3 目录消失、4 身份变化、5 I/O 错误、6 单轮预算用尽。

采集结果原子替换，失败保留同一目录 inode 的最后成功值；新目录、消失或替换后的目录不复用旧值。未完成的扫描不发布部分大小。目录持续有写入时，这是扫描时间附近的近似占用，并非一致性快照。稀疏文件按实际磁盘块计量；已删除但仍打开的文件、文件系统元数据及后端快照等不在目录扫描范围，所有 PVC 占用之和不必等于后端已用空间。

目录扫描有元数据 I/O 成本；文件数较多时应降低频率/调整预算，或改接存储原生目录配额统计。调整频率时须同步调整服务端新鲜度阈值（默认 35 分钟）。当前不自动创建或强制执行 NFS 配额。

## 验证与回滚

运行 `python3 -m unittest discover -s scripts -p test_storage_nfs_directory_collector.py` 验证扫描语义；检查 systemd 服务状态、`node_textfile_scrape_error == 0`、Prometheus 中上述指标，再检查 OpsHub 的单卷覆盖率。计量应包含没有活跃 Pod 的 PVC。

回滚时停用 timer 和 service，恢复 node-exporter 原启动参数及 OpsHub 前后端镜像。保留指标和状态文件供排查；不需要修改或删除任何 NFS 业务目录。
