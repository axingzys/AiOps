<template>
  <el-drawer
    :model-value="modelValue"
    :title="rule ? '编辑主机告警规则' : '新增主机告警规则'"
    size="min(1120px, 100vw)"
    class="host-alert-editor-drawer"
    :close-on-click-modal="false"
    :before-close="requestClose"
    destroy-on-close
    @update:model-value="emit('update:modelValue', $event)"
  >
    <template #header>
      <div class="editor-heading">
        <span class="eyebrow">主机告警 / 规则配置</span>
        <h2>{{ rule ? '编辑主机告警规则' : '新增主机告警规则' }}</h2>
        <p>选择监控场景，设置触发条件，并检查当前主机数据。</p>
      </div>
    </template>

    <div class="editor-layout" data-testid="host-alert-editor">
      <el-form
        ref="formRef"
        :model="form"
        :rules="rules"
        :disabled="submitting"
        :validate-on-rule-change="false"
        label-position="top"
        class="rule-form"
        scroll-to-error
        :scroll-into-view-options="{ block: 'center', behavior: 'smooth' }"
        @submit.prevent="handleSubmit"
      >
        <section class="editor-section" aria-labelledby="rule-scene-title">
          <div class="section-heading"><span class="section-number">01</span><div><h3 id="rule-scene-title">告警场景</h3><p>从常用场景开始，也可以搜索全部指标。</p></div></div>
          <div v-if="commonTemplates.length" class="scenario-grid" aria-label="常用规则模板">
            <button
              v-for="item in commonTemplates" :key="item.key" type="button"
              class="scenario-card" :class="{ selected: selectedTemplateKey === item.key }"
              :aria-pressed="selectedTemplateKey === item.key" :disabled="submitting"
              @click="applyTemplate(item.key)"
            >
              <el-icon><component :is="scenarioIcon(item.metric)" /></el-icon>
              <span>{{ getMetricText(item.metric) }}</span>
              <small>{{ item.name }}</small>
            </button>
          </div>
          <div v-if="templatesError" class="inline-notice" role="status">模板暂时无法加载，可直接选择指标配置。<el-button link type="primary" @click="emit('retry-templates')">重新加载模板</el-button></div>
          <el-form-item label="规则模板">
            <el-select :model-value="selectedTemplateKey" filterable clearable placeholder="搜索更多模板（可选）" class="full-width" aria-label="规则模板" @update:model-value="applyTemplate">
              <el-option-group v-for="group in templateGroups" :key="group.label" :label="group.label">
                <el-option v-for="item in group.options" :key="item.key" :label="item.name" :value="item.key" />
              </el-option-group>
            </el-select>
            <p v-if="selectedTemplate" class="field-hint">{{ describeTemplate(selectedTemplate) }}</p>
          </el-form-item>
          <div v-if="templateNotice" class="inline-notice" role="status"><span>{{ templateNotice }}</span><el-button link type="primary" @click="undoConfiguration">撤销</el-button></div>
          <div class="field-grid">
            <el-form-item label="告警指标" prop="metric">
              <el-select :model-value="form.metric" filterable class="full-width" aria-label="告警指标" @update:model-value="applyMetric">
                <el-option-group v-for="group in metricGroups" :key="group.label" :label="group.label">
                  <el-option v-for="item in group.options" :key="item.value" :label="item.label" :value="item.value" />
                </el-option-group>
              </el-select>
            </el-form-item>
            <el-form-item label="严重级别" prop="severity">
              <el-radio-group v-model="form.severity" aria-label="严重级别"><el-radio-button value="warning">告警</el-radio-button><el-radio-button value="critical">严重</el-radio-button></el-radio-group>
            </el-form-item>
          </div>
          <el-form-item label="规则名称" prop="name"><el-input v-model="form.name" maxlength="100" show-word-limit placeholder="例如：生产主机 CPU 使用率告警" /></el-form-item>
        </section>

        <section class="editor-section" aria-labelledby="rule-target-title">
          <div class="section-heading"><span class="section-number">02</span><div><h3 id="rule-target-title">监控对象</h3><p>确认规则覆盖的主机，以及数据的来源。</p></div></div>
          <el-form-item label="作用主机" prop="hostIds">
            <div class="stacked-field">
              <el-radio-group v-model="hostScope" aria-label="作用主机"><el-radio value="all">全部 Agent 主机</el-radio><el-radio value="selected">指定主机</el-radio></el-radio-group>
              <p v-if="hostScope === 'all'" class="field-hint">当前覆盖 {{ hosts.length }} 台 Agent 纳管主机，后续新增的 Agent 主机也会自动纳入。</p>
              <template v-else>
                <el-select v-model="form.hostIds" multiple filterable clearable collapse-tags collapse-tags-tooltip :max-collapse-tags="2" :loading="optionsLoading" placeholder="按主机名或 IP 搜索，可多选" class="full-width" aria-label="指定主机列表">
                  <el-option v-for="host in hosts" :key="host.id" :value="host.id" :label="hostOptionLabel(host)">
                    <span>{{ host.name }}</span><span class="option-meta">{{ host.primaryPrivateIp || host.ip }} · {{ host.osType === 'windows' ? 'Windows' : 'Linux' }}</span>
                  </el-option>
                </el-select>
                <p class="field-hint">已选择 {{ form.hostIds.length }} 台主机</p>
              </template>
            </div>
          </el-form-item>
          <el-form-item label="数据源" prop="datasource">
            <el-select :model-value="form.datasource" class="full-width" aria-label="数据源" @update:model-value="changeDatasource">
              <el-option v-if="!metric.datasources.includes(form.datasource)" :label="`${getDatasourceText(form.datasource)}（不支持，请重新选择）`" :value="form.datasource" disabled />
              <el-option v-for="source in metric.datasources" :key="source" :label="getDatasourceText(source)" :value="source" />
            </el-select>
            <p class="field-hint">{{ datasourceHint }}</p>
          </el-form-item>
          <el-form-item v-if="showDimension" :label="metric.dimensionLabel" prop="dimensionValue">
            <el-input v-model="form.dimensionValue" clearable :placeholder="metric.dimensionPlaceholder" />
            <p class="field-hint">留空时，每台主机取当前最严重的一个{{ metric.dimensionLabel }}进行判断。</p>
          </el-form-item>

          <div v-if="isWatch" class="nested-panel">
            <div class="panel-caption">{{ isHttpWatch ? '请求配置' : metric.watchType === 'port' ? '监听配置' : '进程匹配' }}</div>
            <template v-if="metric.watchType === 'process'">
              <el-form-item label="进程名匹配" prop="watchConfig.nameRegex"><el-input v-model="form.watchConfig.nameRegex" placeholder="进程名正则，例如 nginx" /></el-form-item>
              <el-form-item label="命令行匹配"><el-input v-model="form.watchConfig.cmdlineRegex" placeholder="命令行正则，可选，用于区分同名进程" /></el-form-item>
              <el-form-item label="最小进程数量" prop="watchConfig.minCount"><el-input-number v-model="form.watchConfig.minCount" :min="1" :max="100" :precision="0" aria-label="最小进程数量" /><p class="field-hint">用于 Agent 检查进程数量；告警判断仍使用下方触发条件。</p></el-form-item>
            </template>
            <template v-else-if="metric.watchType === 'port'">
              <div class="field-grid">
                <el-form-item label="TCP 端口" prop="watchConfig.port"><el-input-number :model-value="form.watchConfig.port" :min="1" :max="65535" :precision="0" aria-label="TCP 端口" @update:model-value="changePort" /></el-form-item>
                <el-form-item label="最少监听数量" prop="watchConfig.minCount"><el-input-number v-model="form.watchConfig.minCount" :min="1" :max="100" :precision="0" aria-label="最少监听数量" /></el-form-item>
              </div>
              <el-form-item label="监听地址"><el-input v-model="form.watchConfig.address" clearable placeholder="留空表示任意地址" /></el-form-item>
            </template>
            <template v-else-if="isHttpWatch">
              <div class="field-grid">
                <el-form-item label="协议"><el-select v-model="form.watchConfig.scheme" aria-label="请求协议"><el-option label="HTTP" value="http" /><el-option label="HTTPS" value="https" /></el-select></el-form-item>
                <el-form-item label="端口" prop="watchConfig.port"><el-input-number v-model="form.watchConfig.port" :min="1" :max="65535" :precision="0" aria-label="请求端口" /></el-form-item>
              </div>
              <el-form-item label="请求地址" prop="watchConfig.address"><el-input v-model="form.watchConfig.address" placeholder="例如 127.0.0.1，由各主机的 Agent 发起请求" /></el-form-item>
              <div class="field-grid">
                <el-form-item label="请求路径"><el-input v-model="form.watchConfig.path" placeholder="/health 或 /metrics" /></el-form-item>
                <el-form-item label="请求方法"><el-select v-model="form.watchConfig.method" aria-label="请求方法"><el-option label="GET" value="GET" /><el-option label="HEAD" value="HEAD" /></el-select></el-form-item>
                <el-form-item label="预期状态码" prop="watchConfig.expectedStatus"><el-input-number v-model="form.watchConfig.expectedStatus" :min="100" :max="599" :precision="0" aria-label="预期状态码" /></el-form-item>
                <el-form-item label="请求超时（秒）" prop="watchConfig.timeoutSeconds"><el-input-number v-model="form.watchConfig.timeoutSeconds" :min="1" :max="10" :precision="0" aria-label="请求超时（秒）" /></el-form-item>
              </div>
              <el-form-item label="响应内容匹配"><el-input v-model="form.watchConfig.bodyRegex" placeholder="响应 Body 正则，可选" /></el-form-item>
            </template>
            <el-form-item label="检查标识" prop="watchConfig.watchId"><el-input v-model="form.watchConfig.watchId" placeholder="例如 nginx、tcp_80 或 http_health" /><p class="field-hint">同一检查使用相同标识，用于关联 Agent 上报结果。</p></el-form-item>
          </div>
        </section>

        <section class="editor-section" aria-labelledby="rule-condition-title">
          <div class="section-heading"><span class="section-number">03</span><div><h3 id="rule-condition-title">触发与恢复</h3><p>用多次检查过滤短暂波动，分别设置触发和恢复条件。</p></div></div>
          <div v-if="isPrometheus" class="field-grid">
            <el-form-item v-if="windowApplicable" label="统计窗口" prop="windowSeconds">
              <div class="unit-input"><el-input-number v-model="windowValue" :min="1 / windowUnit" :max="86400 / windowUnit" :precision="windowUnit === 1 ? 0 : 2" :controls="false" aria-label="统计窗口" /><el-select v-model="windowUnit" aria-label="统计窗口单位"><el-option label="分钟" :value="60" /><el-option label="秒" :value="1" /></el-select></div>
            </el-form-item>
            <el-form-item v-if="metric.aggregationEditable" label="聚合方式"><el-select v-model="form.aggregation" aria-label="聚合方式"><el-option label="平均值" value="avg" /><el-option label="最大值" value="max" /><el-option label="最小值" value="min" /><el-option label="最新值" value="last" /></el-select></el-form-item>
            <el-form-item v-else label="计算方式"><span>{{ metric.aggregationLabel }}</span></el-form-item>
          </div>
          <p v-if="windowApplicable" class="field-hint window-hint">先计算窗口内的指标值，再按下方检查次数判定；统计窗口与检查次数分别生效。<template v-if="metric.windowMinSeconds > 1">该指标至少使用 {{ duration(metric.windowMinSeconds) }}的数据。</template></p>
          <p v-else-if="isPrometheus" class="field-hint window-hint">使用当前最新指标值，不进行时间窗口聚合。</p>
          <div v-if="isDiskIO" class="field-grid">
            <el-form-item label="磁盘类型"><el-select :model-value="form.watchConfig.diskType" aria-label="磁盘类型" @update:model-value="changeDiskType"><el-option label="通用 / HDD" value="hdd" /><el-option label="SSD" value="ssd" /><el-option label="NVMe" value="nvme" /><el-option label="自定义" value="custom" /></el-select></el-form-item>
            <el-form-item v-if="form.metric === 'disk_io_pressure'" label="IO 延迟（秒）" prop="watchConfig.awaitThresholdSeconds"><el-input-number v-model="form.watchConfig.awaitThresholdSeconds" :min="0.001" :max="10" :precision="3" aria-label="IO 延迟（秒）" @change="form.watchConfig.diskType = 'custom'" /></el-form-item>
          </div>
          <div v-if="metric.state" class="state-condition"><el-icon><InfoFilled /></el-icon><span>{{ stateConditionText }}</span></div>
          <div class="condition-block">
            <div class="condition-heading"><span class="condition-dot trigger-dot" />触发告警</div>
            <el-form-item label="告警阈值" prop="threshold">
              <div class="threshold-input"><span class="operator">{{ readableOperator(metric.triggerOperator) }}</span><el-input-number v-model="form.threshold" :min="metric.min" :max="metric.max" :precision="metric.precision" aria-label="告警阈值" /><span class="unit">{{ metric.unit === '数值' ? '' : metric.unit }}</span></div>
              <p v-if="form.metric === 'disk_io_pressure'" class="field-hint">磁盘繁忙率达到阈值，且 IO 延迟超过上方设置时命中。</p>
            </el-form-item>
            <div class="field-grid">
              <el-form-item label="检查次数" prop="triggerTotal"><el-input-number v-model="form.triggerTotal" :min="1" :max="20" :precision="0" aria-label="检查次数" /></el-form-item>
              <el-form-item label="命中次数" prop="triggerCount"><el-input-number v-model="form.triggerCount" :min="1" :max="20" :precision="0" aria-label="命中次数" /></el-form-item>
            </div>
            <p class="condition-sentence">最近 <strong>{{ effectiveTriggerTotal }}</strong> 次有效检查中，至少 <strong>{{ effectiveTriggerCount }}</strong> 次命中后触发告警。</p>
            <p v-if="cpuCompatibility" class="field-hint compatibility-hint">CPU 的 1 / 1 配置会按系统兼容规则执行为 4 / 5；右侧已展示实际条件。</p>
          </div>
          <div class="condition-block recovery-block">
            <div class="condition-heading"><span class="condition-dot recovery-dot" />恢复正常</div>
            <el-form-item label="恢复阈值" prop="recoverThreshold"><div class="threshold-input"><span class="operator">{{ readableOperator(metric.recoverOperator) }}</span><el-input-number v-model="form.recoverThreshold" :min="metric.state ? 1 : 0" :max="metric.max" :precision="metric.precision" aria-label="恢复阈值" /><span class="unit">{{ metric.unit === '数值' ? '' : metric.unit }}</span></div></el-form-item>
            <el-form-item label="恢复次数" prop="recoverCount"><el-input-number v-model="form.recoverCount" :min="1" :max="20" :precision="0" aria-label="恢复次数" /></el-form-item>
            <p class="condition-sentence">连续 <strong>{{ form.recoverCount }}</strong> 次满足恢复条件后，解除告警并发送恢复通知。</p>
          </div>
          <el-form-item v-if="isPrometheus && metric.supportsNoDataAlert" label="无数据策略" class="no-data-policy"><el-radio-group v-model="form.noDataPolicy" aria-label="无数据策略"><el-radio value="ignore">忽略</el-radio><el-radio value="alert">触发告警</el-radio></el-radio-group><p class="field-hint">适用于查询成功但没有指标样本的情况；查询失败不等同于指标异常。</p></el-form-item>
        </section>

        <section class="editor-section" aria-labelledby="rule-notification-title">
          <div class="section-heading"><span class="section-number">04</span><div><h3 id="rule-notification-title">通知设置</h3><p>选择通知通道，控制持续告警的重复通知频率。</p></div></div>
          <el-form-item label="告警通道" prop="channelIds">
            <div class="stacked-field"><el-radio-group v-model="channelScope" aria-label="告警通道"><el-radio value="all">全部已启用通道</el-radio><el-radio value="selected">指定通道</el-radio></el-radio-group>
              <el-select v-if="channelScope === 'selected'" v-model="form.channelIds" multiple filterable collapse-tags collapse-tags-tooltip placeholder="请选择通知通道" class="full-width" aria-label="指定通知通道"><el-option v-for="channel in channels" :key="channel.id" :label="channel.name + (channel.enabled ? '' : '（已停用）')" :value="channel.id" :disabled="!channel.enabled" /></el-select>
              <p class="field-hint">{{ channelSummary }}</p>
              <p v-if="!enabledChannels.length" class="field-hint compatibility-hint">目前没有已启用的通知通道，规则可保存，但暂时无法发送告警通知。</p>
            </div>
          </el-form-item>
          <el-form-item label="重复通知间隔" prop="repeatInterval"><div class="unit-input repeat-input"><el-input-number v-model="repeatValue" :min="60 / repeatUnit" :max="86400 / repeatUnit" :precision="repeatUnit === 1 ? 0 : 2" :controls="false" aria-label="重复通知间隔" /><el-select v-model="repeatUnit" aria-label="重复通知单位"><el-option label="分钟" :value="60" /><el-option label="小时" :value="3600" /><el-option label="秒" :value="1" /></el-select></div><p class="field-hint">只控制告警持续期间的重复通知，不影响首次触发判断。</p></el-form-item>
          <div class="enabled-row"><div><span>启用规则</span><p class="field-hint">{{ form.enabled ? '保存后开始参与告警检查' : '保存配置，暂不执行告警检查' }}</p></div><el-switch v-model="form.enabled" aria-label="启用规则" /></div>
          <el-collapse v-model="advancedPanels" class="advanced-settings"><el-collapse-item title="高级设置 · 维护窗口、通知抑制与消息模板" name="advanced">
            <el-form-item label="维护窗口" prop="maintenanceWindows"><div class="stacked-field">
              <div v-for="(item, index) in form.maintenanceWindows" :key="index" class="maintenance-window">
                <div class="maintenance-heading"><el-switch v-model="item.enabled" :aria-label="`启用维护窗口 ${index + 1}`" /><span>维护窗口 {{ index + 1 }}</span><el-button v-if="form.maintenanceWindows.length > 1" link type="danger" :aria-label="`删除维护窗口 ${index + 1}`" @click="form.maintenanceWindows.splice(index, 1)">删除</el-button></div>
                <el-input v-model="item.name" placeholder="窗口名称（可选）" :aria-label="`维护窗口 ${index + 1} 名称`" />
                <el-select v-model="item.weekdays" multiple collapse-tags placeholder="每天" :disabled="!item.enabled" :aria-label="`维护窗口 ${index + 1} 星期`"><el-option v-for="(day, dayIndex) in weekdays" :key="day" :label="day" :value="dayIndex" /></el-select>
                <div class="field-grid"><el-time-select v-model="item.start" start="00:00" end="23:59" step="00:15" :disabled="!item.enabled" placeholder="开始时间" :aria-label="`维护窗口 ${index + 1} 开始时间`" /><el-time-select v-model="item.end" start="00:00" end="23:59" step="00:15" :disabled="!item.enabled" placeholder="结束时间" :aria-label="`维护窗口 ${index + 1} 结束时间`" /></div>
              </div>
              <el-button class="add-window" @click="form.maintenanceWindows.push({ name: '', enabled: true, weekdays: [], start: '00:00', end: '01:00' })">添加维护窗口</el-button>
              <p class="field-hint">结束早于开始表示跨天；维护窗口和通知抑制不影响恢复通知。</p>
            </div></el-form-item>
            <el-form-item label="通知抑制（分钟）" prop="suppressForMinutes"><el-input-number v-model="form.suppressForMinutes" :min="0" :max="10080" :precision="0" aria-label="通知抑制（分钟）" /><p class="field-hint">0 表示只使用重复通知间隔。</p></el-form-item>
            <el-form-item label="分组键"><el-input v-model="form.groupKey" placeholder="可选，例如 {{host}}:{{metric}}" /><p class="field-hint">作为事件标签保存，便于识别分组。</p></el-form-item>
            <el-form-item label="通知模板"><el-input v-model="form.notificationTemplate" type="textarea" :rows="3" placeholder="留空使用默认模板，例如 {{message}}" /></el-form-item>
            <el-form-item label="规则说明"><el-input v-model="form.description" type="textarea" :rows="2" placeholder="可选，说明规则用途与处理建议" /></el-form-item>
          </el-collapse-item></el-collapse>
        </section>
      </el-form>

      <aside class="editor-sidebar">
        <details class="summary-card" :open="summaryExpanded" data-testid="rule-summary" @toggle="summaryExpanded = ($event.target as HTMLDetailsElement).open">
          <summary><span>规则摘要</span><span class="summary-heading-meta"><el-tag :type="form.enabled ? 'success' : 'info'" size="small" effect="plain">{{ form.enabled ? '保存后启用' : '暂不启用' }}</el-tag><el-icon class="summary-chevron" :class="{ expanded: summaryExpanded }"><ArrowDown /></el-icon></span></summary>
          <div class="summary-body">
            <h3>{{ form.name || '未命名规则' }}</h3>
            <dl><dt>监控范围</dt><dd>{{ hostSummary }}</dd><dt>指标与来源</dt><dd>{{ metric.label }}<small>{{ getDatasourceText(form.datasource) }}<template v-if="isPrometheus"> · {{ aggregationSummary }}</template></small></dd><template v-if="showDimension || isWatch"><dt>{{ isWatch ? '检查标识' : metric.dimensionLabel }}</dt><dd>{{ isWatch ? form.watchConfig.watchId || '待填写' : form.dimensionValue || '取当前最严重的维度' }}</dd></template></dl>
            <div class="summary-condition"><span class="summary-caption">触发告警</span><p>最近 {{ effectiveTriggerTotal }} 次有效检查中，至少 {{ effectiveTriggerCount }} 次<br /><strong>{{ conditionMetricLabel }} {{ symbolOperator(metric.triggerOperator) }} {{ summaryThreshold(form.threshold) }}</strong></p><p v-if="form.metric === 'disk_io_pressure'">且 IO 延迟 > {{ form.watchConfig.awaitThresholdSeconds }} 秒</p></div>
            <div class="summary-condition"><span class="summary-caption">恢复正常</span><p>连续 {{ form.recoverCount }} 次<br /><strong>{{ conditionMetricLabel }} {{ symbolOperator(metric.recoverOperator) }} {{ summaryThreshold(form.recoverThreshold) }}</strong><template v-if="form.metric === 'disk_io_pressure'">，或 IO 延迟 ≤ {{ form.watchConfig.awaitThresholdSeconds }} 秒</template></p></div>
            <dl><dt>通知通道</dt><dd>{{ channelSummary }}</dd><dt>重复通知</dt><dd>告警持续期间，每 {{ duration(form.repeatInterval) }}一次</dd></dl>
          </div>
        </details>
        <section class="preview-card" data-testid="rule-preview" aria-labelledby="rule-preview-title" :aria-busy="previewLoading">
          <div class="preview-title"><el-icon><DataAnalysis /></el-icon><h3 id="rule-preview-title">当前数据检查</h3></div>
          <p class="field-hint">检查当前值是否命中阈值。实际告警仍按多次检查条件判断，本次检查不会发送通知。</p>
          <div v-if="previewLoading" class="preview-empty" role="status"><el-icon class="is-loading"><Loading /></el-icon><p>正在检查主机数据…</p></div>
          <div v-else-if="previewStatus === 'idle'" class="preview-empty"><el-icon><Search /></el-icon><p>配置完成后，点击底部<br />“测试当前条件”查看结果。</p></div>
          <div v-else-if="previewStatus === 'stale'" class="preview-empty stale-preview" role="status"><el-icon><Refresh /></el-icon><p>配置已变更，请重新测试。</p><small>旧结果已失效</small></div>
          <div v-else-if="previewStatus === 'error'" class="preview-empty" role="alert"><p>{{ previewError }}</p><el-button size="small" @click="handlePreview">重新测试</el-button></div>
          <template v-else>
            <div class="preview-count" role="status"><strong>{{ previewStats.alerting }}</strong><span>台当前命中 · 已检查 {{ previewAvailableCount }}/{{ previewStats.total }} 台</span><small>{{ previewTime }} 检查</small></div>
            <p v-if="previewPendingCount && !previewTimedOut" class="field-hint" role="status">{{ previewPendingCount }} 台等待采集，将自动更新。</p>
            <p v-if="previewNotice" class="field-hint" role="status">{{ previewNotice }}</p>
            <p v-if="!previewData.length" class="preview-empty">当前范围内没有可检查的主机，请确认主机范围与 Agent 纳管状态。</p>
            <ul v-if="previewData.length" class="preview-results">
              <li v-for="item in previewData" :key="item.hostId">
                <div class="preview-host"><strong>{{ item.hostName }}</strong><el-tag :type="item.alerting ? 'danger' : item.available ? 'success' : 'info'" size="small">{{ item.waitingForCollection ? (previewTimedOut ? '等待超时' : '等待采集') : item.alerting ? '命中' : item.available ? '未命中' : '无数据' }}</el-tag></div>
                <small>{{ item.hostTarget || '-' }}</small>
                <div class="preview-value">当前值：{{ item.available ? formatThreshold(previewMetric, item.currentValue) : '无可用数据' }}</div>
                <small v-if="item.available && item.collectedAt">采集于 {{ new Date(item.collectedAt).toLocaleTimeString('zh-CN', { hour12: false }) }} · {{ item.dataSource === 'cache' ? '30 秒内缓存' : item.dataSource === 'live' ? '即时采集' : '最近上报' }}</small>
                <p v-if="item.summary && !(item.waitingForCollection && previewTimedOut)" class="field-hint">{{ item.summary }}</p>
              </li>
            </ul>
          </template>
        </section>
      </aside>
    </div>
    <template #footer>
      <p v-if="formError" class="footer-error" role="alert">{{ formError }}</p>
      <div class="editor-footer"><el-button :disabled="submitting" @click="requestClose()">取消</el-button><div class="footer-primary"><el-button v-if="isWatch && metric.watchType === 'process' && form.metric !== 'process_restarted' && previewStatus === 'ready'" :disabled="previewLoading || submitting || optionsLoading" @click="handlePreview(true)">立即刷新</el-button><el-button :loading="previewLoading" :disabled="submitting || optionsLoading" @click="handlePreview()">测试当前条件</el-button><el-button type="primary" :loading="submitting" :disabled="optionsLoading" @click="handleSubmit">保存规则</el-button></div></div>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Cpu, Coin, Folder, Connection, Monitor, DataAnalysis, InfoFilled, Loading, Search, Refresh, ArrowDown } from '@element-plus/icons-vue'
