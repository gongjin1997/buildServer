<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { CopyDocument, Download, Refresh } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { api, request, timeouts } from '@/api/http'
import type { ObjectMeta } from '@/api/kubernetes'
import type { ClusterSnapshot, SnapshotConfigObject, SnapshotWorkload } from '@/api/models'
import type { PageResult } from '@/api/types'
import { requestErrorText } from '@/domain/format'
import EditorDialog from './EditorDialog.vue'

const props = defineProps<{
  modelValue: boolean
  clusterId?: number
  clusterName?: string
  namespaceId?: number
  namespaceName?: string
}>()
const emit = defineEmits<{ 'update:modelValue': [boolean] }>()

const activeTab = ref('insights')
const availableNamespaces = ref<string[]>([])
const selectedNamespaces = ref<string[]>([])
const includeCMData = ref(true)
const loadingNS = ref(false)
const collecting = ref(false)
const error = ref('')
const snapshot = ref<ClusterSnapshot>()

const title = computed(() =>
  props.namespaceId
    ? `CCE 现状快照 · 命名空间 ${props.namespaceName || '#' + props.namespaceId}`
    : `CCE 集群现状采集 · ${props.clusterName || '#' + props.clusterId}`,
)

const allWorkloads = computed<Array<SnapshotWorkload & { namespace: string }>>(() =>
  (snapshot.value?.namespaces || []).flatMap((ns) =>
    (ns.workloads || []).map((w) => ({ ...w, namespace: ns.name })),
  ),
)

const allConfigs = computed<Array<SnapshotConfigObject & { namespace: string; object_kind: string }>>(() =>
  (snapshot.value?.namespaces || []).flatMap((ns) => [
    ...(ns.configmaps || []).map((c) => ({ ...c, namespace: ns.name, object_kind: 'ConfigMap' })),
    ...(ns.secrets || []).map((s) => ({ ...s, namespace: ns.name, object_kind: 'Secret' })),
  ]),
)

const statusLabels: Record<string, { label: string; type: 'success' | 'primary' | 'info' }> = {
  managed: { label: '全量托管', type: 'success' },
  image_only: { label: '镜像纳管', type: 'primary' },
  unmanaged: { label: '未纳管', type: 'info' },
}

watch(
  () => [props.modelValue, props.clusterId, props.namespaceId],
  async ([open]) => {
    if (!open) return
    error.value = ''
    snapshot.value = undefined
    activeTab.value = 'insights'
    selectedNamespaces.value = []
    if (props.namespaceId) {
      await collect()
      return
    }
    if (props.clusterId) {
      loadingNS.value = true
      try {
        const res = await api.get<PageResult<{ metadata?: ObjectMeta }>>(`/api/clusters/${props.clusterId}/discovery`, {}, undefined, timeouts.cluster)
        availableNamespaces.value = (res.items || [])
          .map((item) => String(item.metadata?.name || ''))
          .filter(Boolean)
          .sort()
      } catch {
        availableNamespaces.value = []
      } finally {
        loadingNS.value = false
      }
    }
  },
)

async function collect() {
  if (collecting.value) return
  collecting.value = true
  error.value = ''
  try {
    if (props.namespaceId) {
      const qs = new URLSearchParams({ include_configmap_data: includeCMData.value ? 'true' : 'false' })
      snapshot.value = await request<ClusterSnapshot>(`/api/namespaces/${props.namespaceId}/snapshot?${qs}`, {
        timeoutMs: 60000,
      })
    } else if (props.clusterId) {
      snapshot.value = await request<ClusterSnapshot>(`/api/clusters/${props.clusterId}/snapshot`, {
        method: 'POST',
        data: {
          namespaces: selectedNamespaces.value,
          include_configmap_data: includeCMData.value,
        },
        timeoutMs: 60000,
      })
    }
  } catch (e) {
    error.value = requestErrorText(e, '采集集群现状失败')
  } finally {
    collecting.value = false
  }
}

