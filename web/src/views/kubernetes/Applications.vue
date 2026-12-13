<template>
  <main class="applications-workbench k8s-page-flow" aria-labelledby="applications-title">
    <KubernetesPageHeader
      title-id="applications-title"
      title="应用与故障证据"
      description="按业务应用聚合容器与外部依赖，在锁定时间窗口内开展穿透取证、关联下钻与处置复盘。"
      :icon="Grid"
    >
      <template #actions>
        <el-button @click="router.push('/kubernetes/explorer')">查找 Kubernetes 资源</el-button>
        <el-button @click="quickCreateVisible = true">从工作负载导入</el-button>
        <el-button class="black-button" @click="openEditor()">新建应用</el-button>
      </template>
    </KubernetesPageHeader>

    <el-alert
      v-if="prefill"
      title="已带入待绑定的 Kubernetes 资源，请选择或新建应用后在“添加绑定”中核实身份。"
      type="info"
      :closable="false"
      class="top-banner"
    />
    <el-alert
      v-else-if="invalidPrefill"
      title="资源绑定链接不完整或不合法，请从资源探索重新选择资源。"
      type="warning"
      :closable="false"
      class="top-banner"
    />
    <el-alert v-if="listError" :title="listError" type="error" :closable="false" class="top-banner">
      <el-button link @click="loadApplications">重新读取应用</el-button>
    </el-alert>

    <div class="workspace-grid">
      <!-- 左侧：应用目录导航 -->
      <aside class="surface app-directory" aria-label="应用目录" v-loading="listLoading">
        <div class="dir-header">
          <h2>应用目录</h2>
          <el-button link size="small" @click="loadApplications">刷新列表</el-button>
        </div>

        <div class="dir-filters">
          <input
            v-model="appKeyword"
            type="search"
            placeholder="搜索应用 / 负责人 / 业务系统..."
            aria-label="搜索应用目录"
            class="dir-search-input"
          />
          <div class="scope-pills" role="group" aria-label="可见范围筛选">
            <button
              v-for="tab in scopeTabs"
              :key="tab.key"
              type="button"
              class="scope-pill"
              :class="{ active: scopeFilter === tab.key }"
              @click="scopeFilter = tab.key"
            >
              {{ tab.label }}
              <span class="pill-num">{{ tab.count }}</span>
            </button>
          </div>
          <div v-if="environmentOptions.length > 1" class="env-pills" role="group" aria-label="环境筛选">
            <button
              type="button"
              class="env-chip"
              :class="{ active: envFilter === '' }"
              @click="envFilter = ''"
            >
              全部环境
            </button>
            <button
              v-for="env in environmentOptions"
              :key="env"
              type="button"
              class="env-chip"
              :class="{ active: envFilter === env }"
              @click="envFilter = envFilter === env ? '' : env"
            >
              {{ env }}
            </button>
          </div>
        </div>

        <p v-if="listTruncated" role="status" class="dir-notice">应用列表达到读取上限，部分应用未显示。</p>

        <div v-if="filteredApplications.length" class="app-cards">
          <button
            v-for="app in filteredApplications"
            :key="app.id"
            type="button"
            class="application-choice"
            :class="{ selected: app.id === selectedId }"
            :aria-pressed="app.id === selectedId"
            @click="selectApplication(app)"
          >
            <div class="choice-top">
              <strong>{{ app.name }}</strong>
              <span class="vis-badge" :data-vis="app.visibility || 'private'">
                {{ app.visibility === 'shared' ? '共享' : '私有' }}
              </span>
            </div>
            <div class="choice-meta">
              <span v-if="app.environment" class="env-tag">{{ app.environment }}</span>
              <span>{{ app.businessSystem || '未归属系统' }}</span>
              <span v-if="typeof app.bindingCount === 'number'" class="count-tag">{{ app.bindingCount }} 资源</span>
            </div>
            <span v-if="app.owner" class="choice-owner">负责人：{{ app.owner }}</span>
          </button>
        </div>

        <div v-else-if="!listLoading" class="dir-empty">
          <p class="dir-empty-title">{{ applications.length ? '没有匹配筛选条件的应用' : '暂无应用台账' }}</p>
          <p class="dir-empty-sub">
            {{ applications.length ? '请清空搜索词或切换可见范围。' : '可从集群现有工作负载一键生成，或手动创建团队共享应用。' }}
          </p>
        </div>
      </aside>

      <!-- 右侧：排障取证与资源工作区 -->
      <div v-if="selected" class="application-detail">
        <!-- 顶部：应用档案 + 锁定时间窗口命令栏 + 关键信号条 -->
        <section class="surface dossier-command-card">
          <div class="dossier-header">
            <div class="dossier-identity">
              <div class="dossier-title-row">
                <h2>{{ selected.name }}</h2>
                <span class="vis-badge" :data-vis="selected.visibility || 'private'">
                  {{ visibilityLabels[selected.visibility || 'private'] }}
                </span>
                <span v-if="selected.environment" class="env-tag">{{ selected.environment }}</span>
              </div>
              <p class="dossier-meta">
                负责人：{{ selected.owner || '未填写' }} · 环境：{{ selected.environment || '未填写' }} · 业务系统：{{ selected.businessSystem || '未填写' }}
              </p>
              <p v-if="selected.description" class="dossier-desc">{{ selected.description }}</p>
            </div>
            <div class="actions">
              <AIOpsTriggerButton
                label="AI 全链路研判"
                highlight
                :target="{
                  scenario: 'k8s_workload',
                  applicationId: selected.id,
                }"
              />
              <el-button :disabled="!timeline" @click="copyMarkdownBrief">复制故障简报</el-button>
              <el-button :disabled="selected.canManage === false" @click="openEditor(selected)">编辑应用</el-button>
              <el-button
                type="danger"
                plain
                :disabled="selected.canManage === false"
                :loading="deleting"
                @click="removeApplication"
              >
                删除应用
              </el-button>
            </div>
          </div>

          <form class="window-form" @submit.prevent="loadTimeline(true)">
            <div class="window-presets" role="group" aria-label="快捷时间窗口">
              <button type="button" class="preset-btn" :disabled="timelineLoading" @click="applyQuickMinutes(15)">近 15m</button>
              <el-button size="small" :disabled="timelineLoading" @click="resetWindow">设为最近一小时</el-button>
              <button type="button" class="preset-btn" :disabled="timelineLoading" @click="applyQuickMinutes(360)">近 6h</button>
              <button type="button" class="preset-btn" :disabled="timelineLoading" @click="applyQuickMinutes(1440)">近 24h</button>
            </div>

            <div class="window-inputs">
              <label class="inline-field">
                <span>窗口开始</span>
                <input v-model="fromInput" type="datetime-local" step="1" aria-label="证据窗口开始" />
              </label>
              <label class="inline-field">
                <span>窗口结束</span>
                <input v-model="toInput" type="datetime-local" step="1" aria-label="证据窗口结束" />
              </label>
              <el-button native-type="submit" type="primary" :disabled="!windowValid" :loading="timelineLoading">
                读取固定窗口
              </el-button>
            </div>
          </form>

          <div class="window-status-bar">
            <p v-if="!windowValid" role="alert" class="error-text">
              请选择有效起止时间，结束必须晚于开始，且不超过 24 小时。
            </p>
            <p v-else-if="windowDirty && timeline" role="status" class="dirty-text">
              时间窗口已修改，点击“读取固定窗口”后生效。
            </p>
            <p v-else-if="timeline" class="locked-meta">
              已锁定窗口：{{ evidenceTime(timeline.window.from) }} — {{ evidenceTime(timeline.window.to) }} · 采集于 {{ evidenceTime(timeline.collectedAt) }}（资源权限均按当前账号实时校验）
            </p>
          </div>

          <div v-if="timeline" class="signal-strip" aria-label="取证信号摘要">
            <div class="signal-cell">
              <span class="signal-label">绑定资源核实</span>
              <strong class="signal-val">{{ readyBindingCount }} / {{ timeline.bindings.length }}</strong>
              <span class="signal-hint">{{ abnormalBindingCount ? `${abnormalBindingCount} 项受限或待重绑` : '全部身份已核实' }}</span>
            </div>
            <div class="signal-cell" :data-tone="warningObservationCount > 0 ? 'warn' : 'ok'">
              <span class="signal-label">当前异常观测</span>
              <strong class="signal-val">{{ warningObservationCount }}</strong>
              <span class="signal-hint">实时快照（非历史状态）</span>
            </div>
            <div class="signal-cell" :data-tone="warningEventCount > 0 ? 'warn' : 'ok'">
              <span class="signal-label">窗口告警事件</span>
              <strong class="signal-val">{{ warningEventCount }} / {{ timeline.items.length }}</strong>
              <span class="signal-hint">Warning 及异常记录</span>
            </div>
            <div class="signal-cell">
              <span class="signal-label">证据来源状态</span>
              <strong class="signal-val">{{ availableSourceCount }} 已采 · {{ linkedSourceCount }} 入口</strong>
              <span class="signal-hint">{{ restrictedSourceCount ? `${restrictedSourceCount} 项受限/未配` : '覆盖正常' }}</span>
            </div>
          </div>

          <el-alert v-if="timelineError" :title="timelineError" type="error" :closable="false" class="mt-sm" />
          <el-alert
            v-if="timeline?.partial"
            title="证据范围不完整，请检查各来源的权限、可用性与截断提示；不能据此判断应用健康。"
            type="warning"
            :closable="false"
            class="mt-sm"
          />
        </section>

        <!-- 视图切换栏 -->
        <KubernetesViewBar aria-label="应用与故障证据视图">
          <button
            type="button"
            class="k8s-view-tab"
            :aria-pressed="activeView === 'overview'"
            @click="activeView = 'overview'"
          >
            排障总览
          </button>
          <button
            type="button"
            class="k8s-view-tab"
            :aria-pressed="activeView === 'topology'"
            @click="activeView = 'topology'"
          >
            资源分层与下钻 ({{ timeline?.bindings.length || 0 }})
          </button>
          <button
            type="button"
            class="k8s-view-tab"
            :aria-pressed="activeView === 'report'"
            @click="switchToReportView"
          >
            复盘记录与简报 ({{ displayedNotes.length }})
          </button>
        </KubernetesViewBar>

        <!-- 视图 1：排障总览（双栏高密度排障面板） -->
        <div v-if="activeView === 'overview'" class="overview-columns">
          <div class="main-column">
            <!-- 证据时间线 -->
            <section class="surface" aria-label="证据时间线">
              <div class="section-heading">
                <div>
                  <h2>证据时间线</h2>
                  <p class="section-caption">严格区分来源事件时间、接收时间与本次快照观测，时间缺失时不推测发生时间。</p>
                </div>
                <div v-if="timeline?.items?.length" class="timeline-filters">
                  <button
                    type="button"
                    class="filter-chip"
                    :class="{ active: onlyAbnormalEvidence }"
                    @click="onlyAbnormalEvidence = !onlyAbnormalEvidence"
                  >
                    仅看异常 ({{ abnormalEvidenceTotal }})
                  </button>
                  <select v-model="selectedBindingFilter" aria-label="按绑定资源筛选证据" class="compact-select">
                    <option value="">全部绑定资源</option>
                    <option v-for="b in timeline.bindings" :key="b.bindingId" :value="b.bindingId">
                      {{ bindingName(b.bindingId) }}
                    </option>
                  </select>
                </div>
              </div>

              <ol v-if="filteredEvidenceItems.length" class="evidence-list">
                <li
                  v-for="item in filteredEvidenceItems"
                  :key="`${item.source}/${item.id}`"
                  class="evidence-item"
                  :data-severity="item.severity || 'info'"
                  :data-basis="item.timeBasis"
                >
                  <div class="evidence-head">
                    <div class="evidence-title-group">
                      <span v-if="item.severity === 'warning'" class="sev-badge warn">告警</span>
                      <span v-else-if="item.timeBasis === 'collected_at'" class="sev-badge snapshot">当前观测</span>
                      <strong>{{ item.title }}</strong>
                    </div>
                    <div class="evidence-tags">
                      <span class="target-chip">{{ bindingName(item.bindingId) }}</span>
                      <el-tag size="small" type="info">{{ sourceLabel(item.source) }}</el-tag>
                    </div>
                  </div>

                  <p class="evidence-status-line">
                    状态：{{ item.status }}<span v-if="item.severity"> · 级别 {{ item.severity }}</span>
                  </p>

                  <dl class="evidence-times">
                    <div><dt>事件时间</dt><dd>{{ evidenceTime(item.eventTime) }}</dd></div>
                    <div><dt>接收时间</dt><dd>{{ evidenceTime(item.receivedAt) }}</dd></div>
                    <div><dt>采集时间</dt><dd>{{ evidenceTime(item.collectedAt) }}</dd></div>
                    <div><dt>时间依据</dt><dd>{{ timeBasisLabel(item.timeBasis) }}</dd></div>
                  </dl>

                  <div class="evidence-foot">
                    <span v-if="item.sourceRef" class="muted-inline">
                      来源对象：{{ item.sourceRef.kind }} · {{ item.sourceRef.namespace || '集群级' }}/{{ item.sourceRef.name }} · UID {{ item.sourceRef.uid }} · 版本 {{ item.sourceRef.resourceVersion }}
                    </span>
                    <el-button v-if="sourceLocation(item.link)" link type="primary" @click="openSource(item.link)">
                      打开证据来源
                    </el-button>
                  </div>
                </li>
              </ol>
              <el-empty
                v-else
                :description="
                  timelineLoading
                    ? '正在采集证据'
                    : timeline?.items?.length
                      ? '当前筛选条件下无匹配证据'
                      : '当前窗口没有已采集证据，请同时查看右侧来源覆盖与观测入口'
                "
              />
            </section>

            <!-- 人工处置记录 -->
            <section class="surface" aria-label="人工处置记录">
              <div class="section-heading">
                <div>
                  <h2>处置记录</h2>
                  <p class="section-caption">以下内容由用户填写，不是自动采集的证据或已验证结论。请勿记录密码、令牌和敏感正文。</p>
                </div>
                <div class="note-scope-switch" role="group" aria-label="处置记录范围">
                  <button
                    type="button"
                    class="filter-chip"
                    :class="{ active: noteScope === 'window' }"
                    @click="noteScope = 'window'"
                  >
                    当前窗口 ({{ timeline?.notes?.length || 0 }})
                  </button>
                  <button
                    type="button"
                    class="filter-chip"
                    :class="{ active: noteScope === 'all' }"
                    @click="loadAllHistoryNotes"
                  >
                    全部历史{{ allNotesLoaded ? ` (${allNotes.length})` : '' }}
                  </button>
                </div>
              </div>

              <form class="note-form" @submit.prevent="saveNote">
                <label class="note-type-field">
                  <span>记录类型</span>
                  <select v-model="noteCategory" aria-label="记录类型">
                    <option v-for="(label, category) in noteCategoryLabels" :key="category" :value="category">{{ label }}</option>
                  </select>
                </label>
                <label class="note-text">
                  <span>记录内容</span>
                  <el-input
                    v-model="noteText"
                    type="textarea"
                    :rows="2"
                    maxlength="2000"
                    show-word-limit
                    placeholder="记录观测到的事实、阶段判断、止损措施或恢复验证结果..."
                    aria-label="处置记录内容"
                  />
                </label>
                <el-button native-type="submit" :disabled="!noteText.trim() || !timeline" :loading="noteLoading">
                  保存记录
                </el-button>
              </form>

              <el-alert v-if="noteError" :title="noteError" type="error" :closable="false" class="mt-sm" />
              <p v-if="timeline?.notesTruncated" class="muted-inline">部分人工记录未返回，请缩小窗口。</p>

              <ul v-if="displayedNotes.length" class="note-list">
                <li v-for="note in displayedNotes" :key="note.id">
                  <div class="note-body">
                    <div class="note-meta-head">
                      <el-tag size="small" type="info">用户记录 · {{ noteCategoryLabels[note.category] || note.category }}</el-tag>
                      <span v-if="note.authorName" class="note-author">{{ note.authorName }}</span>
                      <small>记录于 {{ evidenceTime(note.createdAt) }}</small>
                    </div>
                    <p class="note-content">{{ note.text }}</p>
                  </div>
                  <el-button
                    v-if="note.canDelete !== false"
                    link
                    :disabled="noteLoading"
                    @click="removeNote(note.id)"
                  >
                    删除记录
                  </el-button>
                </li>
              </ul>
            </section>
          </div>

          <!-- 右辅栏：资源绑定 + 来源覆盖与一键下钻 -->
          <div class="side-column">
            <section class="surface" aria-label="显式资源绑定">
              <div class="section-heading">
                <h2>资源绑定</h2>
                <el-button
                  size="small"
                  :disabled="timelineLoading || selected.canManage === false"
                  @click="openBinding"
                >
                  添加绑定
                </el-button>
              </div>
              <p class="section-caption">绑定为显式确认的资源身份；绑工作负载将自动穿透采集受控子 Pod 状态与事件。</p>

              <el-skeleton v-if="timelineLoading" :rows="3" animated />
              <ul v-else-if="timeline?.bindings?.length" class="binding-list">
                <li
                  v-for="binding in timeline.bindings"
                  :key="binding.bindingId"
                  :data-testid="`binding-${binding.bindingId}`"
                  class="binding-card"
                  :data-status="binding.status"
                >
                  <div class="binding-main">
                    <div class="binding-title-row">
                      <span class="layer-chip">{{ bindingLayerLabels[classifyBindingLayer(binding)] }}</span>
                      <strong>
                        {{
                          binding.status === 'ready'
                            ? binding.displayName || binding.resourceRef?.name || '已授权资源'
                            : binding.kind === 'external'
                              ? '外部资产绑定'
                              : 'Kubernetes 资源绑定'
                        }}
                      </strong>
                    </div>
                    <p class="binding-status-text" :data-status="binding.status">
                      {{ bindingStatusLabels[binding.status] || binding.status }}
                    </p>
                    <template v-if="binding.status === 'ready'">
                      <p v-if="binding.resourceRef" class="binding-sub">
                        {{ binding.resourceRef.kind }} · 集群 {{ binding.resourceRef.clusterId }} / {{ binding.resourceRef.namespace || '集群级' }} · UID {{ binding.resourceRef.uid }}
                      </p>
                      <p v-if="binding.externalRef" class="binding-sub">
                        {{ assetLabels[binding.externalRef.kind] }} · ID {{ binding.externalRef.id }} · 身份 {{ binding.externalRef.identity }}
                      </p>
                      <div v-if="bindingQuickSources(binding.bindingId).length" class="quick-jump-row">
                        <button
                          v-for="src in bindingQuickSources(binding.bindingId)"
                          :key="src.source"
                          type="button"
                          class="jump-pill"
                          @click="openSource(src.link)"
                        >
                          {{ shortSourceActionLabel(src.source) }}
                        </button>
                      </div>
                      <small class="verify-stamp">核实于 {{ evidenceTime(binding.verifiedAt) }}</small>
                    </template>
                    <small v-else class="verify-stamp">绑定编号 {{ binding.bindingId }}</small>
                  </div>
                  <el-button
                    v-if="selected.canManage !== false"
                    size="small"
                    :disabled="mutationLoading"
                    @click="removeBinding(binding)"
                  >
                    解绑
                  </el-button>
                </li>
              </ul>
              <el-empty v-else :description="timelineError ? '当前无法核实绑定' : '尚未绑定资源'" />
            </section>

            <section class="surface" aria-label="证据来源覆盖">
              <h2>来源覆盖</h2>
              <p class="section-caption">区分已采数据、空窗口、无权限与仅跳转入口；跳转自动携带当前故障时间上下文。</p>

              <div v-if="timeline?.sources?.length" class="source-stack">
                <article
                  v-for="source in timeline.sources"
                  :key="`${source.bindingId}/${source.source}`"
                  class="source-card"
                  :data-status="source.status"
                >
                  <div class="source-card-top">
                    <div>
                      <h3>{{ sourceLabel(source.source) }}</h3>
                      <span class="source-target">{{ bindingName(source.bindingId) }}</span>
                    </div>
                    <el-tag
                      size="small"
                      :type="source.status === 'available' ? 'success' : source.status === 'empty' ? 'info' : 'warning'"
                    >
                      {{ evidenceStatusLabels[source.status] || source.status }}
                    </el-tag>
                  </div>
                  <p v-if="source.warningCode" class="source-warn">{{ warningLabels[source.warningCode] || source.warningCode }}</p>
                  <p v-if="source.truncated" class="error-text">部分证据未返回，请缩小时间范围。</p>
                  <div class="source-card-foot">
                    <small>采集于 {{ evidenceTime(source.collectedAt) }}</small>
                    <el-button v-if="sourceLocation(source.link)" link type="primary" @click="openSource(source.link)">
                      打开来源入口
                    </el-button>
                  </div>
                </article>
              </div>
              <el-empty v-else description="暂无可展示的证据来源" />
            </section>
          </div>
        </div>

        <!-- 视图 2：资源分层与下钻 -->
        <section v-else-if="activeView === 'topology'" class="surface" aria-label="应用资源分层拓扑">
          <div class="section-heading">
            <div>
              <h2>应用资源分层构成与观测入口</h2>
              <p class="section-caption">按流量入口、工作负载、存储配置与底层主机/数据库分层展示，点击观测入口自动透传锁定时间窗口。</p>
            </div>
          </div>

          <div v-if="timeline?.bindings?.length" class="layer-groups">
            <div v-for="group in layeredBindings" :key="group.layer" class="layer-section">
              <h3 class="layer-heading">{{ group.label }} ({{ group.items.length }})</h3>
              <div class="layer-card-grid">
                <article v-for="b in group.items" :key="b.bindingId" class="topo-card" :data-status="b.status">
                  <div class="topo-card-head">
                    <strong>{{ b.status === 'ready' ? b.displayName || b.resourceRef?.name : '受限或失效绑定' }}</strong>
                    <span class="binding-status-text" :data-status="b.status">{{ bindingStatusLabels[b.status] || b.status }}</span>
                  </div>
                  <p v-if="b.status === 'ready' && b.resourceRef" class="binding-sub">
                    {{ b.resourceRef.kind }} · 集群 #{{ b.resourceRef.clusterId }} / {{ b.resourceRef.namespace || '集群级' }}
                  </p>
                  <p v-if="b.status === 'ready' && b.externalRef" class="binding-sub">
                    {{ assetLabels[b.externalRef.kind] }} #{{ b.externalRef.id }}
                  </p>
                  <ul v-if="bindingEvidenceSummary(b.bindingId).length" class="topo-obs-list">
                    <li v-for="ev in bindingEvidenceSummary(b.bindingId)" :key="ev.id" :data-sev="ev.severity">
                      {{ ev.title }}
                    </li>
                  </ul>
                  <div v-if="bindingQuickSources(b.bindingId).length" class="quick-jump-row">
                    <button
                      v-for="src in bindingQuickSources(b.bindingId)"
                      :key="src.source"
                      type="button"
                      class="jump-pill"
                      @click="openSource(src.link)"
                    >
                      {{ sourceLabel(src.source) }}
                    </button>
                  </div>
                </article>
              </div>
            </div>
          </div>
          <el-empty v-else description="尚未绑定任何资源，请切换到排障总览点击“添加绑定”" />
        </section>

        <!-- 视图 3：复盘记录与简报导出 -->
        <section v-else class="surface" aria-label="故障复盘与简报导出">
          <div class="section-heading">
            <div>
              <h2>故障取证简报与结构化复盘</h2>
              <p class="section-caption">自动汇总当前锁定窗口的绑定核实结果、告警证据与人工事实/判断/措施/验证记录，可一键复制贴入工单或群聊。</p>
            </div>
            <el-button type="primary" :disabled="!timeline" @click="copyMarkdownBrief">复制 Markdown 简报</el-button>
          </div>

          <div class="quadrant-grid">
            <div v-for="(label, cat) in noteCategoryLabels" :key="cat" class="quadrant-card">
              <h3>{{ label }} ({{ notesByCategory(cat).length }})</h3>
              <ul v-if="notesByCategory(cat).length" class="quadrant-notes">
                <li v-for="n in notesByCategory(cat)" :key="n.id">
                  <p>{{ n.text }}</p>
                  <small>{{ evidenceTime(n.createdAt) }}<template v-if="n.authorName"> · {{ n.authorName }}</template></small>
                </li>
              </ul>
              <p v-else class="muted-inline">暂无{{ label }}记录</p>
            </div>
          </div>

          <div v-if="markdownBrief" class="markdown-preview-box">
            <div class="markdown-preview-head">
              <span>Markdown 简报预览</span>
            </div>
            <pre class="markdown-pre">{{ markdownBrief }}</pre>
          </div>
        </section>
      </div>

      <!-- 未选择或无应用时的引导空状态 -->
      <section v-else class="surface empty-detail">
        <div class="empty-hero">
          <h2>建立业务应用与故障取证现场</h2>
          <p>
            将同一业务的 Kubernetes 工作负载、Service/Ingress 与底层主机、数据库显式绑定到一起。发生故障时锁定时间窗口，一次采集穿透查看副本异常、受控 Pod 事件及日志/链路入口。
          </p>
          <div class="empty-cta-row">
            <el-button type="primary" @click="quickCreateVisible = true">从 K8s 工作负载快速导入</el-button>
            <el-button @click="openEditor()">手动创建团队共享应用</el-button>
          </div>
        </div>
      </section>
    </div>

    <!-- 新建 / 编辑应用弹窗 -->
    <el-dialog
      v-model="editorVisible"
      :title="editingId ? '编辑应用' : '新建应用'"
      width="min(620px, 94vw)"
      :close-on-click-modal="false"
    >
      <form class="stacked-form" @submit.prevent="saveApplication">
        <div class="form-two-col">
          <label>
            <span>应用名称</span>
            <el-input v-model="appDraft.name" maxlength="120" placeholder="如 order-service / 指挥调度中心" aria-label="应用名称" />
          </label>
          <label>
            <span>可见范围</span>
            <select v-model="appDraft.visibility" aria-label="可见范围" class="native-select">
              <option value="shared">团队共享（成员可见，资源权限按查看者实时核验）</option>
              <option value="private">仅自己可见</option>
            </select>
          </label>
        </div>
        <div class="form-two-col">
          <label>
            <span>负责人</span>
            <el-input v-model="appDraft.owner" maxlength="120" placeholder="负责团队或个人" aria-label="应用负责人" />
          </label>
          <label>
            <span>环境</span>
            <el-input v-model="appDraft.environment" maxlength="120" placeholder="如 prod / staging / test / dev" aria-label="应用环境" />
          </label>
        </div>
        <label>
          <span>业务系统</span>
          <el-input v-model="appDraft.businessSystem" maxlength="120" placeholder="所属业务线或子系统" aria-label="业务系统" />
        </label>
        <label>
          <span>说明</span>
          <el-input v-model="appDraft.description" type="textarea" :rows="3" maxlength="1000" aria-label="应用说明" />
        </label>
        <el-alert v-if="editorError" :title="editorError" type="error" :closable="false" />
        <div class="actions">
          <el-button @click="editorVisible = false">取消</el-button>
          <el-button native-type="submit" type="primary" :disabled="!appDraft.name.trim()" :loading="saving">
            保存应用
          </el-button>
        </div>
      </form>
    </el-dialog>

    <!-- 可视化核实并绑定资源弹窗 -->
    <ApplicationBindingDialog
      v-model="bindingVisible"
      :application-id="selectedId"
      :prefill="prefill"
      @bound="handleBoundRefresh"
    />

    <!-- 从现有工作负载一键创建应用弹窗 -->
    <QuickCreateFromWorkloadDialog
      v-model="quickCreateVisible"
      @created="handleQuickCreated"
    />
  </main>
