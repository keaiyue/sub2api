<template>
  <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
    <div class="flex items-start justify-between gap-3">
      <div class="min-w-0 flex-1">
        <label
          :for="`${idPrefix}-enabled`"
          class="cursor-pointer text-sm font-medium text-gray-700 dark:text-gray-300"
        >
          {{ t('admin.groups.promptInjection.title') }}
        </label>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.groups.promptInjection.description') }}
        </p>
      </div>
      <Toggle
        :id="`${idPrefix}-enabled`"
        data-testid="prompt-injection-toggle"
        :aria-label="t('admin.groups.promptInjection.title')"
        :model-value="enabled"
        @update:model-value="onToggle"
      />
    </div>

    <div
      v-if="enabled"
      data-testid="prompt-injection-panel"
      class="mt-3 space-y-4 rounded-lg border border-gray-200 bg-gray-50/40 p-3.5 dark:border-dark-600 dark:bg-dark-800/40"
    >
      <div>
        <label :for="`${idPrefix}-mode`" class="input-label">
          {{ t('admin.groups.promptInjection.modeLabel') }}
        </label>
        <Select
          :id="`${idPrefix}-mode`"
          data-testid="prompt-injection-mode"
          :model-value="normalizedMode"
          :options="modeOptions"
          :aria-label="t('admin.groups.promptInjection.modeLabel')"
          :searchable="false"
          @update:model-value="onModeChange"
        />
        <p class="input-hint" data-testid="prompt-injection-mode-hint">
          {{ activeModeHint }}
        </p>
      </div>

      <div>
        <div class="mb-1.5 flex items-center justify-between gap-2">
          <label :for="`${idPrefix}-content`" class="input-label mb-0">
            {{ t('admin.groups.promptInjection.contentLabel') }}
            <span class="ml-0.5 text-red-500" aria-hidden="true">*</span>
          </label>
          <span
            data-testid="prompt-injection-byte-counter"
            aria-live="polite"
            class="font-mono text-xs tabular-nums"
            :class="byteCounterClass"
          >
            {{
              t('admin.groups.promptInjection.byteCount', {
                used: byteLength,
                max: PROMPT_INJECTION_MAX_BYTES
              })
            }}
          </span>
        </div>
        <textarea
          :id="`${idPrefix}-content`"
          data-testid="prompt-injection-content"
          :value="content"
          rows="5"
          class="input min-h-[7.5rem] resize-y font-mono text-xs leading-relaxed"
          :class="
            activeError
              ? 'border-red-500 focus:border-red-500 focus:ring-red-500/30 dark:border-red-500'
              : ''
          "
          :placeholder="t('admin.groups.promptInjection.contentPlaceholder')"
          :aria-invalid="Boolean(activeError)"
          :aria-describedby="
            activeError ? `${idPrefix}-content-error` : `${idPrefix}-compat-note`
          "
          @input="onContentInput"
          @blur="touched = true"
        ></textarea>
        <p
          v-if="activeError"
          :id="`${idPrefix}-content-error`"
          data-testid="prompt-injection-error"
          class="mt-1.5 text-xs text-red-600 dark:text-red-400"
          role="alert"
        >
          {{ activeErrorMessage }}
        </p>
      </div>

      <div
        :id="`${idPrefix}-compat-note`"
        class="flex items-start gap-2 rounded-md bg-gray-100/80 px-2.5 py-2 text-xs text-gray-600 dark:bg-dark-700/60 dark:text-gray-300"
      >
        <Icon
          name="infoCircle"
          size="sm"
          class="mt-0.5 shrink-0 text-gray-400 dark:text-gray-400"
        />
        <span>{{ t('admin.groups.promptInjection.compatibilityNote') }}</span>
      </div>
    </div>

    <div v-else-if="hasDraft || isOverByteLimit" class="mt-2 space-y-1">
      <p
        v-if="hasDraft"
        data-testid="prompt-injection-draft-hint"
        class="text-xs text-gray-500 dark:text-gray-400"
      >
        {{ t('admin.groups.promptInjection.disabledWithDraftHint') }}
      </p>
      <p
        v-if="isOverByteLimit"
        data-testid="prompt-injection-error"
        class="text-xs text-red-600 dark:text-red-400"
        role="alert"
      >
        {{
          t('admin.groups.promptInjection.errors.contentTooLong', {
            max: PROMPT_INJECTION_MAX_BYTES
          })
        }}
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PromptInjectionMode } from '@/types'
import Icon from '@/components/icons/Icon.vue'
import Select from '@/components/common/Select.vue'
import Toggle from '@/components/common/Toggle.vue'
import {
  PROMPT_INJECTION_MAX_BYTES,
  getUtf8ByteLength,
  normalizePromptInjectionMode,
  validatePromptInjection,
  type PromptInjectionValidationError
} from '@/views/admin/groupsPromptInjection'

