<script setup lang="ts">
import { computed } from 'vue'
import type { ServiceRecord, WorkloadSpec } from '@/api/services'
import WorkloadManifest from './WorkloadManifest.vue'
import ServiceManifestTab from './ServiceManifestTab.vue'
import ServiceSpec from './ServiceSpec.vue'
import ServiceSpecSummary from './ServiceSpecSummary.vue'
import ServiceLiveConfig from './ServiceLiveConfig.vue'

const props = defineProps<{ record: ServiceRecord; environmentId: number; environmentUnit: boolean; canReadRuntime: boolean;
  writable: boolean; busy: boolean; dirty: boolean; tabRefresh: number }>()
const draft = defineModel<WorkloadSpec>('draft', { required: true })
const editingSpec = defineModel<boolean>('editing', { required: true })
const sub = defineModel<string>('sub', { required: true })
const emit = defineEmits<{ structure: []; cancel: []; save: [] }>()
const id = computed(() => props.record.id)
const imageOnly = computed(() => props.record.mode === 'image_only')
const managed = computed(() => !imageOnly.value)
const isDraft = computed(() => props.record.lifecycle_mode === 'draft')
const canEditSpec = computed(() => !props.environmentUnit && managed.value && props.writable)
</script>

<template>
  <div class="stack">
    <nav v-if="managed" class="section-menu is-pill" aria-label="工作负载视图">
      <button type="button" :aria-current="sub === 'spec' ? 'true' : undefined" @click="sub = 'spec'">部署规格</button>
      <button type="button" :aria-current="sub === 'manifest' ? 'true' : undefined" @click="sub = 'manifest'">对象与清单</button>
    </nav>
    <template v-if="sub === 'manifest' && managed">
      <WorkloadManifest v-if="environmentUnit" :environment-id="environmentId" :unit="record" />
      <ServiceManifestTab v-else :key="id" :service-id="id" :writable="writable" :refresh-key="tabRefresh" />
    </template>
    <template v-else>
      <div class="spec-intro">
        <div><h3 class="detail-section-title">{{ imageOnly ? '镜像纳管范围' : '部署规格' }}</h3>
          <p>{{ imageOnly ? '此修订记录发布所指向的集群对象和容器。' : environmentUnit ? '规格由工作负载模板、环境默认值和本单元的部署结构参数共同决定，最终下发内容可在“对象与清单”核对。' : '这里展示当前修订。修改后保存为新修订，发布成功后应用到集群。' }}</p></div>
        <el-button v-if="environmentUnit && managed && writable" @click="emit('structure')">调整部署结构参数</el-button>
        <el-button v-else-if="canEditSpec && !editingSpec" @click="editingSpec = true">编辑规格</el-button>
      </div>
      <template v-if="editingSpec && canEditSpec">
        <ServiceSpec existing v-model="draft" :disabled="busy" />
        <div class="form-actions mt-16">
          <span v-if="dirty" class="muted">有未保存修改</span>
          <el-button :disabled="busy" @click="emit('cancel')">取消编辑</el-button>
          <el-button type="primary" :disabled="!dirty" :loading="busy" @click="emit('save')">保存新修订</el-button>
        </div>
      </template>
      <template v-else>
        <ServiceSpecSummary :record="record" />
        <div v-if="imageOnly && canReadRuntime && !isDraft" class="mt-16">
          <h3 class="detail-section-title mb-12">线上自动获取的配置概览</h3>
          <ServiceLiveConfig :service-id="id" compact />
        </div>
        <details v-if="managed" class="all-spec"><summary>查看完整规格详情</summary><ServiceSpecSummary :record="record" expanded /></details>
      </template>
    </template>
  </div>
</template>

<style scoped>
.detail-section-title { margin: 0; font-size: 16px; color: var(--hi-text-1); }
.spec-intro { display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; margin: 0 0 16px; }
.spec-intro p { font-size: 13px; line-height: 1.6; color: var(--hi-text-2); margin: 4px 0 0; }
.all-spec { margin-top: 16px; border-top: 1px solid var(--hi-border); padding-top: 12px; }
.all-spec summary { cursor: pointer; color: var(--el-color-primary); font-size: 13px; }
.all-spec[open] summary { margin-bottom: 16px; }
</style>
