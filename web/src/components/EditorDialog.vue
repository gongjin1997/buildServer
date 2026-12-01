<script setup lang="ts">
import { computed, inject, nextTick, onScopeDispose, ref, shallowRef, useId, watch } from 'vue'
import { ArrowLeft } from '@element-plus/icons-vue'
import { editorPagesKey, editorReturnLabel } from '@/composables/useEditorPages'
import { environmentIdentityKey } from '@/composables/environmentIdentity'
import EditorActions from './EditorActions.vue'

const widths = { small: '560px', medium: '640px', large: '760px', wide: '960px' } as const
const props = withDefaults(
  defineProps<{
    modelValue: boolean
    title: string
    description?: string
    busy?: boolean
    error?: string
    confirmText?: string
    confirmType?: 'primary' | 'danger' | 'warning' | 'success'
    cancelText?: string
    canSave?: boolean
    confirmDisabled?: boolean
    beforeClose?: () => Promise<boolean>
    presentation?: 'page' | 'modal'
    size?: keyof typeof widths
  }>(),
  { confirmText: '保存', canSave: true, size: 'medium' },
)
const emit = defineEmits<{ 'update:modelValue': [boolean]; save: []; opened: [] }>()
const closing = shallowRef(false)
const content = ref<HTMLElement>()
const workspace = inject(editorPagesKey, undefined)
const inline = computed(() => props.presentation === 'page' && !!workspace?.enabled.value)
const returnLabel = inject(editorReturnLabel, undefined)
const environment = inject(environmentIdentityKey, undefined)
const pageId = Symbol('editor')
const headingId = useId()
const heading = ref<HTMLHeadingElement>()
const shown = computed(() => workspace?.active.value === pageId)
async function canLeave() {
  if (props.busy || closing.value) return false
  closing.value = true
  try { return !props.beforeClose || await props.beforeClose() }
  finally { closing.value = false }
}
function dismiss() { emit('update:modelValue', false) }
async function close(done?: () => void) {
  if (!await canLeave()) return
  dismiss()
  done?.()
}
watch(() => props.modelValue && inline.value, (open) => {
  if (open) workspace?.show({ id: pageId, canLeave, dismiss })
  else workspace?.hide(pageId)
}, { immediate: true })
onScopeDispose(() => workspace?.hide(pageId))
watch(shown, async (value) => {
  if (!value) return
  await nextTick()
  heading.value?.focus({ preventScroll: true })
  emit('opened')
})
watch(() => props.error, async (value) => {
  if (!value) return
  await nextTick()
  if (inline.value) content.value?.querySelector('[role=alert]')?.scrollIntoView({ block: 'nearest' })
  else content.value?.closest('.el-dialog__body')?.scrollTo({ top: 0, behavior: 'smooth' })
})
</script>
<template>
  <template v-if="inline">
    <Teleport v-if="modelValue && workspace?.target.value" :to="workspace.target.value">
      <section v-show="shown" class="page-editor" :aria-labelledby="headingId" :aria-busy="busy">
        <header class="page-editor-heading">
          <button type="button" class="editor-return" :disabled="busy || closing" @click="close()">
            <el-icon><ArrowLeft /></el-icon>返回{{ returnLabel || '列表' }}
          </button>
          <div v-if="environment" class="page-editor-context">{{ environment.name }} · {{ environment.code }}</div>
          <h1 ref="heading" :id="headingId" tabindex="-1">{{ title }}</h1>
          <p v-if="description">{{ description }}</p>
        </header>
        <div ref="content" class="page-editor-body">
          <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="mb-16" />
          <slot />
        </div>
        <EditorActions v-if="canSave || $slots['footer-leading']" :busy="busy" :closing="closing" :can-save="canSave"
          :confirm-disabled="confirmDisabled" :confirm-text="confirmText" :confirm-type="confirmType" :cancel-text="cancelText" @close="close()" @save="emit('save')">
          <template v-if="$slots['footer-leading']" #default><slot name="footer-leading" /></template>
        </EditorActions>
      </section>
    </Teleport>
  </template>
  <el-dialog v-else :model-value="modelValue" :title="title" :width="widths[size]" class="editor-dialog"
    align-center :before-close="close" :close-on-click-modal="false" :close-on-press-escape="!busy" :show-close="!busy"
    destroy-on-close append-to-body @opened="emit('opened')">
    <template #header="{ titleId }">
      <div class="editor-heading"><h2 :id="titleId">{{ title }}</h2><p v-if="description">{{ description }}</p></div>
    </template>
    <div ref="content" class="editor-content" :aria-busy="busy">
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="mb-16" /><slot />
    </div>
    <template #footer>
      <EditorActions :busy="busy" :closing="closing" :can-save="canSave" :confirm-disabled="confirmDisabled"
        :confirm-text="confirmText" :confirm-type="confirmType" :cancel-text="cancelText" @close="close()" @save="emit('save')">
        <template v-if="$slots['footer-leading']" #default><slot name="footer-leading" /></template>
      </EditorActions>
    </template>
  </el-dialog>
</template>
