import { UserDirectory } from '../operations/UserDirectory'
import { useState, type FormEvent } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useAsync } from '../../shared/hooks/useAsync'
import { JobCenter } from '../operations/JobCenter'
import { useAppCapabilities, useAppContext } from '../../app/appContext'
import { Button, IconButton } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { EmptyState, Loading } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'

import { formatTime } from '../../shared/utils/format'

import { validUserQuery, lookupUsers } from './userLookup'
/**
 * 用户查询为服务端精确匹配（用户 ID / 完整邮箱 / E.164 手机号），不做模糊搜索；
 * 禁止全量加载后客户端过滤。格式不符的输入在本地拦截并说明原因。
 */
export function UsersTab() {
  const { app, canMutate } = useAppCapabilities()
  const [params] = useSearchParams()
  const filter = params.get('status') ?? ''
  const initial = ['disabled', 'appeal', 'risk', 'active'].includes(filter) ? filter : ''
  const [jobs, showJobs] = useState(false)
  const review = canMutate && jobs
  return (
    <div className="tab-panel">
      <nav className="ops-controls user-modes" aria-label="用户管理">
        <Button aria-pressed={!review} onClick={() => showJobs(false)}>
          用户目录
        </Button>
        {canMutate && (
          <Button aria-pressed={review} onClick={() => showJobs(true)}>
            复核与报表
          </Button>
        )}
      </nav>
      {review ? (
        <JobCenter key={app.id} />
      ) : (
        <UserLookup key={app.id + ':' + initial} initial={initial} />
      )}
    </div>
  )
}

// Mount only the visible query. Leaving the page cancels its request and
// returning after a mutation always reads current server state.
function UserLookup({ initial }: { initial: string }) {
  const { app, userSearch } = useAppContext()
  const [input, setInput] = useState(initial ? '' : (userSearch?.value ?? ''))
  const [q, setQ] = useState(initial ? '' : (userSearch?.value ?? ''))
  const [inputError, setInputError] = useState<string | null>(null)
  const list = useAsync(JSON.stringify([app.id, q]), (signal) =>
    q
      ? lookupUsers(app.id, q, undefined, signal)
      : Promise.resolve({ items: [], next_cursor: null }),
  )
  const edited = input.trim() !== q
  const items = list.data?.items ?? []

  const handleSearch = (e: FormEvent) => {
    e.preventDefault()
    const trimmed = input.trim()
    if (!trimmed || !validUserQuery(trimmed)) {
      setInputError('请输入用户 ID、完整邮箱地址，或 E.164 格式手机号（如 +8613800138000）')
      return
    }
    setInputError(null)
    userSearch?.save(trimmed)
    if (trimmed === q) void list.reload()
    else setQ(trimmed)
  }

  return (
    <>
      <form className="search-bar account-search" onSubmit={handleSearch} role="search">
        <label className="visually-hidden" htmlFor="user-search">
          搜索用户
        </label>
        <input
          id="user-search"
          className="input"
          type="search"
          placeholder="用户 ID、完整邮箱或手机号"
          value={input}
          onChange={(e) => {
            setInput(e.target.value)
            if (inputError) setInputError(null)
            if (!e.target.value) {
              setQ('')
              userSearch?.save('')
            }
          }}
          aria-invalid={inputError ? true : undefined}
          aria-describedby={inputError ? 'user-search-error' : undefined}
        />
        <Button type="submit" variant="primary" icon="search">
          搜索
        </Button>
        {input || q ? (
          <Button
            type="button"
            onClick={() => {
              setInput('')
              setInputError(null)
              setQ('')
              userSearch?.save('')
            }}
          >
            清除
          </Button>
        ) : null}
        {q && !edited && (
          <IconButton type="button" icon="refresh" label="刷新列表" onClick={list.reload} />
        )}
      </form>
      {inputError ? (
        <p className="field-error-text" id="user-search-error" role="alert">
          {inputError}
        </p>
      ) : null}

      {edited ? (
        <p className="form-help" role="status">
          按完整信息精确查询，清除后返回用户目录。
        </p>
      ) : !q ? (
        <UserDirectory initialStatus={initial} />
      ) : list.loading ? (
        <Loading />
      ) : list.error ? (
        <ErrorNotice error={list.error} onRetry={list.reload} />
      ) : items.length === 0 ? (
        <EmptyState title="未找到匹配的用户" hint="请核对用户 ID、完整邮箱或国际格式手机号。" />
      ) : (
        <>
          <p role="status">精确匹配 {items.length} 个账号</p>
          <div className="table-scroll">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">显示名</th>
                  <th scope="col">邮箱</th>
                  <th scope="col">手机号</th>
                  <th scope="col">状态</th>
                  <th scope="col">创建时间</th>
                  <th scope="col">
                    <span className="visually-hidden">操作</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {items.map((user) => (
                  <tr key={user.id}>
                    <td data-label="显示名">{user.display_name || '—'}</td>
                    <td data-label="邮箱">{user.email || '—'}</td>
                    <td data-label="手机号">{user.phone || '—'}</td>
                    <td data-label="状态">
                      <StatusBadge status={user.status} />
                    </td>
                    <td data-label="创建时间" className="nowrap">
                      {formatTime(user.created_at)}
                    </td>
                    <td data-label="操作" className="table-actions">
                      <Link
                        className="btn btn-ghost btn-sm"
                        to={`/apps/${app.id}/users/${user.id}`}
                      >
                        详情
                      </Link>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </>
  )
}
