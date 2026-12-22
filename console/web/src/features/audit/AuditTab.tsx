import { useCursorHistory } from '../../shared/hooks/useCursorHistory'
import { CursorNavigation } from '../../shared/components/CursorNavigation'
import { useState } from 'react'
import { readAudit } from '../../api/accountQueries'

import type { AuditEvent } from '../../api/types'
import { useAsync } from '../../shared/hooks/useAsync'
import { useAppContext } from '../../app/appContext'
import { Button, IconButton } from '../../shared/components/Button'
import { Dialog } from '../../shared/components/Dialog'
import { CopyButton } from '../../shared/components/CopyButton'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { EmptyState, Loading } from '../../shared/components/States'

import { PageHeader } from '../../shared/components/PageHeader'
import { formatTime, shortenId } from '../../shared/utils/format'
import { auditActionLabel } from './auditLabels'

const empty = { actor: '', subject: '', action: '', from: '', to: '' }
export function AuditTab() {
  const { app } = useAppContext()
  const [filters, filter] = useState(empty)
  const [draft, edit] = useState(empty)
  const dirty = Object.keys(empty).some(
    (k) => draft[k as keyof typeof empty] !== filters[k as keyof typeof empty],
  )
  const navigation = useCursorHistory(JSON.stringify([app.id, filters]))
  const { cursor } = navigation
  const state = useAsync(JSON.stringify([app.id, filters, cursor]), (signal) =>
    readAudit(app.id, filters, cursor, signal),
  )
  const list = { ...state, items: state.data?.items ?? [] }
  const next = state.data?.next_cursor ?? undefined
  const [detail, setDetail] = useState<AuditEvent | null>(null)

  return (
    <div className="tab-panel">
      <PageHeader
        level={2}
        title="审计日志"
        sub="按操作或完整 ID 检索，按北京时间筛选日期，最新记录在前。"
        actions={
          <IconButton icon="refresh" label="刷新列表" disabled={dirty} onClick={list.reload} />
        }
      />

      <form
        className="panel ops-controls directory-filters audit-filters"
        role="search"
        onSubmit={(e) => {
          e.preventDefault()
          navigation.reset()
          filter(draft)
          if (!dirty && !cursor) void list.reload()
        }}
      >
        {(
          [
            ['action', '操作代码'],
            ['actor', '操作者 ID'],
            ['subject', '对象 ID'],
            ['from', '开始日期'],
            ['to', '结束日期'],
          ] as const
        ).map(([key, label]) => (
          <label key={key}>
            {label}
            <input
              className="input"
              maxLength={128}
              type={key === 'from' || key === 'to' ? 'date' : 'text'}
              min={key === 'to' ? draft.from : undefined}
              placeholder={key === 'action' ? '例如 session.create' : '精确匹配'}
              value={draft[key]}
              onChange={(e) => edit({ ...draft, [key]: e.target.value.trim() })}
            />
          </label>
        ))}
        <Button type="submit" variant="primary">
          检索日志
        </Button>
        <Button
          type="button"
          onClick={() => {
            edit(empty)
            filter(empty)
            navigation.reset()
          }}
        >
          重置
        </Button>
      </form>
      {dirty ? (
        <p role="status">条件已修改，点击「检索日志」查看匹配记录。</p>
      ) : list.loading ? (
        <Loading />
      ) : list.error ? (
        <ErrorNotice error={list.error} onRetry={list.reload} />
      ) : list.items.length === 0 ? (
        <EmptyState title="暂无审计记录" />
      ) : (
        <>
          <div className="table-scroll">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">时间</th>
                  <th scope="col">操作</th>
                  <th scope="col">操作者</th>
                  <th scope="col">对象</th>
                  <th scope="col">
                    <span className="visually-hidden">详情</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.items.map((event) => {
                  const label = auditActionLabel(event.action)
                  return (
                    <tr key={event.id}>
                      <td data-label="时间" className="nowrap">
                        {formatTime(event.created_at)}
                      </td>
                      <td data-label="操作">
                        <span className="audit-action">
                          {label ?? event.action}
                          {label ? (
                            <span className="audit-action-raw mono">{event.action}</span>
                          ) : null}
                        </span>
                      </td>
                      <td data-label="操作者" className="mono" title={event.actor_id}>
                        {shortenId(event.actor_id)}
                      </td>
                      <td data-label="对象" className="mono" title={event.subject_id}>
                        {shortenId(event.subject_id)}
                      </td>
                      <td data-label="详情" className="table-actions">
                        <Button size="sm" variant="ghost" onClick={() => setDetail(event)}>
                          详情
                        </Button>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </>
      )}

      {!dirty && <CursorNavigation navigation={navigation} next={next} busy={list.refreshing} />}
      <AuditDetailDialog event={detail} onClose={() => setDetail(null)} />

      <p className="field-hint section-gap">
        此处仅为管理操作审计。结构化认证失败安全事件由 Core 以有界 JSON
        日志输出（含丢弃计数），请在部署侧日志系统查看，不并入本视图。
      </p>
    </div>
  )
}

function AuditDetailDialog({ event, onClose }: { event: AuditEvent | null; onClose: () => void }) {
  return (
    <Dialog open={event !== null} title="审计详情" onClose={onClose}>
      {event ? (
        <dl className="audit-detail-grid">
          <div className="audit-detail-row">
            <dt>操作</dt>
            <dd>
              <span>
                {auditActionLabel(event.action) ?? event.action}
                {auditActionLabel(event.action) ? (
                  <span className="audit-action-raw mono">（{event.action}）</span>
                ) : null}
              </span>
            </dd>
          </div>
          <div className="audit-detail-row">
            <dt>时间</dt>
            <dd>{formatTime(event.created_at)}</dd>
          </div>
          {event.reason ? (
            <div className="audit-detail-row">
              <dt>操作原因</dt>
              <dd>{event.reason}</dd>
            </div>
          ) : null}
          <div className="audit-detail-row">
            <dt>操作者</dt>
            <dd className="mono">
              {event.actor_id} <CopyButton value={event.actor_id} label="复制" />
            </dd>
          </div>
          <div className="audit-detail-row">
            <dt>对象</dt>
            <dd className="mono">
              {event.subject_id} <CopyButton value={event.subject_id} label="复制" />
            </dd>
          </div>
          <div className="audit-detail-row">
            <dt>事件 ID</dt>
            <dd className="mono">
              {event.id} <CopyButton value={event.id} label="复制" />
            </dd>
          </div>
        </dl>
      ) : null}
    </Dialog>
  )
}
