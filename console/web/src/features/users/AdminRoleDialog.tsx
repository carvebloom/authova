import { useRef, useState, type FormEvent } from 'react'
import { useProtection } from '../../app/protectionState'
import * as api from '../../api/endpoints'
import { ApiError } from '../../api/client'
import type { AdminRole } from '../../api/types'
import { Button } from '../../shared/components/Button'
import { Dialog } from '../../shared/components/Dialog'
import { SelectField, TextAreaField } from '../../shared/components/Field'
import { ErrorNotice } from '../../shared/components/ErrorNotice'

/**
 * 固定管理员角色设置（owner 专属能力）：仅 owner/admin/auditor 三种角色，
 * 空角色即撤销；最后一名 owner 等冲突由服务端拒绝并原样展示错误。
 */
export function AdminRoleDialog({
  open,
  appId,
  userId,
  currentRole,
  displayName,
  onClose,
  onDone,
}: {
  open: boolean
  appId: string
  userId: string
  currentRole: AdminRole | ''
  displayName: string
  onClose: () => void
  onDone: (role: AdminRole | '') => void
}) {
  const [role, setRole] = useState<AdminRole | ''>(currentRole)
  const [reason, setReason] = useState('')
  const [fieldError, setFieldError] = useState<string | null>(null)
  const [formError, setFormError] = useState<ApiError | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [frozen, setFrozen] = useState(false)
  const [reloading, setReloading] = useState(false)
  const submission = useRef(false)
  const releaseProtection = useProtection(open && (submitting || frozen || reloading))

  const reloadCurrent = async () => {
    if (submission.current) return
    submission.current = true
    setReloading(true)
    try {
      const current = await api.getUser(appId, userId)
      if (current.status !== 'active')
        throw new ApiError({ status: 409, detail: '用户已不可用，请返回用户详情重新核对。' })
      const next = current.admin_role ?? ''
      if (next !== '' && next !== 'owner' && next !== 'admin' && next !== 'auditor') {
        throw new ApiError({ status: 409, detail: '当前角色无法编辑，请联系部署方。' })
      }
      setRole(next)
      setReason('')
      setFormError(null)
      setFrozen(false)
    } catch (error) {
      setFormError(error instanceof ApiError ? error : new ApiError({ status: 0 }))
    } finally {
      submission.current = false
      setReloading(false)
    }
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (submission.current || frozen) return
    const trimmed = reason.trim()
    if (!trimmed || new TextEncoder().encode(trimmed).length > 500) {
      setFieldError(!trimmed ? '请填写操作原因' : '操作原因不能超过 500 字节')
      return
    }
    setFieldError(null)
    setFormError(null)
    submission.current = true
    setSubmitting(true)
    try {
      await api.setAppAdministrator(appId, userId, role, trimmed)
      releaseProtection()
      onDone(role)
      onClose()
    } catch (err) {
      // 服务端冲突（如最后一名 owner）原样展示，对话框保持打开
      const failure = err instanceof ApiError ? err : new ApiError({ status: 0 })
      if (failure.isOutcomeUnknown || failure.status >= 500 || failure.status === 409)
        setFrozen(true)
      setFormError(failure)
    } finally {
      submission.current = false
      setSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      title="设置管理员角色"
      onClose={onClose}
      dismissible={!submitting && !frozen && !reloading}
    >
      {frozen ? (
        <div className="notice notice-warn" role="status">
          <p>请先读取当前管理员角色，核对后再重新编辑。</p>
          <Button onClick={reloadCurrent} loading={reloading}>
            重新加载最新状态
          </Button>
        </div>
      ) : null}
      <form className="form" onSubmit={handleSubmit} noValidate aria-label="设置管理员角色">
        <fieldset className="submission-fields" disabled={submitting || frozen || reloading}>
          <p className="dialog-desc">
            用户 <strong>{displayName}</strong>{' '}
            在本应用内的固定管理员角色；角色集合固定，不支持自定义权限。
          </p>
          {formError ? <ErrorNotice error={formError} /> : null}
          <SelectField
            label="管理员角色"
            value={role}
            onChange={(e) => setRole(e.target.value as AdminRole | '')}
          >
            <option value="">无（非管理员，选择即撤销）</option>
            <option value="owner">拥有者（owner）</option>
            <option value="admin">管理员（admin）</option>
            <option value="auditor">审计员（auditor）</option>
          </SelectField>
          <TextAreaField
            label="操作原因"
            value={reason}
            onChange={(e) => {
              setReason(e.target.value)
              if (fieldError) setFieldError(null)
            }}
            error={fieldError ?? undefined}
            hint="将随请求一并记录到审计日志"
            rows={3}
            required
          />
          <div className="dialog-actions">
            <Button type="button" onClick={onClose} disabled={submitting}>
              取消
            </Button>
            <Button type="submit" variant="primary" loading={submitting}>
              保存
            </Button>
          </div>
        </fieldset>
      </form>
    </Dialog>
  )
}
