import { useProtection } from '../../app/protectionState'
import { useRef, useState, type FormEvent } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router-dom'
import * as api from '../../api/endpoints'
import { ApiError } from '../../api/client'
import { useSession } from '../session/useSession'
import { assignLocation } from '../../shared/utils/navigate'
import { Button } from '../../shared/components/Button'
import { PasswordField, TextField } from '../../shared/components/Field'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { BrandMark, Icon } from '../../shared/components/Icon'
import { EMAIL_RE, TOTP_RE } from '../../shared/utils/format'

type LoginMode = 'platform' | 'app'

const MODE_DESC: Record<LoginMode, string> = {
  platform: '使用平台运营账号登录，需完成 TOTP 二次验证。',
  app: '输入 App Key 后将跳转至该应用的 Authova 登录页完成身份验证（含二次验证）；控制台不收集应用用户的凭据。',
}

export function LoginPage() {
  const { status, signIn, sessionExpired } = useSession()
  const location = useLocation()
  const stateFrom = (location.state as { from?: unknown } | null)?.from
  const from =
    typeof stateFrom === 'string' && stateFrom.startsWith('/') && stateFrom !== '/login'
      ? stateFrom
      : '/dashboard'

  const hint = new URLSearchParams(location.search).get('app_key') ?? ''
  const initialKey = /^[a-zA-Z0-9_-]{1,100}$/.test(hint) ? hint : ''
  const [mode, setMode] = useState<LoginMode>(initialKey ? 'app' : 'platform')
  const [submitting, setSubmitting] = useState(false)
  const [initial, setInitial] = useState(true)
  const busy = { submitting, setSubmitting, initial }
  const [error, setError] = useState<ApiError | null>(null)

  if (status === 'ready') {
    return <Navigate to={from} replace />
  }

  const switchMode = (next: LoginMode) => {
    if (submitting) return
    if (next === mode) return
    setInitial(false)
    setMode(next)
    setError(null)
  }

  return (
    <div className="login-page">
      <div className="login-frame">
        <div className="login-art" aria-hidden="true">
          <div className="brand">
            <BrandMark size={28} />
            <span>Authova</span>
          </div>
          <div className="orbit">
            <div className="orbit-core">
              <BrandMark size={78} />
            </div>
            <span>
              <Icon name="users" size={22} />
            </span>
            <span>
              <Icon name="key" size={22} />
            </span>
            <span>
              <Icon name="apps" size={22} />
            </span>
            <span>
              <Icon name="lock" size={22} />
            </span>
          </div>
          <div className="art-caption">身份与访问管理</div>
        </div>
        <div className="login-panel">
          <div className="brand brand-login">
            <BrandMark size={26} />
            <span className="brand-name">Authova</span>
            <span className="brand-sub">控制台</span>
          </div>

          <h1>登录控制台</h1>
          <div
            className="login-tabs"
            role="tablist"
            onKeyDown={(e) => {
              if (submitting || !['Home', 'End', 'ArrowRight', 'ArrowLeft'].includes(e.key)) return
              e.preventDefault()
              const next =
                e.key === 'Home'
                  ? 'platform'
                  : e.key === 'End'
                    ? 'app'
                    : mode === 'app'
                      ? 'platform'
                      : 'app'
              switchMode(next)
              document.getElementById('tab-' + next)?.focus()
            }}
            aria-label="登录方式"
          >
            <button
              type="button"
              role="tab"
              aria-selected={mode === 'platform'}
              id="tab-platform"
              aria-controls="login-panel"
              tabIndex={mode === 'platform' ? 0 : -1}
              disabled={submitting}
              className={`login-tab${mode === 'platform' ? ' login-tab-active' : ''}`}
              onClick={() => switchMode('platform')}
            >
              平台管理
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={mode === 'app'}
              id="tab-app"
              aria-controls="login-panel"
              tabIndex={mode === 'app' ? 0 : -1}
              disabled={submitting}
              className={`login-tab${mode === 'app' ? ' login-tab-active' : ''}`}
              onClick={() => switchMode('app')}
            >
              应用管理
            </button>
          </div>

          {sessionExpired ? (
            <div className="notice notice-warn" role="status">
              <div className="notice-body">
                <p className="notice-title">会话已过期，请重新登录。</p>
              </div>
            </div>
          ) : null}

          {error ? <ErrorNotice error={error} /> : null}

          <section
            role="tabpanel"
            id="login-panel"
            aria-labelledby={'tab-' + mode}
            aria-busy={submitting}
          >
            <p className="login-desc">{MODE_DESC[mode]}</p>

            {mode === 'platform' ? (
              <PlatformLoginForm {...busy} from={from} signIn={signIn} setError={setError} />
            ) : (
              <AppLoginForm initialKey={initialKey} {...busy} setError={setError} />
            )}
          </section>
          {mode === 'platform' ? (
            <details className="login-help">
              <summary>忘记密码或无法使用动态口令？</summary>
              <p>
                忘记密码请联系其他平台所有者核验身份并重置密码。若没有其他所有者或无法使用动态口令，请联系部署负责人走受审恢复流程，重新绑定验证器并撤销旧会话。不要发送密码或动态口令。
              </p>
            </details>
          ) : null}
          <p className="login-footnote">
            <Icon name="lock" size={14} />{' '}
            {mode === 'platform'
              ? '管理操作将记录在审计日志中。'
              : '应用管理员只可管理获授权的应用。'}
          </p>
        </div>
      </div>
    </div>
  )
}