</template>

<script setup lang="ts">
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import KubernetesViewBar from './components/KubernetesViewBar.vue'
import ApplicationBindingDialog from './application-workbench/ApplicationBindingDialog.vue'
import QuickCreateFromWorkloadDialog from './application-workbench/QuickCreateFromWorkloadDialog.vue'
import AIOpsTriggerButton from '@/components/aiops/AIOpsTriggerButton.vue'
import { Grid } from '@element-plus/icons-vue'
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  createApplication,
  createApplicationNote,
  deleteApplication,
  deleteApplicationBinding,
  deleteApplicationNote,
  getApplicationTimeline,
  listApplicationNotes,
  listApplications,
  updateApplication,
  type Application,
  type ApplicationBinding,
  type ApplicationInput,
  type ApplicationNote,
  type ApplicationTimeline,
  type EvidenceLink,
  type EvidenceSource,
  type ExternalAssetRef,
  type NoteCategory,
} from '@/api/applications'
import {
  bindingLayerLabels,
  bindingStatusLabels,
  buildIncidentMarkdownReport,
  classifyBindingLayer,
  evidenceSourceLabels,
  evidenceStatusLabels,
  evidenceTime,
  noteCategoryLabels,
  readEvidenceContext,
  resourceBindingFromQuery,
  safeEvidenceLink,
  timeBasisLabel,
  validEvidenceWindow,
  visibilityLabels,
  visibleBinding,
  warningLabels,
  type BindingArchitectureLayer,
} from './applicationModel'
import { requestError } from './resourceExplorerModel'

