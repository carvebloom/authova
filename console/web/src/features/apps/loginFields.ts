import type { AuthenticationConfig, AuthenticationPolicy } from '../../api/types'

/**
 * 登录策略七个开关的展示元信息（契约 AuthenticationPolicy，PATCH 须完整提交）。
 * 语义边界：
 * - registration_enabled 关闭 = 拒绝一切新用户注册；
 * - external_registration_enabled 在其之上额外约束第三方身份源首次登录是否自动创建用户；
 * - OTP 开关是“OTP 登录”开关，不代表投递通道已配置，也不代表邮箱/手机号已验证；
 * - passkey_enabled 仅对已在验证地址后注册 Passkey 的用户可用，不替代应用可要求的 TOTP。
 */
export const POLICY_FIELDS: ReadonlyArray<{
  key: keyof AuthenticationPolicy
  label: string
  hint: string
}> = [
  {
    key: 'registration_enabled',
    label: '允许新用户注册',
    hint: '关闭后拒绝一切新用户注册，包括第三方首次登录的自动创建。',
  },
  {
    key: 'password_login_enabled',
    label: '密码登录',
    hint: '系统管理客户端的密码 + MFA 登录不受此策略影响，始终可用。',
  },
  {
    key: 'email_otp_enabled',
    label: '邮箱验证码登录',
    hint: '需部署邮件投递通道；不代表用户邮箱已验证。',
  },
  {
    key: 'phone_otp_enabled',
    label: '短信验证码登录',
    hint: '需部署短信投递通道；不代表用户手机号已验证。',
  },
  {
    key: 'federation_enabled',
    label: '第三方登录',
    hint: '通过「连接」中已启用的身份源（微信、支付宝等）登录。',
  },
  {
    key: 'passkey_enabled',
    label: 'Passkey 登录',
    hint: '仅已注册 Passkey 的用户可用；注册入口在验证地址后的设置流程与账号安全页。不替代应用可要求的 TOTP 二次验证。',
  },
  {
    key: 'external_registration_enabled',
    label: '第三方首次登录创建用户',
    hint: '需先允许新用户注册；关闭后仅已绑定该连接的用户可登录，同邮箱的已有账号不会自动关联。',
  },
]

/** 登录方式五项（可独立开关）；注册两项单独分组，与登录方式、部署就绪状态分开陈述 */
export const METHOD_KEYS: ReadonlyArray<keyof AuthenticationPolicy> = [
  'password_login_enabled',
  'email_otp_enabled',
  'phone_otp_enabled',
  'federation_enabled',
  'passkey_enabled',
]
export const REGISTRATION_KEYS: ReadonlyArray<keyof AuthenticationPolicy> = [
  'registration_enabled',
  'external_registration_enabled',
]
export const FIELD_BY_KEY = new Map(POLICY_FIELDS.map((field) => [field.key, field]))

export function policyLabel(value: boolean): string {
  return value ? '已启用' : '未启用'
}

/** 部署就绪状态（只读）：就绪仅表示部署配置存在，不代表供应商通道已验通 */
export interface Readiness {
  password_login: boolean
  email_otp_configured: boolean
  phone_otp_configured: boolean
  passkey_available: boolean
}

export function readinessOf(config: AuthenticationConfig): Readiness {
  return {
    password_login: config.password_login,
    email_otp_configured: config.email_otp_configured,
    phone_otp_configured: config.phone_otp_configured,
    passkey_available: config.passkey_available,
  }
}

interface MethodChip {
  key: string
  label: string
  tone: 'accent' | 'warn'
}

/**
 * 方式摘要徽章：陈述「已配置的策略」，并就部署缺失如实降级（通道未配置/部署未启用）；
 * 不声称供应商通道已验通。第三方登录附带按 App 作用域真实读回的已启用连接数；
 * activeConnections 为 null 表示读取未知（加载中/失败/响应形状不符），不编造计数。
 */
export function methodChips(
  policy: AuthenticationPolicy,
  readiness: Readiness,
  activeConnections: number | null,
): MethodChip[] {
  const chips: MethodChip[] = []
  if (policy.password_login_enabled)
    chips.push(
      readiness.password_login
        ? { key: 'password', label: '密码登录', tone: 'accent' }
        : { key: 'password', label: '密码登录 · 部署未启用', tone: 'warn' },
    )
  if (policy.email_otp_enabled)
    chips.push(
      readiness.email_otp_configured
        ? { key: 'email-otp', label: '邮箱验证码', tone: 'accent' }
        : { key: 'email-otp', label: '邮箱验证码 · 通道未配置', tone: 'warn' },
    )
  if (policy.phone_otp_enabled)
    chips.push(
      readiness.phone_otp_configured
        ? { key: 'phone-otp', label: '短信验证码', tone: 'accent' }
        : { key: 'phone-otp', label: '短信验证码 · 通道未配置', tone: 'warn' },
    )
  if (policy.federation_enabled) {
    chips.push({
      key: 'federation',
      label:
        activeConnections === null
          ? '第三方登录'
          : activeConnections > 0
            ? `第三方登录 · ${activeConnections} 个已启用连接`
            : '第三方登录 · 无已启用连接',
      tone: activeConnections === 0 ? 'warn' : 'accent',
    })
  }
  // Passkey 无部署就绪标志：开启即提供入口，但仅已注册用户可用，摘要不外推可用性
  if (policy.passkey_enabled)
    chips.push({
      key: 'passkey',
      label: readiness.passkey_available ? 'Passkey' : 'Passkey · 域名未就绪',
      tone: readiness.passkey_available ? 'accent' : 'warn',
    })
  return chips
}
