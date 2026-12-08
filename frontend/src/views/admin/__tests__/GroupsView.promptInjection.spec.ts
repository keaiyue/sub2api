import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { AdminGroup } from '@/types'
import GroupsView from '@/views/admin/GroupsView.vue'

const {
  listGroups,
  createGroup,
  updateGroup,
  getModelAllowlistCandidates,
  getUsageSummary,
  getCapacitySummary,
  getLiveCapability,
  showError,
  showSuccess,
  authState
} = vi.hoisted(() => ({
  listGroups: vi.fn(),
  createGroup: vi.fn(),
  updateGroup: vi.fn(),
  getModelAllowlistCandidates: vi.fn(),
  getUsageSummary: vi.fn(),
  getCapacitySummary: vi.fn(),
  getLiveCapability: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
  authState: { isSimpleMode: false }
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    groups: {
      list: listGroups,
      getAll: vi.fn(),
      getModelAllowlistCandidates,
      getUsageSummary,
      getCapacitySummary,
      getLiveCapability,
      create: createGroup,
      update: updateGroup,
      delete: vi.fn(),
      duplicate: vi.fn(),
      updateSortOrder: vi.fn()
    },
    accounts: {
      list: vi.fn(),
      getById: vi.fn()
    }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError,
    showSuccess
  })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authState
}))

vi.mock('@/stores/onboarding', () => ({
  useOnboardingStore: () => ({
    isCurrentStep: vi.fn(() => false),
    nextStep: vi.fn()
  })
}))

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

const makeGroup = (overrides: Partial<AdminGroup> = {}): AdminGroup => ({
  id: 11,
  name: 'Claude Primary',
  description: null,
  platform: 'anthropic',
  rate_multiplier: 1,
  rpm_limit: 0,
  is_exclusive: false,
  status: 'active',
  subscription_type: 'standard',
  daily_limit_usd: null,
  weekly_limit_usd: null,
  monthly_limit_usd: null,
  long_context_pricing_enabled: true,
  force_openai_fast: false,
  force_openai_ultrafast: false,
  free_openai_fast: false,
  model_pricing: [],
  profit_control_enabled: false,
  profit_min_margin: 0,
  profit_safety_buffer: 0,
  allow_image_generation: false,
  allow_batch_image_generation: false,
  image_count_billing: false,
  image_rate_independent: false,
  image_rate_multiplier: 1,
  batch_image_discount_multiplier: 0.5,
  batch_image_hold_multiplier: 0.6,
  image_price_1k: null,
  image_price_2k: null,
  image_price_4k: null,
  video_rate_independent: false,
  video_rate_multiplier: 1,
  video_price_480p: null,
  video_price_720p: null,
  video_price_1080p: null,
  web_search_price_per_call: null,
  search_price_per_1k: null,
  audio_realtime_price_per_min: null,
  audio_tts_price_per_million_chars: null,
  audio_stt_price_per_hour: null,
  peak_rate_enabled: false,
  peak_start: '',
  peak_end: '',
  peak_rate_multiplier: 1,
  claude_code_only: false,
  fallback_group_id: null,
  fallback_group_id_on_invalid_request: null,
  allow_messages_dispatch: false,
  allow_live: false,
  require_oauth_only: false,
  require_privacy_set: false,
  created_at: '2026-09-05T00:00:00Z',
  updated_at: '2026-09-05T00:00:00Z',
  model_routing: null,
  model_routing_enabled: false,
  mcp_xml_inject: true,
  prompt_injection_enabled: true,
  prompt_injection_mode: 'system_append',
  prompt_injection_content: 'Always verify facts.',
  supported_model_scopes: [],
  account_count: 1,
  active_account_count: 1,
  rate_limited_account_count: 0,
  sort_order: 1,
  ...overrides
})

const AppLayoutStub = defineComponent({ template: '<main><slot /></main>' })
const TablePageLayoutStub = defineComponent({
  template: '<section><slot name="filters" /><slot name="table" /><slot name="pagination" /></section>'
})
const DataTableStub = defineComponent({
  props: { data: { type: Array, default: () => [] } },
  template:
    '<div><div v-for="row in data" :key="row.id" :data-row-id="row.id"><slot name="cell-name" :value="row.name" :row="row" /><slot name="cell-actions" :row="row" /></div></div>'
})
const BaseDialogStub = defineComponent({
  props: { show: { type: Boolean, default: false } },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>'
})
const SelectStub = defineComponent({
  props: {
    modelValue: { type: [String, Number, Boolean], default: '' },
    options: { type: Array, default: () => [] },
    id: { type: String, default: undefined }
  },
  emits: ['update:modelValue', 'change'],
  template:
    '<select :id="id" :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value); $emit(\'change\', $event.target.value)"><option v-for="opt in options" :key="opt.value" :value="opt.value">{{ opt.label }}</option></select>'
})