const route = useRoute()
const router = useRouter()

const applications = ref<Application[]>([])
const selectedId = ref('')
const listLoading = ref(false)
const listError = ref('')
const listTruncated = ref(false)
const appKeyword = ref('')
const scopeFilter = ref<'all' | 'shared' | 'private'>('all')
const envFilter = ref('')
const activeView = ref<'overview' | 'topology' | 'report'>('overview')

const pagePreferences = useKubernetesPreferences({
  page: 'applications',
  fields: { selectedId: preferenceField(selectedId, { query: 'applicationId', session: true }) },
  onReset: () => {
    appKeyword.value = ''
    scopeFilter.value = 'all'
    envFilter.value = ''
    activeView.value = 'overview'
    onlyAbnormalEvidence.value = false
    selectedBindingFilter.value = ''
    void loadApplications()
  },
})

const selected = computed(() => applications.value.find(app => app.id === selectedId.value))
const prefill = computed(() => resourceBindingFromQuery(route.query))
const invalidPrefill = computed(() => Boolean(route.query.bindClusterId) && !prefill.value)

const scopeTabs = computed(() => [
  { key: 'all' as const, label: '全部', count: applications.value.length },
  { key: 'shared' as const, label: '团队共享', count: applications.value.filter(a => a.visibility === 'shared').length },
  { key: 'private' as const, label: '仅自己', count: applications.value.filter(a => a.visibility !== 'shared').length },
])

