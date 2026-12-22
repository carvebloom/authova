import { useCursorHistory } from '../../shared/hooks/useCursorHistory'

import { useOperationAccess } from './useOperationAccess'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { listAccounts } from '../../api/accountQueries'
import { DirectoryExport } from './DirectoryExport'
import { useAppContext, useAppCapabilities } from '../../app/appContext'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { formatTime } from '../../shared/utils/format'
import { endpoint } from '../../api/accountTypes'
import { Actions } from './AccountActions'
import { statusLabel } from './accountStatus'

export function UserDirectory({ initialStatus = '' }: { initialStatus?: string }) {
  const { app, canMutate } = useAppCapabilities()
  const access = useOperationAccess(app.id, canMutate)
  const { directory } = useAppContext()
  const initial =
    initialStatus && directory?.value?.status !== initialStatus ? null : directory?.value
  const [status, setStatus] = useState(initial?.status ?? initialStatus)
  const [from, setFrom] = useState(initial?.from ?? '')
  const [to, setTo] = useState(initial?.to ?? '')
  const [limit, setLimit] = useState(initial?.limit ?? 50)
  const navigation = useCursorHistory(
    JSON.stringify([app.id, status, from, to, limit]),
    initial?.pages,
  )
  const { pages, cursor } = navigation
  const [selected, pick] = useState<string[]>([])
  const [notice, note] = useState('')
  function clearSelection() {
    pick([])
    note('')
  }
  function clear() {
    navigation.reset()
    clearSelection()
  }
  const nextPage = (next: string) => {
    navigation.advance(next)
    clearSelection()
  }
  const state = useAsync(JSON.stringify([app.id, status, from, to, cursor, limit]), (signal) =>
    listAccounts(endpoint(app.id), { cursor, status, from, to, limit }, signal),
  )
  const rows = state.data?.items ?? []
  const next = state.data?.next ?? ''
  const canAdvance = navigation.canAdvance(next)
  const eligible = rows.filter((u) => ['active', 'disabled'].includes(u.status))
  const chosen = rows.filter((u) => selected.includes(u.id))
  return (
    <section className="panel ops directory-panel">
      <div className="ops-controls directory-filters">
        <label>
          账号状态
          <select
            className="input"
            value={status}
            onChange={(e) => {
              clear()
              setStatus(e.target.value)
            }}
          >
            <option value="">全部账号</option>
            <option value="active">启用</option>
            <option value="disabled">已禁用</option>
            <option value="deleted">已删除</option>
            <option value="quarantined">隔离</option>
            <optgroup label="待处理">
              <option value="risk">已标记风险</option>
              <option value="appeal">待复核申诉</option>
            </optgroup>
            <optgroup label="多因素认证">
              <option value="mfa">已绑定 MFA</option>
              <option value="no_mfa">未绑定 MFA</option>
            </optgroup>
          </select>
        </label>
        <label>
          注册起日
          <input
            className="input"
            type="date"
            value={from}
            max={to}
            onChange={(e) => {
              clear()
              setFrom(e.target.value)
            }}
          />
        </label>
        <label>
          注册止日
          <input
            className="input"
            type="date"
            value={to}
            min={from}
            onChange={(e) => {
              clear()
              setTo(e.target.value)
            }}
          />
        </label>
        <label>
          每页人数
          <select
            className="input"
            value={limit}
            onChange={(e) => {
              clear()
              setLimit(Number(e.target.value))
            }}
          >
            {[20, 50, 100].map((n) => (
              <option value={n} key={n}>
                {n} 人
              </option>
            ))}
          </select>
        </label>
        <Button
          onClick={() => {
            clear()
            setFrom('')
            setTo('')
            setStatus('')
          }}
        >
          重置条件
        </Button>
        <Button
          disabled={state.loading || state.refreshing}
          onClick={() => {
            clear()
            if (pages.length === 1) void state.reload()
          }}
        >
          刷新列表
        </Button>
      </div>
      <p className="form-help">
        按注册时间从新到旧排列，日期按 UTC+8 筛选。每批最多 50 人，翻页、搜索或更改条件会清空选择。
      </p>
      {rows.length > 0 && !state.refreshing && !state.error && (
        <DirectoryExport
          key={JSON.stringify([app.id, status, from, to])}
          path={endpoint(app.id)}
          status={status}
          from={from}
          to={to}
        />
      )}
      {notice && <p role="status">{notice}</p>}
      {canMutate && state.data && (
        <fieldset
          disabled={!!state.error || state.refreshing}
          className={'ops-controls selection-bar' + (chosen.length ? ' has-selection' : '')}
        >
          <Button
            size="sm"
            disabled={!eligible.length}
            onClick={() => pick(selected.length ? [] : eligible.slice(0, 50).map((u) => u.id))}
          >
            {selected.length ? '清空选择' : eligible.length > 50 ? '选择前 50 人' : '选择本页'}
          </Button>
          <span role="status">已选 {chosen.length} 人</span>
          {chosen.length > 0 && (
            <details className="selected-users">
              <summary>核对名单</summary>
              <div>
                {chosen.map((u) => (
                  <Button
                    key={u.id}
                    size="sm"
                    onClick={() => pick(selected.filter((id) => id !== u.id))}
                    aria-label={'移除 ' + u.id}
                  >
                    {u.name || '未命名'} · {u.id} ×
                  </Button>
                ))}
              </div>
            </details>
          )}
          <Actions
            access={access}
            rows={chosen}
            refresh={async () => {
              const loaded = await state.reload()
              if (loaded) pick([])
              note(loaded ? '本页已重新读取，请核对最新状态。' : '读取失败，请刷新后核对。')
              return loaded
            }}
          />
        </fieldset>
      )}
      {state.loading || state.refreshing ? (
        <Loading />
      ) : state.error ? (
        <ErrorNotice error={state.error} onRetry={state.reload} />
      ) : (
        <>
          {!rows.length && <p>没有符合条件的账号</p>}
          {rows.map((u) => (
            <div
              className={'ops-line account-line' + (selected.includes(u.id) ? ' selected' : '')}
              key={u.id}
            >
              <div className="ops-controls directory-identity">
                {canMutate && ['active', 'disabled'].includes(u.status) && (
                  <input
                    type="checkbox"
                    aria-label={'选择 ' + u.id}
                    disabled={selected.length >= 50 && !selected.includes(u.id)}
                    checked={selected.includes(u.id)}
                    onChange={(e) =>
                      pick(
                        e.target.checked
                          ? [...selected, u.id]
                          : selected.filter((id) => id !== u.id),
                      )
                    }
                  />
                )}
                <Link
                  className="table-link"
                  onClick={() => directory?.save({ status, from, to, limit, pages })}
                  to={'/apps/' + app.id + '/users/' + u.id}
                >
                  {u.name || '未命名'}
                  <small>{u.id}</small>
                </Link>
              </div>
              <span className="registered">注册于 {formatTime(u.created)}</span>
              <span>
                {statusLabel(u)} · {u.mfa ? '已绑定 MFA' : '未绑定 MFA'}{' '}
                {u.appeal ? '· 待复核' : ''} {u.flag ? '· 风险' : ''}
              </span>
            </div>
          ))}
          <div className="ops-controls">
            <Button
              disabled={pages.length === 1}
              onClick={() => {
                navigation.previous()
                clearSelection()
              }}
            >
              上一页
            </Button>
            <span role="status">
              第 {pages.length} 页 · {rows.length} 人
            </span>
            <Button disabled={!canAdvance} onClick={() => nextPage(next)}>
              下一页
            </Button>
          </div>
          {next && !canAdvance && <p role="alert">分页位置重复，请刷新列表。</p>}
        </>
      )}
    </section>
  )
}
