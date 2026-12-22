export type RecordRow = {
  id: string
  name: string
  epoch: number
  revision: number
  status: string
  created: string
  until: number
  flag: boolean
  appeal: boolean
  reset: boolean
  mfa: boolean
  password: boolean
}
export type Detail = RecordRow & {
  last?: string
  failures: number
  appeal_text: string
  active_count: number
  burst: boolean
  changed_device: boolean
  changed_network: boolean
}
export const endpoint = (app: string) => '/apps/' + encodeURIComponent(app) + '/operations'
const actions = [
  'disable',
  'enable',
  'flag',
  'clear_flag',
  'signout',
  'reset_password',
  'appeal',
  'reject_appeal',
] as const
export type Command = (typeof actions)[number]
export function isCommand(value: unknown): value is Command {
  return typeof value === 'string' && actions.some((key) => key === value)
}