const environmentOptions = computed(() => {
  const set = new Set<string>()
  for (const app of applications.value) {
    if (app.environment?.trim()) set.add(app.environment.trim())
  }
  return Array.from(set)
})

const filteredApplications = computed(() => {
  const kw = appKeyword.value.trim().toLowerCase()
  return applications.value.filter(app => {
    const vis = app.visibility === 'shared' ? 'shared' : 'private'
    if (scopeFilter.value !== 'all' && vis !== scopeFilter.value) return false
    if (envFilter.value && (app.environment || '').trim() !== envFilter.value) return false
    if (!kw) return true
    return [app.name, app.owner, app.businessSystem, app.environment, app.description]
      .some(v => (v || '').toLowerCase().includes(kw))
  })
})

const timeline = ref<ApplicationTimeline | null>(null)
const timelineLoading = ref(false)
const timelineError = ref('')
const onlyAbnormalEvidence = ref(false)
const selectedBindingFilter = ref('')

let selectionEpoch = 0
let timelineEpoch = 0
let listEpoch = 0

const localTime = (value: string) => {
  const date = new Date(value)
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 19)
}

const initialWindow = readEvidenceContext(route.query)?.window || {
  from: new Date(Date.now() - 3600000).toISOString(),
  to: new Date().toISOString(),
}
const fromInput = ref(localTime(initialWindow.from))
const toInput = ref(localTime(initialWindow.to))
const fixedWindow = computed(() => {
  const iso = (value: string) => (Number.isFinite(Date.parse(value)) ? new Date(value).toISOString() : '')
  return { from: iso(fromInput.value), to: iso(toInput.value) }
})
const windowValid = computed(() => validEvidenceWindow(fixedWindow.value))
const windowDirty = computed(
  () =>
    timeline.value &&
    (Date.parse(timeline.value.window.from) !== Date.parse(fixedWindow.value.from) ||
      Date.parse(timeline.value.window.to) !== Date.parse(fixedWindow.value.to)),
)