const ReasoningEffortPolicyFieldsStub = defineComponent({
  setup(_props, { expose }) {
    expose({ validate: () => true, resetValidation: () => undefined })
    return () => null
  }
})

const mountView = (simpleMode = false) => {
  authState.isSimpleMode = simpleMode
  return mount(GroupsView, {
    global: {
      plugins: [createPinia()],
      stubs: {
        AppLayout: AppLayoutStub,
        TablePageLayout: TablePageLayoutStub,
        DataTable: DataTableStub,
        Pagination: true,
        BaseDialog: BaseDialogStub,
        ConfirmDialog: true,
        EmptyState: true,
        Select: SelectStub,
        PlatformIcon: true,
        Icon: true,
        HelpTooltip: true,
        GroupCapacityBadge: true,
        GroupRateMultipliersModal: true,
        GroupRPMOverridesModal: true,
        ReasoningEffortPolicyFields: ReasoningEffortPolicyFieldsStub,
        CodexManifestAccountsField: true,
        PricingEntryCard: true,
        VueDraggable: true
      }
    }
  })
}

describe('GroupsView prompt injection', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getModelAllowlistCandidates.mockResolvedValue([])
    getUsageSummary.mockResolvedValue([])
    getCapacitySummary.mockResolvedValue([])
    getLiveCapability.mockResolvedValue({ supported: true })
    createGroup.mockResolvedValue(makeGroup())
    updateGroup.mockResolvedValue(makeGroup())
  })

  it('renders prompt badge only for groups with prompt_injection_enabled', async () => {
    listGroups.mockResolvedValue({
      items: [
        makeGroup({ id: 1, name: 'With Prompt', prompt_injection_enabled: true }),
        makeGroup({ id: 2, name: 'Without Prompt', prompt_injection_enabled: false })
      ],
      total: 2,
      page: 1,
      page_size: 20,
      pages: 1
    })

    const wrapper = mountView()
    await flushPromises()

    expect(
      wrapper.find('[data-row-id="1"] [data-testid="group-prompt-injection-badge"]').exists()
    ).toBe(true)
    expect(
      wrapper.find('[data-row-id="2"] [data-testid="group-prompt-injection-badge"]').exists()
    ).toBe(false)
  })

  it('blocks create submit when enabled with blank content and submits valid prompt injection fields', async () => {
    listGroups.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20, pages: 0 })

    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-tour="groups-create-btn"]').trigger('click')
    await flushPromises()

    await wrapper.find('[data-tour="group-form-name"]').setValue('Injected Group')
    await wrapper.find('[data-testid="prompt-injection-toggle"]').trigger('click')
    await flushPromises()

    await wrapper.find('#create-group-form').trigger('submit')
    await flushPromises()

    expect(createGroup).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledWith('admin.groups.promptInjection.errors.contentRequired')
    expect(wrapper.find('[data-testid="prompt-injection-error"]').exists()).toBe(true)

    await wrapper.find('[data-testid="prompt-injection-mode"]').setValue('user_prepend')
    await wrapper.find('[data-testid="prompt-injection-content"]').setValue('  Keep exact spaces  ')
    await wrapper.find('#create-group-form').trigger('submit')
    await flushPromises()

    expect(createGroup).toHaveBeenCalledTimes(1)
    expect(createGroup.mock.calls[0][0]).toMatchObject({
      name: 'Injected Group',
      prompt_injection_enabled: true,
      prompt_injection_mode: 'user_prepend',
      prompt_injection_content: '  Keep exact spaces  '
    })
  })

  it('populates edit modal, preserves draft text when disabled, and submits fields in simple mode', async () => {
    const existing = makeGroup({
      id: 77,
      prompt_injection_enabled: true,
      prompt_injection_mode: 'system_append',
      prompt_injection_content: 'Saved system prompt'
    })
    listGroups.mockResolvedValue({
      items: [existing],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1
    })

    const wrapper = mountView(true)
    await flushPromises()

    const editBtn = wrapper
      .find('[data-row-id="77"]')
      .findAll('button')
      .find((btn) => btn.text().includes('common.edit'))
    await editBtn!.trigger('click')
    await flushPromises()

    const textarea = wrapper.find('[data-testid="prompt-injection-content"]')
    expect((textarea.element as HTMLTextAreaElement).value).toBe('Saved system prompt')

    // Disable without wiping draft text
    await wrapper.find('[data-testid="prompt-injection-toggle"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="prompt-injection-draft-hint"]').exists()).toBe(true)

    await wrapper.find('#edit-group-form').trigger('submit')
    await flushPromises()

    expect(updateGroup).toHaveBeenCalledWith(77, {
      name: 'Claude Primary',
      description: '',
      i18n: {},
      prompt_injection_enabled: false,
      prompt_injection_mode: 'system_append',
      prompt_injection_content: 'Saved system prompt'
    })
  })
})