import type { AssignableMonitorHost, HostAlertRuleTemplate } from '@/api/monitor-host'
import { useHostAlertRuleEditor, type HostAlertRuleEditorProps } from './useHostAlertRuleEditor'
import { metricGroups, getMetricDefinition, getMetricText, getDatasourceText, describeTemplate, formatThreshold, type AlertMetric } from './hostAlertRuleMetrics'

const props = defineProps<HostAlertRuleEditorProps>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; saved: []; 'retry-templates': [] }>()
const summaryExpanded = ref(true)
watch(() => props.modelValue, visible => {
  if (visible) summaryExpanded.value = window.matchMedia('(min-width: 901px)').matches
}, { immediate: true })
const {
  form, formRef, rules, hostScope, channelScope, selectedTemplateKey, advancedPanels,
  templateNotice, formError, submitting, metric, isWatch, isHttpWatch, isDiskIO,
  isPrometheus, showDimension, enabledChannels, hostSummary, channelSummary,
  repeatUnit, repeatValue, windowUnit, windowValue, cpuCompatibility, effectiveTriggerCount, effectiveTriggerTotal,
  previewLoading, previewStatus, previewError, previewData, previewStats, previewMetric, previewTime,
  previewAvailableCount, previewPendingCount, previewTimedOut, previewNotice,
  applyMetric, applyTemplate, undoConfiguration, changeDatasource, changeDiskType, changePort,
  handlePreview, handleSubmit, requestClose
} = useHostAlertRuleEditor(props, emit)