const editorVisible = ref(false)
const editingId = ref('')
const editorError = ref('')
const saving = ref(false)
const deleting = ref(false)
const emptyApp = (): ApplicationInput => ({
  name: '',
  description: '',
  owner: '',
  environment: '',
  businessSystem: '',
  visibility: 'shared',
})
const appDraft = reactive<ApplicationInput>(emptyApp())

const bindingVisible = ref(false)
const quickCreateVisible = ref(false)
const mutationLoading = ref(false)
const assetLabels: Record<ExternalAssetRef['kind'], string> = { host: '主机', database: '数据库' }

const noteCategory = ref<NoteCategory>('fact')
const noteText = ref('')
const noteError = ref('')
const noteLoading = ref(false)
const noteScope = ref<'window' | 'all'>('window')
const allNotes = ref<ApplicationNote[]>([])
const allNotesLoaded = ref(false)

const displayedNotes = computed(() =>
  noteScope.value === 'all' && allNotesLoaded.value ? allNotes.value : timeline.value?.notes || [],
)

const isAbnormalItem = (item: { severity?: string; status?: string }) =>
  item.severity === 'warning' || item.severity === 'error' || item.status === 'failed'

const abnormalEvidenceTotal = computed(() => (timeline.value?.items || []).filter(isAbnormalItem).length)

const filteredEvidenceItems = computed(() => {
  const list = timeline.value?.items || []
  return list.filter(item => {
    if (onlyAbnormalEvidence.value && !isAbnormalItem(item)) return false
    if (selectedBindingFilter.value && item.bindingId !== selectedBindingFilter.value) return false
    return true
  })
})

const readyBindingCount = computed(() => (timeline.value?.bindings || []).filter(b => b.status === 'ready').length)
const abnormalBindingCount = computed(() => (timeline.value?.bindings || []).filter(b => b.status !== 'ready').length)
const warningObservationCount = computed(
  () => (timeline.value?.items || []).filter(i => i.source === 'kubernetes.observations' && isAbnormalItem(i)).length,
)
const warningEventCount = computed(() => (timeline.value?.items || []).filter(isAbnormalItem).length)
const availableSourceCount = computed(() => (timeline.value?.sources || []).filter(s => s.status === 'available').length)
const linkedSourceCount = computed(() => (timeline.value?.sources || []).filter(s => s.status === 'linked').length)
const restrictedSourceCount = computed(
  () => (timeline.value?.sources || []).filter(s => s.status === 'forbidden' || s.status === 'unavailable').length,
)

const layeredBindings = computed(() => {
  const order: BindingArchitectureLayer[] = ['network', 'workload', 'storage', 'infra']
  const buckets = new Map<BindingArchitectureLayer, ApplicationBinding[]>()
  for (const b of timeline.value?.bindings || []) {
    const layer = classifyBindingLayer(b)
    if (!buckets.has(layer)) buckets.set(layer, [])
    buckets.get(layer)!.push(b)
  }
  return order
    .filter(layer => (buckets.get(layer)?.length || 0) > 0)
    .map(layer => ({ layer, label: bindingLayerLabels[layer], items: buckets.get(layer)! }))
})

const markdownBrief = computed(() => {
  if (!selected.value || !timeline.value) return ''
  return buildIncidentMarkdownReport(selected.value, timeline.value, displayedNotes.value)
})

const sourceLabel = (source: string) => evidenceSourceLabels[source] || source

function shortSourceActionLabel(source: string): string {
  const map: Record<string, string> = {
    'kubernetes.logs': '查日志',
    'kubernetes.tracing': '查链路',
    'kubernetes.diagnosis': 'Arthas 诊断',
    'kubernetes.resource-details': '资源速览',
    'host-details': '主机详情',
    'host-metrics': '主机性能',
    'database-details': '数据库详情',
    'database-metrics': '数据库性能',
  }
  return map[source] || sourceLabel(source)
}

const bindingName = (id: string) => {
  const binding = timeline.value?.bindings.find(item => item.bindingId === id)
  return binding?.status === 'ready' ? binding.displayName || binding.resourceRef?.name || '已授权资源' : `绑定 ${id}`
}

const sourceLocation = (link?: EvidenceLink) =>
  timeline.value ? safeEvidenceLink(link, timeline.value, selectedId.value) : null

function bindingQuickSources(bindingId: string): EvidenceSource[] {
  if (!timeline.value) return []
  return (timeline.value.sources || []).filter(
    s => s.bindingId === bindingId && s.status === 'linked' && Boolean(sourceLocation(s.link)),
  )
}

function bindingEvidenceSummary(bindingId: string) {
  return (timeline.value?.items || []).filter(i => i.bindingId === bindingId).slice(0, 4)
}

function notesByCategory(cat: NoteCategory) {
  return displayedNotes.value.filter(n => n.category === cat)
}

function openSource(link?: EvidenceLink) {
  const location = sourceLocation(link)
  if (location) void router.push(location)
}

