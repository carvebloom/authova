import type { AuthenticationConfig, AuthenticationPolicy } from '../../api/types'
import { methodChips, policyLabel, type Readiness } from './loginFields'
export function MethodSummaryRow({
  label,
  policy,
  readiness,
  activeConnections,
}: {
  label: string
  policy: AuthenticationPolicy
  readiness: Readiness
  activeConnections: number | null
}) {
  const chips = methodChips(policy, readiness, activeConnections)
  return (
    <div className="method-summary-row">
      <span className="method-summary-label">{label}</span>
      <span className="method-chips">
        {chips.length === 0 ? (
          <span className="badge badge-muted">无可用登录方式</span>
        ) : (
          chips.map((chip) => (
            <span className={`badge badge-${chip.tone}`} key={chip.key}>
              {chip.label}
            </span>
          ))
        )}
      </span>
    </div>
  )
}

/** 部署就绪状态明细（只读，与策略相互独立） */
export function ReadinessItems({ config }: { config: AuthenticationConfig }) {
  return (
    <>
      <div className="detail-item">
        <dt>Passkey（部署）</dt>
        <dd>
          {config.passkey_available
            ? '域名已配置，仍需浏览器与设备支持'
            : '域名不可用，需 HTTPS 域名或 localhost'}
        </dd>
      </div>
      <div className="detail-item">
        <dt>密码登录（部署）</dt>
        <dd>{policyLabel(config.password_login)}</dd>
      </div>
      <div className="detail-item">
        <dt>邮件投递通道（部署）</dt>
        <dd>{config.email_otp_configured ? '已配置' : '未配置'}</dd>
      </div>
      <div className="detail-item">
        <dt>短信投递通道（部署）</dt>
        <dd>{config.phone_otp_configured ? '已配置' : '未配置'}</dd>
      </div>
    </>
  )
}