const weekdays = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']
const aggregationText = { avg: '平均值', max: '最大值', min: '最小值', last: '最新值' }
const commonTemplates = computed(() => {
  const metrics: AlertMetric[] = ['cpu_usage', 'memory_usage', 'disk_usage', 'agent_report_stale']
  return metrics.map(value => props.templates.find(item => item.metric === value && item.datasource === 'db_snapshot') || props.templates.find(item => item.metric === value)).filter((item): item is HostAlertRuleTemplate => !!item)
})
const templateGroups = computed(() => metricGroups.map(group => ({ label: group.label, options: props.templates.filter(item => getMetricDefinition(item.metric).category === group.label) })).filter(group => group.options.length))
const selectedTemplate = computed(() => props.templates.find(item => item.key === selectedTemplateKey.value))
const scenarioIcon = (value: AlertMetric) => ({ cpu_usage: Cpu, memory_usage: Coin, disk_usage: Folder, agent_report_stale: Connection }[value] || Monitor)
const hostOptionLabel = (host: AssignableMonitorHost) => `${host.name} · ${host.primaryPrivateIp || host.ip}`
const readableOperator = (value: string) => ({ '>=': '大于等于', '<': '低于', '>': '超过', '<=': '小于等于' }[value] || value)
const symbolOperator = (value: string) => ({ '>=': '≥', '<=': '≤' }[value] || value)
const summaryThreshold = (value: number) => Number.isFinite(value) ? `${value}${metric.value.state ? '' : metric.value.unit === '数值' ? '' : ` ${metric.value.unit}`}` : '待填写'
const duration = (seconds: number) => !Number.isFinite(seconds) ? '待填写' : seconds % 3600 === 0 ? `${seconds / 3600} 小时` : seconds % 60 === 0 ? `${seconds / 60} 分钟` : `${seconds} 秒`
const windowApplicable = computed(() => isPrometheus.value && metric.value.usesWindow && (!metric.value.aggregationEditable || form.aggregation !== 'last'))
const aggregationSummary = computed(() => `${windowApplicable.value ? duration(Math.max(form.windowSeconds, metric.value.windowMinSeconds)) + ' · ' : ''}${metric.value.aggregationEditable ? aggregationText[form.aggregation] : metric.value.aggregationLabel}`)
const datasourceHint = computed(() => form.datasource === 'prometheus' ? '使用 Prometheus 指标，下方按该指标支持的方式计算与判断。' : form.datasource === 'agent_snapshot' ? '使用 Agent 上报的检查结果，请确认目标主机支持相应检查。' : '使用主机最近一次上报的快照值，通过多次有效检查判断是否告警。')
const conditionMetricLabel = computed(() => form.metric === 'disk_io_pressure' ? '磁盘繁忙率' : metric.value.label)
const stateConditionText = computed(() => ({
  port_listen: '状态说明：1 表示监听正常，0 表示未满足监听要求。',
  http_health: '状态说明：1 表示健康检查通过，0 表示失败。',
  smart_health: '状态说明：1 表示磁盘健康，0 表示异常。',
  filesystem_readonly: '状态说明：1 表示只读，0 表示可写。',
  process_restarted: '状态说明：1 表示检测到重启，0 表示未重启。'
}[form.metric] || ''))
</script>

