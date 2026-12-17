import { Link, NavLink, Outlet, useParams } from 'react-router-dom'
import * as api from '../../api/endpoints'
import { useAsync } from '../../shared/hooks/useAsync'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { ForbiddenState, Loading } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'
import { CopyButton } from '../../shared/components/CopyButton'
import { IconButton } from '../../shared/components/Button'
import { Icon } from '../../shared/components/Icon'
import { AppSwitcher } from '../../layout/AppSwitcher'
import { useState } from 'react'
import type { AppContextValue, DirectoryState } from '../../app/appContext'
import { APP_TABS, appTabPath } from '../../app/navigation'

/**
 * App 上下文头：返回总览、面包屑、名称与状态、应用切换器和主内容局部导航；
 * 技术元数据（Slug / App Key / Issuer）收进可折叠区，主界面以名称/状态/动作组织。
 */
export function AppLayout() {
  const { appId = '' } = useParams<{ appId: string }>()
  const state = useAsync(`app:${appId}`, (signal) => api.getApp(appId, signal))
  const [directory, remember] = useState<{ id: string; value: DirectoryState | null } | null>(null)
  const [search, setSearch] = useState({ id: '', value: '' })
  const [switcherOpen, setSwitcherOpen] = useState(false)

  if (state.loading) return <Loading />
  if (!state.data || state.error?.isForbidden || state.error?.isUnauthorized) {
    if (state.error?.isForbidden) return <ForbiddenState error={state.error} />
    return <ErrorNotice error={state.error} onRetry={state.reload} />
  }
  const app = state.data

  return (
    <section aria-label={`应用 ${app.name}`}>
      <div className="app-context-nav">
        <Link className="btn btn-sm app-back-link" to="/apps">
          <Icon name="arrow-left" size={16} />
          返回应用
        </Link>
        <nav className="crumbs" aria-label="面包屑">
          <Link className="crumb" to="/apps">
            应用
          </Link>
          <span className="crumb-sep" aria-hidden="true">
            /
          </span>
          <span className="crumb-current">{app.name}</span>
        </nav>
      </div>

      <div className="app-head">
        <div className="app-title-row">
          <h1 className="page-title">{app.name}</h1>
          <StatusBadge status={app.status} />
          <IconButton icon="chevron-down" label="切换应用" onClick={() => setSwitcherOpen(true)} />
        </div>
        {state.refreshing ? (
          <p className="page-sub" role="status">
            正在刷新…
          </p>
        ) : null}
        <details className="app-meta-details">
          <summary className="app-meta-summary">技术详情（Slug / App Key / Issuer）</summary>
          <dl className="app-meta">
            <div className="app-meta-item">
              <dt>Slug</dt>
              <dd className="mono">{app.slug}</dd>
            </div>
            <div className="app-meta-item">
              <dt>App Key</dt>
              <dd className="mono">
                {app.app_key} <CopyButton value={app.app_key} label="复制" />
              </dd>
            </div>
            <div className="app-meta-item">
              <dt>Issuer</dt>
              <dd className="mono">
                {app.issuer} <CopyButton value={app.issuer} label="复制发行方" />
              </dd>
            </div>
            <div className="app-meta-item">
              <dt>应用管理登录链接</dt>
              <dd>
                <CopyButton
                  label="复制登录链接"
                  value={
                    window.location.origin +
                    window.location.pathname +
                    '#/login?app_key=' +
                    encodeURIComponent(app.app_key)
                  }
                />
              </dd>
            </div>
          </dl>
        </details>
      </div>

      <nav className="tabs app-tabs" aria-label="应用内导航">
        {APP_TABS.map((tab) => (
          <NavLink
            key={tab.segment}
            to={appTabPath(app.id, tab.segment)}
            end={tab.segment === ''}
            className={({ isActive }) => `tab${isActive ? ' tab-active' : ''}`}
          >
            <Icon name={tab.icon} size={16} />
            {tab.label}
          </NavLink>
        ))}
      </nav>

      {state.error ? <ErrorNotice error={state.error} onRetry={state.reload} /> : null}
      <Outlet
        context={
          {
            app,
            appFresh: !state.refreshing && !state.loading && !state.error,
            reloadApp: state.reload,
            directory: {
              value: directory?.id === app.id ? directory.value : null,
              save: (value) => remember({ id: app.id, value }),
            },
            userSearch: {
              value: search.id === app.id ? search.value : '',
              save: (value) => setSearch({ id: app.id, value }),
            },
          } satisfies AppContextValue
        }
      />

      <AppSwitcher open={switcherOpen} onClose={() => setSwitcherOpen(false)} />
    </section>
  )
}
