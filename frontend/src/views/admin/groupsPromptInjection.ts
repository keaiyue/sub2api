import type { PromptInjectionMode } from '@/types'

export const PROMPT_INJECTION_MAX_BYTES = 65536
export const DEFAULT_PROMPT_INJECTION_MODE: PromptInjectionMode = 'system_prepend'

export const PROMPT_INJECTION_MODES: readonly PromptInjectionMode[] = [
  'system_prepend',
  'system_append',
  'user_prepend',
  'user_append'
]

export type PromptInjectionValidationError = 'contentRequired' | 'contentTooLong'

const utf8Encoder = new TextEncoder()

export function getUtf8ByteLength(value: string): number {
  return utf8Encoder.encode(value).length
}

export function isPromptInjectionMode(value: unknown): value is PromptInjectionMode {
  return (
    typeof value === 'string' &&
    (PROMPT_INJECTION_MODES as readonly string[]).includes(value)
  )
}

export function normalizePromptInjectionMode(value: unknown): PromptInjectionMode {
  return isPromptInjectionMode(value) ? value : DEFAULT_PROMPT_INJECTION_MODE
}

export function validatePromptInjection(
  enabled: boolean,
  content: string
): PromptInjectionValidationError | null {
  if (getUtf8ByteLength(content) > PROMPT_INJECTION_MAX_BYTES) {
    return 'contentTooLong'
  }
  if (enabled && content.trim().length === 0) {
    return 'contentRequired'
  }
  return null
}
