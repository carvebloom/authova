import { useProtection } from '../../app/protectionState'
import { useRef, useState, type FormEvent } from 'react'
import * as api from '../../api/endpoints'
import { ApiError } from '../../api/client'
import type { App, AppInput } from '../../api/types'
import {
  isReplayWindowOpen,
  randomIdempotencyKey,
  samePayload,
  type PendingCreate,
} from '../../shared/utils/idempotency'
import { Button } from '../../shared/components/Button'
import { Dialog } from '../../shared/components/Dialog'
import { TextField } from '../../shared/components/Field'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { SLUG_RE, formatTime } from '../../shared/utils/format'

export function CreateAppDialog({
  open,
  pending,
  onClose,
  onUnknown,
  onCreated,
}: {
  open: boolean
  pending: PendingCreate<AppInput> | null
  onClose: () => void
  onUnknown: (pending: PendingCreate<AppInput>) => void
  onCreated: (app: App) => void
}) {
  const [name, setName] = useState(pending?.payload.name ?? '')
  const [slug, setSlug] = useState(pending?.payload.slug ?? '')
  const [errors, setErrors] = useState<{ name?: string; slug?: string }>({})
  const [formError, setFormError] = useState<ApiError | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const submission = useRef(false)
  const releaseProtection = useProtection(submitting)

  const currentPayload: AppInput = { name: name.trim(), slug: slug.trim() }
  /** 内容偏离未确认请求：原请求可能已生效，修改后提交即是新请求 */
  const diverged = pending !== null && !samePayload(currentPayload, pending.payload)
  const windowOpen = pending !== null && isReplayWindowOpen(pending.at)
  const blocked = pending !== null && (diverged || !windowOpen)

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (submission.current) return
    if (
      blocked ||
      (pending !== null &&
        (!isReplayWindowOpen(pending.at) || !samePayload(currentPayload, pending.payload)))
    ) {
      setFormError(
        new ApiError({
          status: 409,
          detail: '未确认请求已超出安全重放窗口或内容已变化，请先核对列表。',
        }),
      )
      return
    }
    const next: { name?: string; slug?: string } = {}
    if (!currentPayload.name) next.name = '请输入应用名称'
    if (!SLUG_RE.test(currentPayload.slug))
      next.slug = 'Slug 仅支持 2–63 位小写字母、数字与连字符，且以字母开头'
    setErrors(next)
    setFormError(null)
    if (Object.keys(next).length > 0) return
    submission.current = true
    setSubmitting(true)
    // 同一未确认请求复用原键；无未确认请求才生成新键
    const key = pending?.key ?? randomIdempotencyKey()
    try {
      const app = await api.createApp(currentPayload, key)
      releaseProtection()
      onCreated(app)
    } catch (err) {
      const apiErr =
        err instanceof ApiError ? err : new ApiError({ status: 0, detail: String(err) })
      if (apiErr.isOutcomeUnknown) {
        // 结果未知：记录键与内容（保留首次提交时间），此后只能用原键重试
        onUnknown({ payload: currentPayload, key, at: pending?.at ?? Date.now() })
      }
      setFormError(apiErr)
    } finally {
      releaseProtection()
      submission.current = false
      setSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      title={pending ? '处理未确认的创建' : '创建应用'}
      onClose={onClose}
      dismissible={!submitting}
    >
      <form className="form" onSubmit={handleSubmit} noValidate>
        <fieldset className="submission-fields" disabled={submitting}>
          {pending ? (
            <div className="notice notice-warn" role="alert">
              <div className="notice-body">
                <p className="notice-title">先前的创建请求结果未知，可能已生效</p>
                <p className="notice-detail">
                  提交于 {formatTime(new Date(pending.at).toISOString())}；应用「
                  {pending.payload.name}」（{pending.payload.slug}）可能已创建成功。
                  {diverged
                    ? '当前内容已修改：继续提交将是全新请求，可能造成重复。请先关闭对话框，在列表中核对原请求是否生效；确认未生效后在页面提示中放弃该记录，再重新填写。'
                    : windowOpen
                      ? '内容与原请求一致：可用原幂等键安全重试，服务端会按键去重。'
                      : '已超过 10 分钟幂等回放窗口，不能再按原键安全重试；请关闭对话框，刷新并核对列表实际状态后再处理。'}
                </p>
              </div>
            </div>
          ) : null}
          {formError ? <ErrorNotice error={formError} /> : null}
          <TextField
            label="应用名称"
            value={name}
            onChange={(e) => setName(e.target.value)}
            error={errors.name}
            required
            autoFocus
          />
          <TextField
            label="Slug"
            value={slug}
            onChange={(e) => setSlug(e.target.value)}
            error={errors.slug}
            hint="应用唯一标识，创建后不可修改。接入时使用应用概览中的实际 Issuer。"
            required
          />
          <div className="dialog-actions">
            <Button type="button" onClick={onClose} disabled={submitting}>
              取消
            </Button>
            <Button type="submit" variant="primary" loading={submitting} disabled={blocked}>
              {pending ? '重试原请求' : '创建'}
            </Button>
          </div>
        </fieldset>
      </form>
    </Dialog>
  )
}
