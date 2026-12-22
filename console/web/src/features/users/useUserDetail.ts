import { useOperationAccess } from '../operations/useOperationAccess'
import { useState } from 'react'
import * as api from '../../api/endpoints'
import { useAsync } from '../../shared/hooks/useAsync'
import { usePagedList } from '../../shared/hooks/usePagedList'
import { useAppCapabilities } from '../../app/appContext'

export function useUserDetail(appId: string, userId: string) {
  const { canMutate, canManageAdministrators } = useAppCapabilities()
  const access = useOperationAccess(appId, canMutate)
  const user = useAsync(`user:${appId}:${userId}`, (signal) => api.getUser(appId, userId, signal))
  const sessions = usePagedList(`sessions:${appId}:${userId}`, (cursor) =>
    api.listUserSessions(appId, userId, { cursor, limit: 20 }),
  )
  const [disableOpen, setDisableOpen] = useState(false)
  const [enableOpen, setEnableOpen] = useState(false)
  const [revoking, setRevoking] = useState<{ id: string } | null>(null)
  const [roleOpen, setRoleOpen] = useState(false)
  const [generation, renew] = useState(0)
  const [history, showHistory] = useState(false)
  const [notice, setNotice] = useState<string | null>(null)
  const refreshIdentity = async () => {
    const [profile, activity] = await Promise.all([user.reload(), sessions.reload()])
    return profile && activity
  }

  return {
    canMutate,
    canManageAdministrators,
    access,
    user,
    sessions,
    disableOpen,
    setDisableOpen,
    enableOpen,
    setEnableOpen,
    revoking,
    setRevoking,
    roleOpen,
    setRoleOpen,
    generation,
    renew,
    history,
    showHistory,
    notice,
    setNotice,
    refreshIdentity,
  }
}