async function loadApplications() {
  const epoch = ++listEpoch
  listLoading.value = true
  listError.value = ''
  try {
    const result = await listApplications()
    if (epoch !== listEpoch) return
    applications.value = result.items || []
    listTruncated.value = result.truncated
    const wanted = typeof route.query.applicationId === 'string' ? route.query.applicationId : selectedId.value
    const app = applications.value.find(value => value.id === wanted) || (!wanted ? applications.value[0] : undefined)
    if (app) {
      if (app.id !== selectedId.value || !timeline.value) await selectApplication(app)
    } else {
      if (wanted) pagePreferences.notice.value = '上次查看的应用已不存在或当前账号无权访问，请重新选择。'
      clearSelection()
    }
  } catch (error) {
    if (epoch === listEpoch) {
      listError.value = requestError(error)
      applications.value = []
      clearSelection()
    }
  } finally {
    if (epoch === listEpoch) listLoading.value = false
  }
}

function clearSelection() {
  selectionEpoch++
  timelineEpoch++
  selectedId.value = ''
  timeline.value = null
  timelineLoading.value = false
  bindingVisible.value = false
  noteText.value = ''
  noteError.value = ''
  noteScope.value = 'window'
  allNotes.value = []
  allNotesLoaded.value = false
  selectedBindingFilter.value = ''
  timelineError.value = ''
}

async function selectApplication(app: Application) {
  clearSelection()
  selectedId.value = app.id
  await router.replace({ path: '/kubernetes/applications', query: { ...route.query, applicationId: app.id } })
  await loadTimeline()
}

async function loadTimeline(writeQuery = false) {
  if (!selectedId.value || !windowValid.value) return
  const epoch = ++timelineEpoch
  const id = selectedId.value
  const window = { ...fixedWindow.value }
  timelineLoading.value = true
  timeline.value = null
  timelineError.value = ''
  try {
    const result = await getApplicationTimeline(id, window)
    if (epoch !== timelineEpoch || id !== selectedId.value) return
    timeline.value = {
      ...result,
      bindings: (result.bindings || []).map(visibleBinding),
      sources: result.sources || [],
      items: result.items || [],
      notes: result.notes || [],
    }
    const appItem = applications.value.find(a => a.id === id)
    if (appItem) appItem.bindingCount = timeline.value.bindings.length
    if (writeQuery) {
      await router.replace({
        path: '/kubernetes/applications',
        query: {
          ...route.query,
          applicationId: id,
          evidenceApplicationId: id,
          contextId: result.contextId,
          evidenceFrom: result.window.from,
          evidenceTo: result.window.to,
        },
      })
    }
  } catch (error) {
    if (epoch === timelineEpoch) timelineError.value = requestError(error)
  } finally {
    if (epoch === timelineEpoch) timelineLoading.value = false
  }
}

function applyQuickMinutes(minutes: number) {
  const now = new Date()
  fromInput.value = localTime(new Date(now.getTime() - minutes * 60_000).toISOString())
  toInput.value = localTime(now.toISOString())
  void loadTimeline(true)
}

function resetWindow() {
  const now = new Date()
  fromInput.value = localTime(new Date(now.getTime() - 3600000).toISOString())
  toInput.value = localTime(now.toISOString())
}

function openEditor(app?: Application) {
  editingId.value = app?.id || ''
  Object.assign(
    appDraft,
    app
      ? {
          name: app.name,
          description: app.description,
          owner: app.owner,
          environment: app.environment,
          businessSystem: app.businessSystem,
          visibility: app.visibility === 'shared' ? 'shared' : 'private',
        }
      : emptyApp(),
  )
  editorError.value = ''
  editorVisible.value = true
}

async function saveApplication() {
  if (saving.value || !appDraft.name.trim()) return
  saving.value = true
  editorError.value = ''
  const epoch = selectionEpoch
  const data: ApplicationInput = {
    name: appDraft.name.trim(),
    description: appDraft.description,
    owner: appDraft.owner,
    environment: appDraft.environment,
    businessSystem: appDraft.businessSystem,
    visibility: appDraft.visibility || 'shared',
  }
  try {
    const app = editingId.value ? await updateApplication(editingId.value, data) : await createApplication(data)
    if (epoch !== selectionEpoch) return
    const index = applications.value.findIndex(item => item.id === app.id)
    if (index < 0) applications.value.unshift(app)
    else applications.value[index] = app
    editorVisible.value = false
    await selectApplication(app)
  } catch (error) {
    if (epoch === selectionEpoch) editorError.value = requestError(error)
  } finally {
    saving.value = false
  }
}

async function handleQuickCreated(app: Application) {
  const idx = applications.value.findIndex(item => item.id === app.id)
  if (idx < 0) applications.value.unshift(app)
  else applications.value[idx] = app
  await selectApplication(app)
}

async function removeApplication() {
  const app = selected.value
  if (!app) return
  const epoch = selectionEpoch
  try {
    await ElMessageBox.confirm(
      '删除此应用及绑定和人工记录。底层 Kubernetes 资源与外部资产不会被删除。',
      '删除应用',
      { confirmButtonText: '删除应用', cancelButtonText: '取消', type: 'warning' },
    )
  } catch {
    return
  }
  deleting.value = true
  try {
    await deleteApplication(app.id)
    if (epoch !== selectionEpoch) return
    if (selectedId.value === app.id) {
      clearSelection()
      await router.replace({ path: '/kubernetes/applications' })
    }
    await loadApplications()
  } catch (error) {
    if (epoch === selectionEpoch) ElMessage.error(requestError(error))
  } finally {
    deleting.value = false
  }
}

function openBinding() {
  bindingVisible.value = true
}

async function handleBoundRefresh() {
  await loadTimeline()
}

