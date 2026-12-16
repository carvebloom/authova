import { useEffect, useState } from 'react'
import * as api from '../../api/agents'
import type { Agent, AgentInstallation, AgentGrant, CreatedAgent } from '../../api/types'
import { useProtection } from '../../app/protectionState'
import { usePagedList } from '../../shared/hooks/usePagedList'
import { type AgentAction } from './AgentActionDialog'

export type View = 'agents' | 'installations' | 'grants'
export function useAgentWorkspace(appId: string, canReadPrivate: boolean) {
  const [view, setView] = useState<View>('agents')
  const [now, setNow] = useState(() => Date.now() / 1000)
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now() / 1000), 30000)
    return () => window.clearInterval(timer)
  }, [])
  const [query, setQuery] = useState({ agent_id: '', tenant_id: '', user_id: '' })
  const [draft, setDraft] = useState(query)
  const [create, setCreate] = useState(false)
  const [install, setInstall] = useState<Agent | null>(null)
  const [action, setAction] = useState<AgentAction | null>(null)
  const [secret, setSecret] = useState<CreatedAgent | null>(null)
  const [notice, setNotice] = useState('')
  const [selected, setSelected] = useState<Agent | AgentInstallation | AgentGrant | null>(null)
  const agents = usePagedList<Agent>(
    `agents:${appId}`,
    (cursor) => api.listAgents(appId, { ...(cursor ? { cursor } : {}), limit: 30 }),
    view === 'agents',
  )
  const installations = usePagedList<AgentInstallation>(
    `agent-installations:${appId}:${JSON.stringify(query)}`,
    (cursor) =>
      api.listAgentInstallations(appId, { ...query, ...(cursor ? { cursor } : {}), limit: 30 }),
    view === 'installations' && canReadPrivate,
  )
  const grants = usePagedList<AgentGrant>(
    `agent-grants:${appId}:${JSON.stringify(query)}`,
    (cursor) => api.listAgentGrants(appId, { ...query, ...(cursor ? { cursor } : {}), limit: 30 }),
    view === 'grants' && canReadPrivate,
  )
  const list = view === 'agents' ? agents : view === 'installations' ? installations : grants
  useProtection(create || install !== null || action !== null || secret !== null)
  const closeCreate = () => {
    setCreate(false)
    void agents.reload()
  }
  const created = (out: CreatedAgent) => {
    setCreate(false)
    setNotice(`Agent「${out.agent.name}」已注册。请选择「创建接入」授予具体访问范围。`)
    if (out.client_secret) setSecret(out)
    void agents.reload()
  }
  const done = () => {
    setAction(null)
    setInstall(null)
    setNotice('操作已确认。列表正在重新读取。')
    void list.reload()
  }
  return {
    view,
    setView,
    now,
    setQuery,
    draft,
    setDraft,
    create,
    setCreate,
    install,
    setInstall,
    action,
    setAction,
    secret,
    setSecret,
    notice,
    setNotice,
    selected,
    setSelected,
    agents,
    installations,
    grants,
    list,
    closeCreate,
    created,
    done,
  }
}