type Busy = { initial: boolean; submitting: boolean; setSubmitting: (value: boolean) => void }
function PlatformLoginForm({
  initial,
  submitting,
  setSubmitting,
  from,
  signIn,
  setError,
}: Busy & {
  from: string
  signIn: (input: { email: string; password: string; totp: string }) => Promise<void>
  setError: (err: ApiError | null) => void
}) {
  const navigate = useNavigate()
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [totp, setTotp] = useState('')
  const [fieldErrors, setFieldErrors] = useState<{
    email?: string
    password?: string
    totp?: string
  }>({})
  const submission = useRef(false)
  const releaseProtection = useProtection(submitting)

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (submission.current) return
    const next: typeof fieldErrors = {}
    if (!EMAIL_RE.test(email.trim())) next.email = '请输入有效的邮箱地址'
    if (!password) next.password = '请输入密码'
    if (!TOTP_RE.test(totp.trim())) next.totp = '请输入 6 位动态口令'
    setFieldErrors(next)
    setError(null)
    if (Object.keys(next).length > 0) return
    submission.current = true
    setSubmitting(true)
    try {
      await signIn({ email: email.trim(), password, totp: totp.trim() })
      navigate(from, { replace: true })
    } catch (err) {
      setError(err instanceof ApiError ? err : new ApiError({ status: 0, detail: String(err) }))
    } finally {
      releaseProtection()
      submission.current = false
      setSubmitting(false)
    }
  }

  return (
    <form className="form" onSubmit={handleSubmit} noValidate>
      <fieldset className="submission-fields" disabled={submitting}>
        <TextField
          label="邮箱"
          type="email"
          autoComplete="email"
          autoFocus={initial}
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          error={fieldErrors.email}
          required
        />
        <PasswordField
          label="密码"
          autoComplete="current-password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          error={fieldErrors.password}
          required
        />
        <TextField
          label="动态口令（TOTP）"
          inputMode="numeric"
          autoComplete="one-time-code"
          placeholder="6 位数字"
          maxLength={6}
          value={totp}
          onChange={(e) => setTotp(e.target.value)}
          error={fieldErrors.totp}
          required
        />
        <Button type="submit" variant="primary" loading={submitting} className="login-submit">
          登录
        </Button>
      </fieldset>
    </form>
  )
}

/** App 管理入口：只收集 App Key，经 BFF 换取重定向后跳转真实 OIDC + PKCE + MFA 流程。 */
function AppLoginForm({
  initial,
  setError,
  submitting,
  setSubmitting,
  initialKey,
}: Busy & { initialKey: string; setError: (err: ApiError | null) => void }) {
  const [appKey, setAppKey] = useState(initialKey)
  const [fieldError, setFieldError] = useState<string | null>(null)
  const submission = useRef(false)
  const releaseProtection = useProtection(submitting)

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (submission.current) return
    const trimmed = appKey.trim()
    if (!trimmed) {
      setFieldError('请输入 App Key')
      return
    }
    setFieldError(null)
    setError(null)
    submission.current = true
    setSubmitting(true)
    try {
      const res = await api.appLogin(trimmed)
      if (!res.redirect_to) {
        throw new ApiError({ status: 0, title: '响应异常', detail: '服务端未返回 redirect_to' })
      }
      assignLocation(res.redirect_to)
    } catch (err) {
      setError(err instanceof ApiError ? err : new ApiError({ status: 0, detail: String(err) }))
      releaseProtection()
      submission.current = false
      setSubmitting(false)
    }
  }

  return (
    <form className="form" onSubmit={handleSubmit} noValidate>
      <fieldset className="submission-fields" disabled={submitting}>
        <TextField
          label="App Key"
          autoComplete="off"
          autoFocus={initial}
          value={appKey}
          onChange={(e) => {
            setAppKey(e.target.value)
            if (fieldError) setFieldError(null)
          }}
          error={fieldError ?? undefined}
          hint="请向应用负责人索取 App Key 或应用管理登录链接。不要填写客户端密钥。"
          required
        />
        <Button type="submit" variant="primary" loading={submitting} className="login-submit">
          进入应用管理
        </Button>
      </fieldset>
    </form>
  )
}
