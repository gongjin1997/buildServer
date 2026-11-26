<script setup lang="ts">
import { nextTick, useTemplateRef, watch } from 'vue'
import { Check } from '@element-plus/icons-vue'
import PageHeader from './PageHeader.vue'

const props = withDefaults(defineProps<{
  title: string
  steps: readonly string[]
  step: number
  stepLabel?: string
  bodyHeading?: string
  busy?: boolean
  disabled?: boolean
  confirmText?: string
  cancelText?: string
}>(), { confirmText: '下一步', cancelText: '取消' })
const emit = defineEmits<{ previous: [index: number]; submit: []; cancel: [] }>()
const heading = useTemplateRef<HTMLElement>('heading')
watch(() => props.step, async () => {
  await nextTick()
  heading.value?.focus({ preventScroll: true })
  heading.value?.closest('main')?.scrollTo({ top: 0 })
})
</script>

<template>
  <section class="task-wizard">
    <PageHeader :title="title" />
    <nav class="task-steps" :aria-label="stepLabel || title + '步骤'">
      <ol>
        <li v-for="(label, index) in steps" :key="label" :class="{ completed: index < step }">
          <button type="button" :disabled="busy || index >= step" :aria-current="index === step ? 'step' : undefined"
            @click="emit('previous', index)">
            <span class="task-step-number" aria-hidden="true"><el-icon v-if="index < step"><Check /></el-icon><template v-else>{{ index + 1 }}</template></span>
            <span>{{ label }}</span>
          </button>
        </li>
      </ol>
    </nav>
    <div class="task-wizard-body" :aria-busy="busy">
      <h2 ref="heading" tabindex="-1">{{ bodyHeading || steps[step] }}</h2>
      <slot />
    </div>
    <footer class="task-wizard-actions">
      <el-button :disabled="busy" @click="emit('cancel')">{{ cancelText }}</el-button>
      <div>
        <el-button v-if="step > 0" :disabled="busy" @click="emit('previous', step - 1)">上一步</el-button>
        <el-button type="primary" :loading="busy" :disabled="disabled" @click="emit('submit')">{{ confirmText }}</el-button>
      </div>
    </footer>
  </section>
</template>

<style scoped>
.task-wizard {
  display: flex; flex: 1 0 auto; flex-direction: column; width: 100%; min-width: 0; align-self: stretch; background: var(--hi-bg-card);
  border: 1px solid var(--hi-border); border-radius: var(--hi-radius); box-shadow: var(--hi-shadow);
}
.task-steps { padding: 12px var(--hi-panel-x); border-bottom: 1px solid var(--hi-border-light); }
.task-steps ol { list-style: none; display: flex; margin: 0; padding: 0; }
.task-steps li { display: flex; align-items: center; flex: 1; min-width: 0; }
.task-steps li:last-child { flex: none; }
.task-steps li:not(:last-child)::after { content: ''; flex: 1; margin: 0 clamp(9px, 1.5vw, 24px); border-top: 1px solid var(--hi-border); }
.task-steps button { border: 0; background: transparent; font: inherit; display: flex; align-items: center; gap: 9px; color: var(--hi-text-2); padding: 5px 0; }
.task-steps button:disabled { cursor: default; opacity: 1; }
.task-steps button[aria-current], .completed button { color: var(--el-color-primary); font-weight: 600; }
.task-step-number { display: grid; place-items: center; width: 25px; height: 25px; border: 1px solid currentColor; border-radius: 50%; font-size: 13px; }
[aria-current] .task-step-number { background: var(--el-color-primary); border-color: var(--el-color-primary); color: white; }
.task-wizard-body { flex: 1 0 auto; align-content: start; min-width: 0; display: grid; gap: 16px; padding: var(--hi-panel-y) var(--hi-panel-x); }
.task-wizard-body > h2 { margin: 0; font-size: 17px; color: var(--hi-text-1); outline: none; }
.task-wizard-body > :deep(*) { min-width: 0; }
.task-wizard-actions { flex: none; display: flex; align-items: center; justify-content: space-between; gap: 8px;
  position: sticky; bottom: 0; z-index: 3; padding: 12px var(--hi-panel-x); background: var(--hi-bg-card);
  border-top: 1px solid var(--hi-border-light); border-radius: 0 0 var(--hi-radius) var(--hi-radius); }
.task-wizard-actions > div { display: flex; gap: 8px; }
.task-wizard-actions .el-button + .el-button { margin-left: 0; }
.service-wizard .task-steps { padding: var(--hi-panel-y) var(--hi-panel-x) 0; border: 0; }
.service-wizard .task-steps ol { align-items: stretch; background: var(--hi-bg-soft); border-radius: 4px; }
.service-wizard .task-steps li { position: relative; flex: 1; justify-content: center; }
.service-wizard .task-steps li:not(:last-child)::after {
  position: absolute; right: 2px; width: 13px; height: 13px; margin: 0;
  border: solid #a5adb8; border-width: 1px 1px 0 0; transform: rotate(45deg);
}
.service-wizard .task-steps button { min-height: 46px; color: var(--hi-text-3); font-weight: 400; }
.service-wizard .task-steps button[aria-current] { color: var(--hi-text-1); font-weight: 600; }
.service-wizard .task-steps .completed button { color: var(--el-color-primary); }
.service-wizard .task-step-number {
  width: 15px; height: 15px; border: 2px solid currentColor; color: inherit; background: none; font-size: 0;
}
.service-wizard .task-step-number .el-icon { font-size: 10px; }
.service-wizard .task-wizard-body > h2 { font-size: var(--hi-type-body); font-weight: 500; }
@media (min-width: 768px) {
  .service-wizard .task-wizard-body { flex: 0 0 auto; padding-bottom: 4px; }
  .service-wizard .task-wizard-actions { position: static; border: 0; padding-block: 14px var(--hi-panel-y); }
}
@media (max-width: 767px) {
  .task-steps { padding: 8px; }
  .task-steps li, .task-steps li:last-child { flex: 1; justify-content: center; }
  .task-steps li::after { display: none; }
  .task-steps button { min-height: 44px; flex-direction: column; gap: 3px; font-size: 12px; }
  .task-wizard-actions { padding: 9px 12px max(9px, env(safe-area-inset-bottom)); }
  .task-wizard-actions .el-button { min-height: 40px; }
  .service-wizard .task-steps { padding: 10px 10px 0; }
  .service-wizard .task-steps button { min-height: 48px; }
}
</style>
