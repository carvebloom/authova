import { useState, useRef, type FormEvent } from 'react'
import { useProtection } from '../../app/protectionState'
import { ApiError } from '../../api/client'
import * as directory from '../../api/organizations'
import type { Organization } from '../../api/organizations'
import { randomIdempotencyKey, isReplayWindowOpen } from '../../shared/utils/idempotency'
import { Button } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { TextField, TextAreaField } from '../../shared/components/Field'
import { Dialog } from '../../shared/components/Dialog'

export function Create({
  onClose,
  done,
}: {
  onClose: () => void
  done: (org: Organization) => void
}) {
  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)
  const [uncertain, setUncertain] = useState(false)
  const pending = useRef(false)
  const [retry, setRetry] = useState<{ at: number; key: string } | null>(null)
  useProtection(busy || uncertain)
  async function submit(event: FormEvent) {
    event.preventDefault()
    if (pending.current) return
    if (
      new TextEncoder().encode(name.trim()).length > 200 ||
      !name.trim() ||
      !reason.trim() ||
      new TextEncoder().encode(reason.trim()).length > 500
    ) {
      setError(
        new ApiError({
          status: 400,
          title: '请检查组织名称和操作原因',
          detail: '两项均不能为空，名称最多 200 字节，原因最多 500 字节。',
        }),
      )
      return
    }
    const attempt = retry ?? { at: Date.now(), key: randomIdempotencyKey() }
    if (!isReplayWindowOpen(attempt.at)) {
      setError(new ApiError({ status: 409, detail: '已超出核对窗口，请返回目录刷新。' }))
      return
    }
    pending.current = true
    setBusy(true)
    try {
      done(
        await directory.createOrganization(
          { name: name.trim(), slug, reason: reason.trim() },
          attempt.key,
        ),
      )
    } catch (err) {
      const problem = err instanceof ApiError ? err : new ApiError({ status: 0 })
      setError(problem)
      if (problem.isOutcomeUnknown || problem.status >= 500) {
        setRetry(attempt)
        setUncertain(true)
      }
    } finally {
      pending.current = false
      setBusy(false)
    }
  }
  return (
    <Dialog open title="创建团队组织" dismissible={!busy && !uncertain} onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <p>创建独立身份域后，需明确添加普通用户为所有者才能启用。</p>
        <fieldset className="submission-fields" disabled={busy || uncertain}>
          <TextField
            label="组织名称"
            value={name}
            onChange={(event) => setName(event.target.value)}
            required
          />
          <TextField
            label="组织标识"
            value={slug}
            pattern="[a-z][a-z0-9\x2D]{1,62}"
            hint="2–63 位，以小写字母开头，可含数字和连字符。"
            onChange={(event) => setSlug(event.target.value)}
            required
          />
          <TextAreaField
            label="操作原因"
            required
            value={reason}
            onChange={(event) => setReason(event.target.value)}
          />
        </fieldset>
        <ErrorNotice error={error} />
        {uncertain && (
          <p role="alert">结果未知。仅用原请求核对，或关闭后在目录中查证。不要重新创建。</p>
        )}
        <div className="dialog-actions">
          <Button type="button" disabled={busy} onClick={onClose}>
            {uncertain ? '返回目录核对' : '取消'}
          </Button>
          <Button type="submit" variant="primary" loading={busy}>
            {uncertain ? '原键核对' : '创建'}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
