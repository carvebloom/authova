import { UserDirectory } from '../operations/UserDirectory'
import { useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { useAsync } from '../../shared/hooks/useAsync'
import { JobCenter } from '../operations/JobCenter'
import { useAppCapabilities, useAppContext } from '../../app/appContext'
import { Button, IconButton } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { EmptyState, Loading } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'

import { PageHeader } from '../../shared/components/PageHeader'
import { formatTime } from '../../shared/utils/format'

import { validUserQuery, lookupUsers } from './userLookup'
/**
 * 用户查询为服务端精确匹配（用户 ID / 完整邮箱 / E.164 手机号），不做模糊搜索；
 * 禁止全量加载后客户端过滤。格式不符的输入在本地拦截并说明原因。
 */
export function UsersTab() {
  const { canMutate } = useAppCapabilities()
  const [jobs, showJobs] = useState(false)
  const { app, userSearch, directory } = useAppContext()
  const [advanced, toggle] = useState(!!directory?.value)
  const [input, setInput] = useState(userSearch?.value ?? '')
  const [q, setQ] = useState(userSearch?.value ?? '')
  const [inputError, setInputError] = useState<string | null>(null)
  const [pages, setPages] = useState([''])
  const cursor = pages.at(-1) || undefined
  const list = useAsync(JSON.stringify([app.id, q, cursor]), () => lookupUsers(app.id, q, cursor))
  const items = list.data?.items ?? []
  const next = list.data?.next_cursor

  const handleSearch = (e: FormEvent) => {
    e.preventDefault()
    const trimmed = input.trim()
    if (!validUserQuery(trimmed)) {
      setInputError('请输入用户 ID、完整邮箱地址，或 E.164 格式手机号（如 +8613800138000）')
      return
    }
    setInputError(null)
    userSearch?.save(trimmed)
    setPages([''])
    setQ(trimmed)
  }

  return (
    <div className="tab-panel">
      <PageHeader
        level={2}
        title="用户"
        sub={
          jobs
            ? '复核高风险变更，管理后台统计任务。'
            : advanced
              ? '筛选风险账号、申诉与多因素认证状态，核对后再批量操作。'
              : '按用户 ID、完整邮箱或 E.164 手机号精确查询；邮箱与手机号已脱敏展示。'
        }
        actions={
          <>
            <Button
              aria-pressed={advanced && !jobs}
              onClick={() => {
                directory?.save(null)
                showJobs(false)
                toggle(jobs || !advanced)
              }}
            >
              {advanced && !jobs ? '返回精确查询' : '筛选与批量管理'}
            </Button>
            {canMutate && (
              <Button aria-pressed={jobs} onClick={() => showJobs(!jobs)}>
                {jobs ? '返回用户' : '复核与报表'}
              </Button>
            )}
            {!jobs && !advanced && (
              <IconButton icon="refresh" label="刷新列表" onClick={list.reload} />
            )}
          </>
        }
      />
      {jobs && canMutate ? (
        <JobCenter key={app.id} />
      ) : advanced ? (
        <UserDirectory key={app.id} changed={list.reload} />
      ) : (
        <>
          <form className="search-bar" onSubmit={handleSearch} role="search">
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
              }}
              aria-invalid={inputError ? true : undefined}
              aria-describedby={inputError ? 'user-search-error' : undefined}
            />
            <Button type="submit" variant="primary" icon="search">
              搜索
            </Button>
            {q ? (
              <Button
                type="button"
                onClick={() => {
                  setInput('')
                  setInputError(null)
                  setQ('')
                  setPages([''])
                  userSearch?.save('')
                }}
              >
                清除
              </Button>
            ) : null}
          </form>
          {inputError ? (
            <p className="field-error-text" id="user-search-error" role="alert">
              {inputError}
            </p>
          ) : null}

          {list.loading ? (
            <Loading />
          ) : list.error ? (
            <ErrorNotice error={list.error} onRetry={list.reload} />
          ) : items.length === 0 ? (
            <EmptyState
              title={q ? '未找到匹配的用户' : '暂无用户'}
              hint={
                q
                  ? `没有与“${q}”精确匹配的用户；查询为完整邮箱或 E.164 手机号的精确匹配。`
                  : '该应用还没有注册用户。'
              }
            />
          ) : (
            <>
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
              {(next || pages.length > 1) && (
                <nav className="ops-controls" aria-label="用户列表分页">
                  <Button
                    disabled={pages.length === 1}
                    onClick={() => setPages(pages.slice(0, -1))}
                  >
                    上一页
                  </Button>
                  <span role="status">
                    第 {pages.length} 页 · {items.length} 人
                  </span>
                  <Button
                    disabled={!next}
                    onClick={() => {
                      if (next) setPages([...pages, next])
                    }}
                  >
                    下一页
                  </Button>
                </nav>
              )}
            </>
          )}
        </>
      )}{' '}
    </div>
  )
}