<style scoped>
.editor-heading h2 { margin: 6px 0; font-size: 21px; font-weight: 650; color: var(--el-text-color-primary); }
.editor-heading p { margin: 0; color: var(--el-text-color-regular); font-size: 13px; line-height: 1.6; }
.eyebrow { font-size: 12px; color: var(--el-text-color-regular); }
.editor-layout { display: grid; grid-template-columns: minmax(0, 1fr) 296px; gap: 24px; align-items: start; }
.rule-form, .editor-sidebar { min-width: 0; }
.rule-form { display: flex; flex-direction: column; gap: 20px; }
.editor-section { background: var(--el-bg-color); border: 1px solid var(--el-border-color-light); border-radius: 10px; padding: 22px; }
.section-heading { display: flex; gap: 12px; align-items: flex-start; margin-bottom: 22px; }
.section-number { display: flex; align-items: center; justify-content: center; width: 30px; height: 30px; flex-shrink: 0; border-radius: 8px; font-size: 12px; font-weight: 650; background: var(--el-fill-color-light); color: var(--el-text-color-regular); }
.section-heading h3 { margin: 0 0 5px; font-size: 15px; color: var(--el-text-color-primary); }
.section-heading p { margin: 0; font-size: 12px; line-height: 1.6; color: var(--el-text-color-regular); }
.scenario-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; margin-bottom: 20px; }
.scenario-card { padding: 12px 8px; min-width: 0; text-align: left; border: 1px solid var(--el-border-color-light); background: var(--el-bg-color); border-radius: 8px; cursor: pointer; color: var(--el-text-color-regular); font: inherit; transition: border-color .15s, background-color .15s; }
.scenario-card .el-icon { display: block; font-size: 18px; color: var(--el-color-primary); margin-bottom: 10px; }
.scenario-card span { display: block; font-size: 12px; font-weight: 600; line-height: 1.5; }
.scenario-card small { display: block; margin-top: 5px; font-size: 12px; color: var(--el-text-color-regular); line-height: 1.5; overflow-wrap: anywhere; }
.scenario-card:hover, .scenario-card.selected { border-color: var(--el-color-primary); background: var(--el-color-primary-light-9); }
.scenario-card:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 3px; }
.scenario-card:disabled { cursor: default; opacity: .65; }
.field-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0 16px; }
.field-grid > *, .full-width, .stacked-field { width: 100%; min-width: 0; }
.stacked-field { display: flex; flex-direction: column; gap: 10px; }
.field-hint { width: 100%; font-size: 12px; color: var(--el-text-color-regular); line-height: 1.6; margin: 6px 0 0; overflow-wrap: anywhere; }
.inline-notice { display: flex; align-items: start; gap: 8px; font-size: 12px; line-height: 1.7; padding: 10px 12px; margin-bottom: 18px; border-radius: 6px; background: var(--el-color-primary-light-9); color: var(--el-text-color-regular); }
.inline-notice .el-button { flex-shrink: 0; }
.option-meta { margin-left: 10px; font-size: 12px; color: var(--el-text-color-regular); }
.nested-panel { padding: 16px; border-radius: 8px; background: var(--el-fill-color-lighter); }
.panel-caption { margin-bottom: 18px; font-size: 13px; font-weight: 600; }
.condition-block { padding: 16px; border: 1px solid var(--el-border-color-light); border-radius: 8px; margin-top: 14px; }
.condition-heading { display: flex; align-items: center; gap: 8px; font-size: 13px; font-weight: 600; margin-bottom: 18px; }
.condition-dot { width: 7px; height: 7px; border-radius: 50%; }
.trigger-dot { background: var(--el-color-warning); }
.recovery-dot { background: var(--el-color-success); }
.threshold-input { display: flex; width: 100%; gap: 10px; flex-wrap: wrap; align-items: center; }
.threshold-input .el-input-number { width: 166px; }
.operator { min-width: 58px; font-size: 13px; color: var(--el-text-color-regular); }
.unit { color: var(--el-text-color-regular); font-size: 12px; }
.condition-sentence { margin: 0; color: var(--el-text-color-regular); font-size: 12px; line-height: 1.8; }
.state-condition { display: flex; gap: 8px; align-items: center; margin-bottom: 12px; color: var(--el-text-color-regular); font-size: 12px; line-height: 1.6; }
.state-condition .el-icon { color: var(--el-color-primary); flex-shrink: 0; }
.unit-input { display: flex; gap: 8px; width: 100%; }
.unit-input .el-input-number { flex: 1; width: 100px; min-width: 0; }
.unit-input .el-select { width: 84px; flex-shrink: 0; }
.repeat-input { max-width: 300px; }
.window-hint { margin: -8px 0 18px; }
.compatibility-hint { color: var(--el-color-warning-dark-2); }
.no-data-policy { margin-top: 18px; }
.enabled-row { display: flex; justify-content: space-between; align-items: center; gap: 16px; padding: 16px 0; font-size: 13px; }
.advanced-settings { margin-top: 12px; }
.advanced-settings :deep(.el-collapse-item__header) { height: auto; min-height: 48px; line-height: 1.6; padding: 8px 0; }
.advanced-settings :deep(.el-collapse-item__content) { padding-top: 12px; padding-bottom: 0; }
.maintenance-window { width: 100%; display: flex; flex-direction: column; gap: 12px; background: var(--el-fill-color-lighter); border-radius: 8px; padding: 12px; box-sizing: border-box; }
.maintenance-heading { display: flex; gap: 8px; align-items: center; font-size: 12px; }
.maintenance-heading .el-button { margin-left: auto; }
.add-window { align-self: flex-start; }
.editor-sidebar { position: sticky; top: 0; display: flex; flex-direction: column; gap: 16px; }
.summary-card, .preview-card { background: var(--el-bg-color); border: 1px solid var(--el-border-color-light); border-radius: 10px; overflow: hidden; }
.summary-card summary { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 18px; font-size: 14px; font-weight: 600; cursor: pointer; list-style: none; border-bottom: 1px solid var(--el-border-color-lighter); }
.summary-card summary::-webkit-details-marker { display: none; }
.summary-heading-meta { display: flex; align-items: center; gap: 8px; }
.summary-chevron { font-size: 12px; }
.summary-chevron.expanded { transform: rotate(180deg); }
.summary-card summary:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: -3px; }
.summary-body { padding: 0 18px 18px; }
.summary-body h3 { font-size: 16px; font-weight: 600; line-height: 1.6; margin: 18px 0; overflow-wrap: anywhere; }
.summary-body dl { margin: 14px 0 0; }
.summary-body dt { color: var(--el-text-color-regular); font-size: 12px; margin-bottom: 6px; }
.summary-body dd { margin: 0 0 16px; font-size: 13px; line-height: 1.7; color: var(--el-text-color-regular); overflow-wrap: anywhere; }
.summary-body dd:last-child { margin-bottom: 0; }
.summary-body small { display: block; color: var(--el-text-color-regular); font-size: 12px; margin-top: 3px; }
.summary-condition { border-top: 1px solid var(--el-border-color-lighter); padding: 14px 0; }
.summary-caption { font-size: 12px; color: var(--el-text-color-regular); }
.summary-condition p { font-size: 12px; line-height: 1.9; margin: 6px 0 0; color: var(--el-text-color-regular); overflow-wrap: anywhere; }
.summary-condition strong { font-size: 13px; font-weight: 500; }
.preview-card { padding: 18px; }
.preview-title { display: flex; align-items: center; gap: 8px; }
.preview-title .el-icon { color: var(--el-color-primary); }
.preview-title h3 { font-size: 14px; margin: 0; }
.preview-empty { display: flex; flex-direction: column; align-items: center; padding: 24px 0 10px; font-size: 12px; text-align: center; color: var(--el-text-color-regular); line-height: 1.8; overflow-wrap: anywhere; }
.preview-empty .el-icon { font-size: 22px; }
.preview-empty p { margin: 10px 0 0; }
.preview-count { display: flex; flex-wrap: wrap; align-items: baseline; gap: 6px; padding: 18px 0 12px; font-size: 12px; }
.preview-count strong { font-size: 24px; color: var(--el-color-danger); }
.preview-count small { color: var(--el-text-color-regular); margin-left: auto; font-size: 12px; }
.preview-results { padding: 0; margin: 0; list-style: none; max-height: 320px; overflow-y: auto; }
.preview-results li { border-top: 1px solid var(--el-border-color-lighter); padding: 12px 0; }
.preview-host { display: flex; justify-content: space-between; gap: 8px; align-items: start; }
.preview-host strong { font-size: 12px; overflow-wrap: anywhere; }
.preview-host .el-tag { flex-shrink: 0; }
.preview-results small { display: block; font-size: 12px; color: var(--el-text-color-regular); overflow-wrap: anywhere; margin-top: 5px; }
.preview-value { margin-top: 8px; font-size: 12px; }
.footer-error { margin: 0 0 10px; color: var(--el-color-danger); font-size: 12px; text-align: left; line-height: 1.6; }
.editor-footer, .footer-primary { display: flex; align-items: center; gap: 10px; }
.editor-footer { justify-content: space-between; }
.footer-primary .el-button + .el-button { margin-left: 0; }
.rule-form :deep(.el-form-item__label) { font-size: 13px; padding: 0; line-height: 1.6; margin-bottom: 8px; }
.rule-form :deep(.el-form-item) { margin-bottom: 22px; }
.rule-form :deep(.el-form-item:last-child) { margin-bottom: 0; }
.rule-form :deep(.el-form-item__error) { position: static; line-height: 1.6; width: 100%; }
.rule-form :deep(.el-form-item__content) { min-width: 0; line-height: 1.6; }
.rule-form :deep(.el-select), .field-grid :deep(.el-input-number) { width: 100%; }
.unit-input :deep(.el-select) { width: 84px; }
.rule-form :deep(.el-radio-group) { gap: 4px 16px; flex-wrap: wrap; }
.rule-form :deep(.el-radio) { margin-right: 0; }
@media (max-width: 900px) {
  .editor-layout { grid-template-columns: minmax(0, 1fr); gap: 18px; }
  .editor-sidebar { display: contents; }
  .summary-card { grid-row: 1; }
  .rule-form { grid-row: 2; }
  .summary-card:not([open]) summary { border-bottom: 0; }
  .preview-card { grid-row: 3; }
  .scenario-grid { grid-template-columns: repeat(4, minmax(0, 1fr)); }
}
@media (max-width: 540px) {
  .editor-heading h2 { font-size: 18px; }
  .editor-heading p { font-size: 12px; }
  .editor-section { padding: 16px; }
  .field-grid { grid-template-columns: minmax(0, 1fr); gap: 0; }
  .scenario-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .maintenance-window .field-grid { gap: 10px; }
  .threshold-input { gap: 8px; }
  .threshold-input .el-input-number { flex: 1; min-width: 100px; width: 120px; }
  .threshold-input .unit { width: 100%; padding-left: 66px; box-sizing: border-box; }
  .editor-footer, .footer-primary { gap: 6px; }
  .editor-footer .el-button { padding: 9px 12px; }
  .option-meta { display: none; }
}
@media (prefers-reduced-motion: reduce) { .scenario-card { transition: none; } }
</style>

<style>
.host-alert-editor-drawer { --el-drawer-padding-primary: 24px; }
.host-alert-editor-drawer .el-drawer__header { margin-bottom: 0; padding-bottom: 20px; border-bottom: 1px solid var(--el-border-color-light); align-items: flex-start; }
.host-alert-editor-drawer .el-drawer__body { background: var(--el-fill-color-lighter); padding: 24px; }
.host-alert-editor-drawer .el-drawer__footer { padding: 14px 24px; border-top: 1px solid var(--el-border-color-light); background: var(--el-bg-color); }
@media (max-width: 540px) {
  .host-alert-editor-drawer { --el-drawer-padding-primary: 16px; }
  .host-alert-editor-drawer .el-drawer__body { padding: 12px; }
  .host-alert-editor-drawer .el-drawer__footer { padding: 12px; }
}
</style>