const WARN_THRESHOLD_BYTES = Math.floor(PROMPT_INJECTION_MAX_BYTES * 0.9)

const props = defineProps<{
  idPrefix: string
  enabled: boolean
  mode: PromptInjectionMode
  content: string
}>()

const emit = defineEmits<{
  (event: 'update:enabled', value: boolean): void
  (event: 'update:mode', value: PromptInjectionMode): void
  (event: 'update:content', value: string): void
}>()

const { t } = useI18n()
const showValidation = ref(false)
const touched = ref(false)

const normalizedMode = computed(() => normalizePromptInjectionMode(props.mode))
const byteLength = computed(() => getUtf8ByteLength(props.content))
const isOverByteLimit = computed(() => byteLength.value > PROMPT_INJECTION_MAX_BYTES)
const hasDraft = computed(() => props.content.trim().length > 0)

const validationError = computed<PromptInjectionValidationError | null>(() =>
  validatePromptInjection(props.enabled, props.content)
)

const activeError = computed<PromptInjectionValidationError | null>(() => {
  if (validationError.value === 'contentTooLong') {
    return 'contentTooLong'
  }
  if (validationError.value === 'contentRequired' && (showValidation.value || touched.value)) {
    return 'contentRequired'
  }
  return null
})

const activeErrorMessage = computed(() => {
  if (activeError.value === 'contentTooLong') {
    return t('admin.groups.promptInjection.errors.contentTooLong', {
      max: PROMPT_INJECTION_MAX_BYTES
    })
  }
  if (activeError.value === 'contentRequired') {
    return t('admin.groups.promptInjection.errors.contentRequired')
  }
  return ''
})

const byteCounterClass = computed(() => {
  if (isOverByteLimit.value) {
    return 'font-medium text-red-600 dark:text-red-400'
  }
  if (byteLength.value >= WARN_THRESHOLD_BYTES) {
    return 'font-medium text-amber-600 dark:text-amber-400'
  }
  return 'text-gray-500 dark:text-gray-400'
})

const modeOptions = computed(() => [
  {
    value: 'system_prepend',
    label: t('admin.groups.promptInjection.modes.system_prepend')
  },
  {
    value: 'system_append',
    label: t('admin.groups.promptInjection.modes.system_append')
  },
  {
    value: 'user_prepend',
    label: t('admin.groups.promptInjection.modes.user_prepend')
  },
  {
    value: 'user_append',
    label: t('admin.groups.promptInjection.modes.user_append')
  }
])

const activeModeHint = computed(() => {
  switch (normalizedMode.value) {
    case 'system_append':
      return t('admin.groups.promptInjection.modeHints.system_append')
    case 'user_prepend':
      return t('admin.groups.promptInjection.modeHints.user_prepend')
    case 'user_append':
      return t('admin.groups.promptInjection.modeHints.user_append')
    case 'system_prepend':
    default:
      return t('admin.groups.promptInjection.modeHints.system_prepend')
  }
})

const onToggle = (value: boolean) => {
  emit('update:enabled', value)
  if (!value) {
    showValidation.value = false
    touched.value = false
  }
}

const onModeChange = (value: string | number | boolean | null) => {
  emit('update:mode', normalizePromptInjectionMode(value))
}

const onContentInput = (event: Event) => {
  const target = event.target as HTMLTextAreaElement | null
  emit('update:content', target?.value ?? '')
}

const validate = (): boolean => {
  showValidation.value = true
  return validationError.value === null
}

const resetValidation = () => {
  showValidation.value = false
  touched.value = false
}

defineExpose({ validate, resetValidation })
</script>