async function removeBinding(binding: ApplicationBinding) {
  const id = selectedId.value
  const epoch = selectionEpoch
  try {
    await ElMessageBox.confirm('仅删除应用与资源的关联，不删除底层资源。', '解除资源绑定', {
      confirmButtonText: '确认解绑',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  mutationLoading.value = true
  try {
    await deleteApplicationBinding(id, binding.bindingId)
    if (epoch === selectionEpoch) await loadTimeline()
  } catch (error) {
    ElMessage.error(requestError(error))
  } finally {
    mutationLoading.value = false
  }
}

async function loadAllHistoryNotes() {
  noteScope.value = 'all'
  if (!selectedId.value) return
  const id = selectedId.value
  const epoch = selectionEpoch
  try {
    const res = await listApplicationNotes(id)
    if (epoch === selectionEpoch && id === selectedId.value) {
      allNotes.value = res.items || []
      allNotesLoaded.value = true
    }
  } catch (error) {
    if (epoch === selectionEpoch) noteError.value = requestError(error)
  }
}

function switchToReportView() {
  activeView.value = 'report'
}

async function saveNote() {
  if (!selectedId.value || !noteText.value.trim() || noteLoading.value) return
  const epoch = selectionEpoch
  const id = selectedId.value
  noteLoading.value = true
  noteError.value = ''
  try {
    await createApplicationNote(id, noteCategory.value, noteText.value.trim())
    if (epoch === selectionEpoch) {
      noteText.value = ''
      ElMessage.success('人工记录已保存')
      await loadTimeline()
      if (noteScope.value === 'all') await loadAllHistoryNotes()
    }
  } catch (error) {
    if (epoch === selectionEpoch) noteError.value = requestError(error)
  } finally {
    noteLoading.value = false
  }
}

async function removeNote(noteId: string) {
  const id = selectedId.value
  const epoch = selectionEpoch
  try {
    await ElMessageBox.confirm('删除这条用户填写的处置记录？', '删除人工记录', {
      confirmButtonText: '删除记录',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  noteLoading.value = true
  try {
    await deleteApplicationNote(id, noteId)
    if (epoch === selectionEpoch) {
      await loadTimeline()
      if (noteScope.value === 'all') await loadAllHistoryNotes()
    }
  } catch (error) {
    if (epoch === selectionEpoch) noteError.value = requestError(error)
  } finally {
    noteLoading.value = false
  }
}

async function copyMarkdownBrief() {
  if (!markdownBrief.value) return
  try {
    await navigator.clipboard.writeText(markdownBrief.value)
    ElMessage.success('故障取证简报已复制到剪贴板')
  } catch {
    activeView.value = 'report'
    ElMessage.info('已在简报页展开全文，可直接框选复制')
  }
}

watch(
  () => [route.query.applicationId, route.query.evidenceApplicationId, route.query.evidenceFrom, route.query.evidenceTo],
  () => {
    const id = route.query.applicationId
    const context = readEvidenceContext(route.query)
    let changedWindow = false
    if (
      context &&
      context.applicationId === id &&
      (Date.parse(context.window.from) !== Date.parse(fixedWindow.value.from) ||
        Date.parse(context.window.to) !== Date.parse(fixedWindow.value.to))
    ) {
      fromInput.value = localTime(context.window.from)
      toInput.value = localTime(context.window.to)
      changedWindow = true
    }
    if (typeof id === 'string' && id !== selectedId.value) {
      const app = applications.value.find(value => value.id === id)
      if (app) void selectApplication(app)
      else clearSelection()
    } else if (changedWindow && selectedId.value) {
      void loadTimeline()
    }
  },
)

onMounted(loadApplications)
onBeforeUnmount(() => {
  selectionEpoch++
  timelineEpoch++
  listEpoch++
})
</script>

<style scoped>
.applications-workbench {
  color: var(--k8s-text-primary);
  overflow-wrap: anywhere;
}

.top-banner {
  margin-bottom: 12px;
}

.mt-sm {
  margin-top: 10px;
}

.workspace-grid {
  display: grid;
  grid-template-columns: 276px minmax(0, 1fr);
  gap: 16px;
  align-items: start;
}

.surface {
  background: #fff;
  border: 1px solid #dfe5ee;
  border-radius: 10px;
  padding: 16px 18px;
  min-width: 0;
}

h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  color: #142033;
}

h3 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  color: #1e293b;
}

.section-heading,
.actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.section-caption {
  margin: 4px 0 0;
  font-size: 12px;
  line-height: 1.5;
  color: #526075;
}

.error-text {
  margin: 4px 0 0;
  font-size: 12px;
  color: #b91c1c;
}

.dirty-text {
  margin: 4px 0 0;
  font-size: 12px;
  color: #b45309;
}

/* 左侧应用目录 */
.app-directory {
  display: grid;
  gap: 12px;
}

.dir-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.dir-filters {
  display: grid;
  gap: 8px;
}

.dir-search-input {
  box-sizing: border-box;
  width: 100%;
  height: 32px;
  padding: 4px 10px;
  border: 1px solid #cdd5e0;
  border-radius: 6px;
  font: inherit;
  font-size: 12px;
  color: #142033;
  background: #f8fafc;
}

.scope-pills {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 4px;
  padding: 3px;
  border-radius: 7px;
  background: #f1f5f9;
}

.scope-pill {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  padding: 4px 6px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: #475569;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
  white-space: nowrap;
}

.scope-pill.active {
  background: #fff;
  color: #142033;
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
}

.pill-num {
  font-size: 11px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}

.env-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.env-chip {
  padding: 2px 8px;
  border: 1px solid #d5dde8;
  border-radius: 999px;
  background: #fff;
  color: #475569;
  font: inherit;
  font-size: 11px;
  cursor: pointer;
}

.env-chip.active {
  border-color: #142033;
  background: #142033;
  color: #fff;
}

.app-cards {
  display: grid;
  gap: 8px;
  max-height: 620px;
  overflow-y: auto;
}

.application-choice {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: 5px;
  text-align: left;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
  padding: 10px 12px;
  cursor: pointer;
}

.application-choice:hover {
  border-color: #94a3b8;
  background: #f8fafc;
}

.application-choice.selected {
  border-color: #142033;
  background: #eff5fb;
}

.choice-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.choice-top strong {
  font-size: 13px;
  color: #0f172a;
}

.vis-badge {
  flex-shrink: 0;
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background: #f1f5f9;
  color: #475569;
}

.vis-badge[data-vis='shared'] {
  background: #eff6ff;
  color: #1d4ed8;
}

.choice-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 12px;
  color: #64748b;
}

.env-tag {
  padding: 1px 6px;
  border-radius: 4px;
  background: #e2e8f0;
  color: #1e293b;
  font-size: 11px;
  font-weight: 600;
}

.count-tag {
  margin-left: auto;
  font-size: 11px;
  color: #475569;
  font-variant-numeric: tabular-nums;
}

.choice-owner {
  font-size: 11px;
  color: #64748b;
}

.dir-empty {
  padding: 16px 10px;
  border: 1px dashed #cbd5e1;
  border-radius: 8px;
  background: #f8fafc;
}

.dir-empty-title {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  color: #334155;
}

.dir-empty-sub {
  margin: 4px 0 0;
  font-size: 12px;
  color: #64748b;
  line-height: 1.5;
}

/* 右侧顶部：档案与锁定窗口栏 */
.application-detail {
  display: grid;
  gap: 14px;
  min-width: 0;
}

.dossier-command-card {
  display: grid;
  gap: 12px;
}

.dossier-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.dossier-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.dossier-title-row h2 {
  font-size: 18px;
}

.dossier-meta {
  margin: 4px 0 0;
  font-size: 13px;
  color: #526075;
}

.dossier-desc {
  margin: 4px 0 0;
  font-size: 13px;
  color: #334155;
}

.window-form {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f7f9fc;
}

.window-presets {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.preset-btn {
  height: 28px;
  padding: 0 10px;
  border: 1px solid #cbd5e1;
  border-radius: 5px;
  background: #fff;
  color: #334155;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.preset-btn:hover:not(:disabled) {
  border-color: #142033;
  color: #142033;
}

.window-inputs {
  display: flex;
  align-items: flex-end;
  flex-wrap: wrap;
  gap: 10px;
}

.inline-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 12px;
  color: #475569;
}

.inline-field input,
.note-type-field select,
.native-select,
.compact-select {
  box-sizing: border-box;
  max-width: 100%;
  height: 32px;
  padding: 4px 8px;
  border: 1px solid #cbd5e1;
  border-radius: 6px;
  background: #fff;
  color: #142033;
  font: inherit;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.locked-meta {
  margin: 0;
  font-size: 12px;
  color: #526075;
  font-variant-numeric: tabular-nums;
}

.signal-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}

.signal-cell {
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.signal-cell[data-tone='warn'] {
  border-color: #fcd34d;
  background: #fffbeb;
}

.signal-label {
  font-size: 12px;
  color: #526075;
}

.signal-val {
  font-size: 16px;
  color: #0f172a;
  font-variant-numeric: tabular-nums;
}

.signal-cell[data-tone='warn'] .signal-val {
  color: #b45309;
}

.signal-hint {
  font-size: 11px;
  color: #64748b;
}

/* 双栏排障总览 */
.overview-columns {
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) minmax(290px, 1fr);
  gap: 14px;
  align-items: start;
}

.main-column,
.side-column {
  display: grid;
  gap: 14px;
  min-width: 0;
}

.timeline-filters,
.note-scope-switch {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.filter-chip {
  height: 28px;
  padding: 0 10px;
  border: 1px solid #cbd5e1;
  border-radius: 999px;
  background: #fff;
  color: #475569;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.filter-chip.active {
  border-color: #142033;
  background: #142033;
  color: #fff;
}

/* 证据时间轴 */
.evidence-list,
.binding-list,
.note-list {
  list-style: none;
  margin: 12px 0 0;
  padding: 0;
}

.evidence-item {
  padding: 12px 14px;
  margin-bottom: 10px;
  border: 1px solid #e2e8f0;
  border-left: 3px solid #64748b;
  border-radius: 8px;
  background: #fff;
}

.evidence-item:last-child {
  margin-bottom: 0;
}

.evidence-item[data-severity='warning'] {
  border-left-color: #f59e0b;
  background: #fffdf7;
}

.evidence-item[data-basis='collected_at']:not([data-severity='warning']) {
  border-left-color: #0284c7;
}

.evidence-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.evidence-title-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 13px;
}

.sev-badge {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 600;
}

.sev-badge.warn {
  background: #fef3c7;
  color: #b45309;
}

.sev-badge.snapshot {
  background: #e0f2fe;
  color: #0369a1;
}

.evidence-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.target-chip {
  padding: 1px 7px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #334155;
  font-size: 11px;
}

.evidence-status-line {
  margin: 6px 0;
  font-size: 12px;
  color: #475569;
}

.evidence-times {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 8px;
  margin: 8px 0;
  padding: 8px 10px;
  border-radius: 6px;
  background: #f8fafc;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.evidence-times dt {
  color: #64748b;
  font-size: 11px;
}

.evidence-times dd {
  margin: 2px 0 0;
  color: #1e293b;
}

.evidence-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
  margin-top: 6px;
}

.muted-inline,
small {
  font-size: 12px;
  color: #64748b;
}

/* 人工处置记录 */
.note-form {
  display: flex;
  align-items: flex-end;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 12px;
}

.note-type-field {
  display: flex;
  flex-direction: column;
  gap: 5px;
  font-size: 12px;
  color: #334155;
}

.note-text {
  flex: 1;
  min-width: 220px;
  display: flex;
  flex-direction: column;
  gap: 5px;
  font-size: 12px;
  color: #334155;
}

.note-list li {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 0;
  border-bottom: 1px solid #eef2f6;
}

.note-list li:last-child {
  border-bottom: 0;
}

.note-meta-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.note-author {
  font-size: 12px;
  font-weight: 600;
  color: #334155;
}

.note-content {
  margin: 6px 0 0;
  font-size: 13px;
  line-height: 1.55;
  white-space: pre-wrap;
  color: #1e293b;
}

/* 右侧资源绑定与来源覆盖 */
.binding-card {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  margin-bottom: 8px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}

.binding-card:last-child {
  margin-bottom: 0;
}

.binding-card[data-status='forbidden'],
.binding-card[data-status='stale'],
.binding-card[data-status='missing'] {
  border-color: #fecaca;
  background: #fef2f2;
}

.binding-main {
  min-width: 0;
  display: grid;
  gap: 4px;
}

.binding-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 13px;
}

.layer-chip {
  padding: 1px 6px;
  border-radius: 4px;
  background: #e2e8f0;
  color: #334155;
  font-size: 11px;
}

.binding-status-text {
  margin: 0;
  font-size: 12px;
  font-weight: 600;
  color: #047857;
}

.binding-status-text:not([data-status='ready']) {
  color: #b91c1c;
}

.binding-sub {
  margin: 0;
  font-size: 12px;
  color: #526075;
  font-variant-numeric: tabular-nums;
}

.verify-stamp {
  display: block;
  font-size: 11px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}

.quick-jump-row {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 2px;
}

.jump-pill {
  padding: 2px 8px;
  border: 1px solid #bfdbfe;
  border-radius: 4px;
  background: #eff6ff;
  color: #1d4ed8;
  font: inherit;
  font-size: 11px;
  font-weight: 500;
  cursor: pointer;
}

.jump-pill:hover {
  background: #dbeafe;
}

.source-stack {
  display: grid;
  gap: 8px;
  margin-top: 12px;
}

.source-card {
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
  min-width: 0;
}

.source-card :deep(.el-tag) {
  white-space: normal;
  height: auto;
  line-height: 1.4;
}

.source-card-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}

