import { useRef, useState, type FormEvent } from 'react'
import * as api from '../../api/endpoints'
import { ApiError } from '../../api/client'
import type { AuthenticationConfig, AuthenticationPolicy } from '../../api/types'
import { useProtection } from '../../app/protectionState'
import { POLICY_FIELDS, readinessOf } from './loginFields'

export function useLoginPolicy(
  appId: string,
  initial: AuthenticationConfig,
  activeCount: number | null,
) {
  // current：本地权威快照（最近一次 GET/PATCH 成功响应）；409/未知结果以读回为准 rebase
  const [current, setCurrent] = useState(initial)
  const [policy, setPolicy] = useState<AuthenticationPolicy>({ ...initial.policy })
  const [reason, setReason] = useState('')
  const [fieldError, setFieldError] = useState<string | null>(null)
  const [formError, setFormError] = useState<ApiError | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [stale, setStale] = useState(false)
  const [unknown, setUnknown] = useState<ApiError | null>(null)
  const [reloading, setReloading] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const submission = useRef(false)

  const changed = POLICY_FIELDS.some((field) => policy[field.key] !== current.policy[field.key])
  const frozen = stale || unknown !== null
  useProtection(submitting || reloading || frozen)

  const readiness = readinessOf(current)

  // 草稿态推导（仅陈述，不拦截）。「潜在可用」尊重部署标志与未知读取：
  // 部署未启用的密码登录、通道未配置的 OTP 不算可用；连接计数未知时不据此判不可用。
  const allMethodsOff =
    !policy.password_login_enabled &&
    !policy.email_otp_enabled &&
    !policy.phone_otp_enabled &&
    !policy.federation_enabled &&
    !policy.passkey_enabled
  const currentAllOff =
    !current.policy.password_login_enabled &&
    !current.policy.email_otp_enabled &&
    !current.policy.phone_otp_enabled &&
    !current.policy.federation_enabled &&
    !current.policy.passkey_enabled
  const unusableReasons: string[] = []
  if (policy.passkey_enabled && !current.passkey_available)
    unusableReasons.push('Passkey（域名未就绪）')
  if (policy.password_login_enabled && !current.password_login)
    unusableReasons.push('密码登录（部署未启用）')
  if (policy.email_otp_enabled && !current.email_otp_configured)
    unusableReasons.push('邮箱验证码（邮件通道未配置）')
  if (policy.phone_otp_enabled && !current.phone_otp_configured)
    unusableReasons.push('短信验证码（短信通道未配置）')
  if (policy.federation_enabled && activeCount === 0)
    unusableReasons.push('第三方登录（无已启用连接）')
  const hasUsableMethod =
    (policy.passkey_enabled && current.passkey_available) ||
    (policy.password_login_enabled && current.password_login) ||
    (policy.email_otp_enabled && current.email_otp_configured) ||
    (policy.phone_otp_enabled && current.phone_otp_configured) ||
    (policy.federation_enabled && (activeCount === null || activeCount > 0))
  const noUsableMethod = !allMethodsOff && !hasUsableMethod

  /** 「仅第三方登录」本地预设：只改草稿（零网络请求），注册两项保持不变，原因仍必填 */
  const applyThirdPartyOnlyPreset = () => {
    setPolicy((prev) => ({
      ...prev,
      passkey_enabled: false,
      password_login_enabled: false,
      email_otp_enabled: false,
      phone_otp_enabled: false,
      federation_enabled: true,
    }))
  }

  const reloadCurrent = async () => {
    if (submission.current) return
    submission.current = true
    setReloading(true)
    setFormError(null)
    try {
      const fresh = await api.getAuthenticationConfig(appId)
      setCurrent(fresh)
      setPolicy({ ...fresh.policy })
      setReason('')
      setFieldError(null)
      setStale(false)
      setUnknown(null)
    } catch (err) {
      setFormError(err instanceof ApiError ? err : new ApiError({ status: 0, detail: String(err) }))
    } finally {
      submission.current = false
      setReloading(false)
    }
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (submission.current || frozen || !changed || submitting || reloading) return
    const trimmed = reason.trim()
    if (!trimmed) {
      setFieldError('请填写操作原因')
      return
    }
    setFieldError(null)
    setFormError(null)
    setNotice(null)
    // 捕获提交时的版本与完整策略：服务端以 config_version 做乐观锁
    const body = { policy: { ...policy }, config_version: current.config_version, reason: trimmed }
    submission.current = true
    setSubmitting(true)
    try {
      const updated = await api.updateAuthenticationPolicy(appId, body)
      setCurrent(updated)
      setPolicy({ ...updated.policy })
      setReason('')
      setNotice(`登录策略已更新（配置版本 ${updated.config_version}）。`)
    } catch (err) {
      const apiErr =
        err instanceof ApiError ? err : new ApiError({ status: 0, detail: String(err) })
      if (apiErr.status === 409) {
        setStale(true)
      } else if (apiErr.isOutcomeUnknown) {
        setUnknown(apiErr)
      } else {
        setFormError(apiErr)
      }
    } finally {
      submission.current = false
      setSubmitting(false)
    }
  }

  return {
    current,
    policy,
    setPolicy,
    reason,
    setReason,
    fieldError,
    setFieldError,
    formError,
    notice,
    stale,
    unknown,
    reloading,
    submitting,
    changed,
    frozen,
    readiness,
    allMethodsOff,
    currentAllOff,
    unusableReasons,
    noUsableMethod,
    applyThirdPartyOnlyPreset,
    reloadCurrent,
    handleSubmit,
  }
}