function downloadSnapshot() {
  if (!snapshot.value) return
  const raw = JSON.stringify(snapshot.value, null, 2)
  const blob = new Blob([raw], { type: 'application/json;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const stamp = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19)
  const slug = (props.namespaceName || props.clusterName || 'cluster').replace(/[^A-Za-z0-9._-]+/g, '-')
  const a = document.createElement('a')
  a.href = url
  a.download = `cce-snapshot-${slug}-${stamp}.json`
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
  ElMessage.success('已下载脱敏快照 JSON（不含任何 Secret 明文或密文）')
}

async function copyJson() {
  if (!snapshot.value) return
  try {
    await navigator.clipboard.writeText(JSON.stringify(snapshot.value, null, 2))
    ElMessage.success('已复制脱敏快照 JSON')
  } catch {
    ElMessage.error('无法写入剪贴板，请直接点击下载按钮')
  }
}
</script>

<template>
  <EditorDialog
    :model-value="modelValue"
    presentation="modal"
    :title="title"
    size="wide"
    :can-save="false"
    cancel-text="关闭"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div class="stack snapshot-dialog">
      <div class="snapshot-controls">
        <el-select
          v-if="!namespaceId"
          v-model="selectedNamespaces"
          multiple
          filterable
          collapse-tags
          clearable
          :loading="loadingNS"
          placeholder="留空采集全部业务命名空间，或指定命名空间"
          aria-label="选择采集的命名空间"
          class="ns-picker"
        >
          <el-option v-for="ns in availableNamespaces" :key="ns" :label="ns" :value="ns" />
        </el-select>
        <el-checkbox v-model="includeCMData" :disabled="collecting">包含脱敏后的 ConfigMap 内容</el-checkbox>
        <el-button type="primary" :icon="Refresh" :loading="collecting" @click="collect">
          {{ snapshot ? '重新采集' : '开始采集' }}
        </el-button>
        <el-button v-if="snapshot" :icon="Download" type="success" plain @click="downloadSnapshot">下载脱敏快照 JSON</el-button>
        <el-button v-if="snapshot" :icon="CopyDocument" @click="copyJson">复制 JSON</el-button>
      </div>

      <el-alert
        type="info"
        :closable="false"
        title="安全脱敏保障：快照严格不读取任何 Secret 的值（仅保留键名与证书文件名），ConfigMap 中的密码/密钥/Token 字段也会自动脱敏，可直接导出发回分析以优化环境配置。"
      />
      <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />

      <div v-if="collecting && !snapshot" v-loading="true" style="min-height: 160px" />

      <template v-if="snapshot">
        <el-alert v-for="(w, i) in snapshot.warnings || []" :key="i" :title="w" type="warning" show-icon :closable="false" />

        <div class="snapshot-kpis">
          <div><span>命名空间</span><b>{{ snapshot.summary?.namespaces || 0 }}</b></div>
          <div>
            <span>工作负载</span>
            <b>{{ snapshot.summary?.workloads || 0 }}</b>
            <small>托管 {{ snapshot.summary?.managed || 0 }} · 纳管 {{ snapshot.summary?.image_only || 0 }} · 未纳管 {{ snapshot.summary?.unmanaged || 0 }}</small>
          </div>
          <div><span>镜像组织</span><b>{{ snapshot.insights?.discovered_registries?.length || 0 }}</b></div>
          <div><span>ELB 实例</span><b>{{ snapshot.insights?.discovered_elbs?.length || 0 }}</b></div>
          <div><span>ConfigMap / Secret</span><b>{{ snapshot.summary?.configmaps || 0 }} / {{ snapshot.summary?.secrets || 0 }}</b></div>
        </div>

        <el-tabs v-model="activeTab">
          <el-tab-pane label="环境配置洞察" name="insights">
            <div class="stack">
              <section class="insight-block">
                <h4>发现的镜像仓库与组织（用于配置项目授权 & 应用分环境组织）</h4>
                <el-table :data="snapshot.insights?.discovered_registries || []" size="small" empty-text="未发现镜像组织">
                  <el-table-column prop="registry_host" label="仓库域名" min-width="220" />
                  <el-table-column prop="organization" label="镜像组织" min-width="140" />
                  <el-table-column label="命名空间" min-width="140">
                    <template #default="{ row }">{{ (row.namespaces || []).join('、') }}</template>
                  </el-table-column>
                  <el-table-column label="发现仓库数" width="100">
                    <template #default="{ row }">{{ row.repositories?.length || 0 }}</template>
                  </el-table-column>
                </el-table>
              </section>

              <section class="insight-block">
                <h4>发现的 ELB 与 TLS 证书（用于配置基础设施台账 `elb` / `elb_certificate`）</h4>
                <el-table :data="snapshot.insights?.discovered_elbs || []" size="small" empty-text="未发现 ELB Ingress 注解">
                  <el-table-column prop="elb_id" label="ELB 实例 ID" min-width="240" />
                  <el-table-column prop="elb_class" label="类型" width="120" />
                  <el-table-column prop="elb_port" label="端口" width="80" />
                  <el-table-column label="TLS 证书 ID" min-width="220">
                    <template #default="{ row }">{{ (row.tls_certificate_ids || []).join('、') || '—' }}</template>
                  </el-table-column>
                </el-table>
              </section>

              <section class="insight-block">
                <h4>配置文件模式 & 根密钥/证书 Secret 清单</h4>
                <div class="tag-list" v-if="snapshot.insights?.discovered_config_files?.length">
                  <span class="muted">常见配置文件：</span>
                  <el-tag v-for="f in snapshot.insights.discovered_config_files" :key="f.filename" size="small" effect="plain">
                    {{ f.filename }} ({{ f.count }})
                  </el-tag>
                </div>
                <div class="tag-list" v-if="snapshot.insights?.image_pull_secrets?.length">
                  <span class="muted">镜像拉取 Secret：</span>
                  <el-tag v-for="ps in snapshot.insights.image_pull_secrets" :key="ps" size="small" type="success" effect="plain">{{ ps }}</el-tag>
                </div>
                <el-table v-if="snapshot.insights?.discovered_secrets?.length" :data="snapshot.insights.discovered_secrets" size="small">
                  <el-table-column prop="secret" label="Secret（命名空间/名称）" min-width="220" />
                  <el-table-column label="包含键/证书文件名" min-width="280">
                    <template #default="{ row }">{{ (row.keys || []).join('、') }}</template>
                  </el-table-column>
                </el-table>
              </section>

              <section v-if="snapshot.insights?.discovered_endpoints?.database?.length || snapshot.insights?.discovered_endpoints?.endpoint?.length" class="insight-block">
                <h4>发现的中间件连接端点（仅主机/端口/JDBC 地址，不含口令）</h4>
                <div v-if="snapshot.insights.discovered_endpoints.database?.length" class="tag-list">
                  <span class="muted">数据库 JDBC：</span>
                  <el-tag v-for="u in snapshot.insights.discovered_endpoints.database" :key="u" size="small" type="warning" effect="plain">{{ u }}</el-tag>
                </div>
                <div v-if="snapshot.insights.discovered_endpoints.endpoint?.length" class="tag-list">
                  <span class="muted">IP:Port 端点：</span>
                  <el-tag v-for="u in snapshot.insights.discovered_endpoints.endpoint.slice(0, 20)" :key="u" size="small" effect="plain">{{ u }}</el-tag>
                </div>
              </section>
            </div>
          </el-tab-pane>

          <el-tab-pane :label="`工作负载 (${allWorkloads.length})`" name="workloads">
            <el-table :data="allWorkloads" size="small" max-height="380" empty-text="无工作负载">
              <el-table-column prop="namespace" label="命名空间" width="130" />
              <el-table-column label="工作负载" min-width="200">
                <template #default="{ row }">{{ row.kind }} / {{ row.name }}</template>
              </el-table-column>
              <el-table-column label="平台纳管状态" width="110">
                <template #default="{ row }">
                  <el-tag size="small" :type="statusLabels[row.management_status]?.type || 'info'">
                    {{ statusLabels[row.management_status]?.label || row.management_status }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column label="应用" min-width="150">
                <template #default="{ row }">
                  <span v-if="row.app_name">{{ row.app_name }}<small v-if="row.app_display_name" class="muted">（{{ row.app_display_name }}）</small></span>
                  <span v-else class="muted">—</span>
                </template>
              </el-table-column>
              <el-table-column label="关联服务" min-width="150">
                <template #default="{ row }">
                  <RouterLink v-if="row.service_id" :to="`/services/${row.service_id}`" @click="emit('update:modelValue', false)">
                    {{ row.service_name }}
                  </RouterLink>
                  <span v-else class="muted">—</span>
                </template>
              </el-table-column>
              <el-table-column label="主容器镜像" min-width="260" show-overflow-tooltip>
                <template #default="{ row }"><code class="mono">{{ row.containers?.[0]?.image || '—' }}</code></template>
              </el-table-column>
            </el-table>
          </el-tab-pane>

          <el-tab-pane :label="`ConfigMap & Secret (${allConfigs.length})`" name="configs">
            <el-table :data="allConfigs" size="small" max-height="380" empty-text="无配置对象">
              <el-table-column prop="namespace" label="命名空间" width="130" />
              <el-table-column prop="object_kind" label="类型" width="100" />
              <el-table-column prop="name" label="名称" min-width="200" />
              <el-table-column label="键数量" width="80" prop="key_count" />
              <el-table-column label="键列表" min-width="240" show-overflow-tooltip>
                <template #default="{ row }">{{ (row.keys || []).join('、') || '—' }}</template>
              </el-table-column>
            </el-table>
          </el-tab-pane>

          <el-tab-pane label="脱敏 JSON 快照" name="raw">
            <pre class="code snapshot-raw">{{ JSON.stringify(snapshot, null, 2) }}</pre>
          </el-tab-pane>
        </el-tabs>
      </template>
    </div>
  </EditorDialog>
</template>

<style scoped>
.snapshot-controls { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
.ns-picker { flex: 1 1 260px; max-width: 420px; }
.snapshot-kpis {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 10px;
  padding: 12px 14px;
  background: var(--hi-bg-soft);
  border: 1px solid var(--hi-border-light);
  border-radius: 6px;
}
.snapshot-kpis > div { display: flex; flex-direction: column; gap: 4px; }
.snapshot-kpis span { font-size: 12px; color: var(--hi-text-3); }
.snapshot-kpis b { font-size: 18px; color: var(--hi-text-1); }
.snapshot-kpis small { font-size: 11px; color: var(--hi-text-2); }
.insight-block { display: grid; gap: 8px; }
.insight-block h4 { margin: 0; font-size: 13px; color: var(--hi-text-1); }
.tag-list { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; font-size: 12px; }
.snapshot-raw { max-height: 400px; overflow: auto; font-size: 12px; margin: 0; }
@media (max-width: 900px) { .snapshot-kpis { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
