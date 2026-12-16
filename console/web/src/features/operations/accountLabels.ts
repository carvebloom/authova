import type { Command } from '../../api/accountTypes'
export type Reload = () => Promise<unknown>
export const commands: Record<Command, string> = {
  disable: '封禁',
  enable: '解除封禁',
  flag: '标记风险',
  clear_flag: '解除标记',
  signout: '强制全部下线',
  reset_password: '要求重置密码',
  appeal: '登记申诉',
  reject_appeal: '驳回申诉',
}
