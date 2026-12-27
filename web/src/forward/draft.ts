import type { ForwardConfig } from '@/api'

/** 表单里可以改的几项。 */
export type ForwardDraft = Pick<ForwardConfig, 'name' | 'protocol' | 'target' | 'port'>

export const draftOf = (f?: ForwardDraft): ForwardDraft => ({ name: f?.name ?? '', protocol: f?.protocol ?? 'tcp', target: f?.target ?? '', port: f?.port ?? 0 })