.source-target {
  font-size: 12px;
  color: #64748b;
}

.source-warn {
  margin: 6px 0 0;
  font-size: 12px;
  color: #526075;
  line-height: 1.45;
}

.source-card-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
  margin-top: 6px;
}

/* 视图 2：分层拓扑 */
.layer-groups {
  display: grid;
  gap: 16px;
  margin-top: 14px;
}

.layer-heading {
  margin-bottom: 8px;
  padding-bottom: 6px;
  border-bottom: 1px solid #e2e8f0;
}

.layer-card-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(280px, 100%), 1fr));
  gap: 12px;
}

.topo-card {
  padding: 12px 14px;
  border: 1px solid #dfe5ee;
  border-radius: 8px;
  background: #f8fafc;
  display: grid;
  gap: 8px;
}

.topo-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.topo-obs-list {
  margin: 0;
  padding-left: 16px;
  font-size: 12px;
  color: #334155;
  display: grid;
  gap: 4px;
}

.topo-obs-list li[data-sev='warning'] {
  color: #b45309;
  font-weight: 500;
}

/* 视图 3：复盘四象限与 Markdown 预览 */
.quadrant-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  margin-top: 14px;
}

.quadrant-card {
  padding: 12px 14px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}

.quadrant-notes {
  list-style: none;
  margin: 8px 0 0;
  padding: 0;
  display: grid;
  gap: 8px;
}

.quadrant-notes p {
  margin: 0 0 2px;
  font-size: 13px;
  white-space: pre-wrap;
}

.markdown-preview-box {
  margin-top: 14px;
  border: 1px solid #cbd5e1;
  border-radius: 8px;
  overflow: hidden;
}

.markdown-preview-head {
  padding: 8px 12px;
  background: #f1f5f9;
  border-bottom: 1px solid #cbd5e1;
  font-size: 12px;
  font-weight: 600;
  color: #334155;
}

.markdown-pre {
  margin: 0;
  padding: 12px 14px;
  background: #0f172a;
  color: #e2e8f0;
  font-size: 12px;
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-x: auto;
}

/* 空状态引导 */
.empty-detail {
  padding: 36px 24px;
}

.empty-hero {
  max-width: 560px;
  display: grid;
  gap: 12px;
}

.empty-hero p {
  margin: 0;
  font-size: 13px;
  line-height: 1.65;
  color: #526075;
}

.empty-cta-row {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 4px;
}

/* 弹窗表单 */
.stacked-form {
  display: grid;
  gap: 14px;
}

.stacked-form label {
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 13px;
  min-width: 0;
}

.form-two-col {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

@media (max-width: 1120px) {
  .overview-columns {
    grid-template-columns: minmax(0, 1fr);
  }
  .signal-strip {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 900px) {
  .workspace-grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .app-cards {
    max-height: 280px;
  }
  .evidence-times {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 640px) {
  .surface {
    padding: 14px;
  }
  .signal-strip,
  .quadrant-grid,
  .form-two-col,
  .evidence-times {
    grid-template-columns: minmax(0, 1fr);
  }
  .window-form,
  .window-inputs,
  .note-form {
    flex-direction: column;
    align-items: stretch;
  }
  .note-text {
    min-width: 0;
  }
  .binding-card {
    flex-direction: column;
  }
}
</style>
