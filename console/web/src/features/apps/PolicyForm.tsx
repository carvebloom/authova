import { useRef, useState, type FormEvent } from 'react'
import * as api from '../../api/endpoints'
import { ApiError } from '../../api/client'
import type { AuthenticationConfig, AuthenticationPolicy } from '../../api/types'
import { useProtection } from '../../app/protectionState'
import { Button } from '../../shared/components/Button'
import { TextAreaField } from '../../shared/components/Field'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { OutcomeUnknownNotice } from '../../shared/components/OutcomeUnknownNotice'
import {
  POLICY_FIELDS,
  METHOD_KEYS,
  REGISTRATION_KEYS,
  FIELD_BY_KEY,
  readinessOf,
} from './loginFields'
import { MethodSummaryRow, ReadinessItems } from './loginReadiness'

export function PolicyForm({
  appId,
  initial,
  activeCount,
  connectionsError,
  onRetryConnections,
}: {
  appId: string
  initial: AuthenticationConfig
  activeCount: number | null
  connectionsError: ApiError | null
  onRetryConnections: () => void
}) {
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

  const reloadAction = (
    <Button
      type="button"
      size="sm"
      onClick={reloadCurrent}
      loading={reloading}
      disabled={submitting}
    >
      重新加载最新策略
    </Button>
  )

  const renderToggle = (key: keyof AuthenticationPolicy) => {
    const field = FIELD_BY_KEY.get(key)!
    const otpChannelMissing =
      (field.key === 'email_otp_enabled' && !current.email_otp_configured) ||
      (field.key === 'phone_otp_enabled' && !current.phone_otp_configured) ||
      (field.key === 'passkey_enabled' && !current.passkey_available)
    const labelId = `policy-${field.key}-label`
    const hintId = `policy-${field.key}-hint`
    return (
      <div className="setting-row" key={field.key}>
        <div className="setting-text">
          <span className="setting-label" id={labelId}>
            {field.label}
            {otpChannelMissing && policy[field.key] ? (
              <span className="badge badge-warn">
                {field.key === 'passkey_enabled' ? '域名未就绪' : '通道未配置'}
              </span>
            ) : null}
          </span>
          <span className="setting-hint" id={hintId}>
            {field.hint}
          </span>
          {field.key === 'federation_enabled' ? (
            <span className="setting-hint">
              {policy.federation_enabled && activeCount === 0
                ? '当前没有已启用的连接，登录页不会展示第三方入口。'
                : null}
              <a href={`#/apps/${appId}/connections`}>管理连接</a>
            </span>
          ) : null}
        </div>
        <input
          type="checkbox"
          className="switch"
          aria-labelledby={labelId}
          aria-describedby={hintId}
          checked={policy[field.key]}
          onChange={(e) => setPolicy({ ...policy, [field.key]: e.target.checked })}
        />
      </div>
    )
  }

  return (
    <>
      {notice ? (
        <div className="notice notice-ok" role="status">
          <div className="notice-body">
            <p className="notice-title">{notice}</p>
          </div>
        </div>
      ) : null}
      {unknown ? (
        <OutcomeUnknownNotice
          error={unknown}
          detail="该策略更新可能已在服务端生效。请点击「重新加载最新策略」读回权威状态后再重新编辑；核对前表单保持冻结，避免覆盖并发修改。"
          action={reloadAction}
        />
      ) : null}
      {stale ? (
        <div className="notice notice-warn" role="alert">
          <div className="notice-body">
            <p className="notice-title">配置版本已过期（409 冲突）</p>
            <p className="notice-detail">
              登录策略刚被其他操作修改。请点击「重新加载最新策略」获取最新版本，确认当前内容后再重新提交；系统不会自动重试。
            </p>
          </div>
          {reloadAction}
        </div>
      ) : null}
      {formError ? <ErrorNotice error={formError} /> : null}

      <div className="method-summary">
        <MethodSummaryRow
          label="当前配置"
          policy={current.policy}
          readiness={readiness}
          activeConnections={activeCount}
        />
        {changed ? (
          <MethodSummaryRow
            label="未保存草稿"
            policy={policy}
            readiness={readiness}
            activeConnections={activeCount}
          />
        ) : null}
      </div>

      {allMethodsOff ? (
        <div className="notice notice-warn authconfig-warning" role="alert">
          <div className="notice-body">
            <p className="notice-title">
              {currentAllOff ? '当前配置已关闭全部登录方式' : '草稿将关闭全部登录方式'}
            </p>
            <p className="notice-detail">
              终端用户无法通过任何方式登录（维护窗口期可这样配置）。系统管理客户端的密码 + MFA
              登录不受此策略影响，始终可用。
            </p>
          </div>
        </div>
      ) : noUsableMethod ? (
        <div className="notice notice-warn authconfig-warning" role="alert">
          <div className="notice-body">
            <p className="notice-title">
              {changed ? '保存后没有可用的登录方式' : '当前配置没有可用的登录方式'}
            </p>
            <p className="notice-detail">
              已开启的方式当前不可用：{unusableReasons.join('；')}
              。请开启可用方式或补齐对应配置；实际可用性以服务端为准。
            </p>
          </div>
        </div>
      ) : null}
      {policy.federation_enabled && connectionsError ? (
        <p className="field-hint">
          连接列表暂时无法读取，第三方登录的实际可用性以「连接」页与服务端为准。
          <button type="button" className="btn btn-ghost btn-sm" onClick={onRetryConnections}>
            重试读取连接
          </button>
        </p>
      ) : null}

      <form className="form section-gap" onSubmit={handleSubmit} noValidate aria-label="登录策略">
        <fieldset className="submission-fields" disabled={submitting || frozen || reloading}>
          <div className="settings-group">
            <div className="settings-group-head">
              <p className="settings-group-title">登录方式</p>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={applyThirdPartyOnlyPreset}
                title="只修改本页草稿：关闭密码与验证码登录、开启第三方登录；注册开关保持不变，保存仍需填写原因"
              >
                仅第三方登录
              </Button>
            </div>
            <div className="setting-rows">{METHOD_KEYS.map(renderToggle)}</div>
          </div>
          <div className="settings-group">
            <div className="settings-group-head">
              <p className="settings-group-title">新用户注册</p>
            </div>
            <div className="setting-rows">{REGISTRATION_KEYS.map(renderToggle)}</div>
          </div>
          <TextAreaField
            label="操作原因"
            value={reason}
            onChange={(e) => {
              setReason(e.target.value)
              if (fieldError) setFieldError(null)
            }}
            error={fieldError ?? undefined}
            hint="将随请求一并记录到审计日志"
            rows={2}
            required
          />
          {!changed ? (
            <p className="field-hint">修改任一开关后才能保存；保存将完整提交全部七项。</p>
          ) : null}
          <div className="form-footer">
            {frozen ? null : reloadAction}
            <Button
              type="submit"
              variant="primary"
              loading={submitting}
              disabled={frozen || !changed}
            >
              保存登录策略
            </Button>
          </div>
        </fieldset>
      </form>

      <details className="settings-details">
        <summary>部署就绪状态（只读）</summary>
        <dl className="detail-grid">
          <ReadinessItems config={current} />
        </dl>
        <p className="field-hint">
          就绪仅表示部署配置存在（如短信所需的 AUTHOVA_SMS_URL/TOKEN
          已设置），不代表供应商通道已验通；与上方登录策略相互独立。策略仅约束本应用终端用户，由服务端强制执行，界面不提供绕过。
        </p>
      </details>
    </>
  )
}
