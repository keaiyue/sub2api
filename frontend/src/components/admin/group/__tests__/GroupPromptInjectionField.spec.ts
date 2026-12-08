import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'

import GroupPromptInjectionField from '../GroupPromptInjectionField.vue'
import type { PromptInjectionMode } from '@/types'
import {
  DEFAULT_PROMPT_INJECTION_MODE,
  PROMPT_INJECTION_MAX_BYTES,
  getUtf8ByteLength,
  normalizePromptInjectionMode,
  validatePromptInjection
} from '@/views/admin/groupsPromptInjection'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params ? `${key}:${JSON.stringify(params)}` : key
    })
  }
})

const mountField = (
  overrides: Partial<{
    enabled: boolean
    mode: PromptInjectionMode
    content: string
  }> = {}
) =>
  mount(GroupPromptInjectionField, {
    props: {
      idPrefix: 'test-prompt',
      enabled: false,
      mode: DEFAULT_PROMPT_INJECTION_MODE,
      content: '',
      ...overrides
    },
    global: {
      stubs: {
        Icon: { props: ['name'], template: '<i :data-icon="name" />' },
        Select: {
          props: ['modelValue', 'options', 'id'],
          emits: ['update:modelValue'],
          template:
            '<select :id="id" :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"><option v-for="opt in options" :key="opt.value" :value="opt.value">{{ opt.label }}</option></select>'
        }
      }
    }
  })

describe('groupsPromptInjection helpers', () => {
  it('measures multi-byte UTF-8 length accurately', () => {
    expect(getUtf8ByteLength('abc')).toBe(3)
    expect(getUtf8ByteLength('你好')).toBe(6)
    expect(getUtf8ByteLength('🚀')).toBe(4)
  })

  it('normalizes unknown modes to system_prepend', () => {
    expect(normalizePromptInjectionMode('system_append')).toBe('system_append')
    expect(normalizePromptInjectionMode('user_prepend')).toBe('user_prepend')
    expect(normalizePromptInjectionMode('user_append')).toBe('user_append')
    expect(normalizePromptInjectionMode('')).toBe('system_prepend')
    expect(normalizePromptInjectionMode('invalid')).toBe('system_prepend')
    expect(normalizePromptInjectionMode(undefined)).toBe('system_prepend')
  })

  it('validates enabled empty and UTF-8 byte cap', () => {
    expect(validatePromptInjection(false, '')).toBeNull()
    expect(validatePromptInjection(false, 'draft kept')).toBeNull()
    expect(validatePromptInjection(true, '   \n\t  ')).toBe('contentRequired')
    expect(validatePromptInjection(true, 'a'.repeat(PROMPT_INJECTION_MAX_BYTES))).toBeNull()
    expect(validatePromptInjection(true, 'a'.repeat(PROMPT_INJECTION_MAX_BYTES + 1))).toBe(
      'contentTooLong'
    )
    expect(validatePromptInjection(false, '你'.repeat(21846))).toBe('contentTooLong')
  })
})

describe('GroupPromptInjectionField', () => {
  it('hides mode/content controls while disabled and preserves draft notice', async () => {
    const wrapper = mountField({ enabled: false, content: 'Keep this draft' })

    expect(wrapper.find('[data-testid="prompt-injection-panel"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="prompt-injection-draft-hint"]').exists()).toBe(true)

    await wrapper.find('[data-testid="prompt-injection-toggle"]').trigger('click')
    expect(wrapper.emitted('update:enabled')).toEqual([[true]])
    expect(wrapper.emitted('update:content')).toBeUndefined()
  })

  it('reveals mode selector, textarea, UTF-8 byte counter, and mode hints when enabled', async () => {
    const wrapper = mountField({
      enabled: true,
      mode: 'system_append',
      content: '你好'
    })

    expect(wrapper.find('[data-testid="prompt-injection-panel"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="prompt-injection-byte-counter"]').text()).toContain(
      '"used":6'
    )
    expect(wrapper.find('[data-testid="prompt-injection-mode-hint"]').text()).toBe(
      'admin.groups.promptInjection.modeHints.system_append'
    )

    await wrapper.find('[data-testid="prompt-injection-mode"]').setValue('user_append')
    expect(wrapper.emitted('update:mode')).toEqual([['user_append']])

    await wrapper.find('[data-testid="prompt-injection-content"]').setValue('Updated prompt')
    expect(wrapper.emitted('update:content')).toEqual([['Updated prompt']])
  })

  it('shows inline validation error for blank enabled content on validate() and resets cleanly', async () => {
    const wrapper = mountField({ enabled: true, content: '   ' })

    expect(wrapper.find('[data-testid="prompt-injection-error"]').exists()).toBe(false)
    expect(wrapper.vm.validate()).toBe(false)
    await flushPromises()
    expect(wrapper.find('[data-testid="prompt-injection-error"]').text()).toBe(
      'admin.groups.promptInjection.errors.contentRequired'
    )

    wrapper.vm.resetValidation()
    await flushPromises()
    expect(wrapper.find('[data-testid="prompt-injection-error"]').exists()).toBe(false)
  })

  it('immediately displays inline error when UTF-8 byte limit is exceeded', () => {
    const wrapper = mountField({
      enabled: true,
      content: '你'.repeat(21846) // 65538 UTF-8 bytes
    })

    expect(wrapper.find('[data-testid="prompt-injection-error"]').text()).toContain(
      'admin.groups.promptInjection.errors.contentTooLong'
    )
    expect(wrapper.vm.validate()).toBe(false)
  })
})
