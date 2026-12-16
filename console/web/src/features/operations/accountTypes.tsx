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
  member?: { organization: string; role: string; status: string }
  projects?: { id: string; name: string; status: string }[]
  more_devices: boolean
  more_projects: boolean
}
export const commands = {
  disable: '封禁',
  enable: '解除封禁',
  flag: '标记风险',
  clear_flag: '解除标记',
  signout: '强制全部下线',
  reset_password: '要求重置密码',
  appeal: '登记申诉',
  reject_appeal: '驳回申诉',
}
export type Command = keyof typeof commands
export const endpoint = (app: string) => '/apps/' + encodeURIComponent(app) + '/operations'
export type Reload = () => Promise<unknown>
