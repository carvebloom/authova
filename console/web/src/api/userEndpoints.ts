import { apiFetch, ApiError } from './client'
import type { AdminRole, EnableUserInput, ListResponse, User, UserSession } from './types'
import { unknownAcknowledgement, type ListOptions } from './endpointShared'

// ---- 用户 ----

export interface ListUsersOptions extends ListOptions {
  q?: string
  signal?: AbortSignal
}

export function listUsers(appId: string, options: ListUsersOptions = {}) {
  return apiFetch<ListResponse<User>>(`/apps/${encodeURIComponent(appId)}/users`, {
    signal: options.signal,
    query: { cursor: options.cursor, limit: options.limit, q: options.q },
  })
}

export async function getUser(appId: string, userId: string, signal?: AbortSignal) {
  const user = await apiFetch<User>(
    `/apps/${encodeURIComponent(appId)}/users/${encodeURIComponent(userId)}`,
    { signal },
  )
  if (user?.app_id !== appId || user.id !== userId)
    throw new ApiError({ status: 502, detail: '返回的用户与当前查询不符' })
  return user
}

export async function disableUser(appId: string, userId: string, reason: string) {
  const result = await apiFetch<{ disabled: boolean }>(
    `/apps/${encodeURIComponent(appId)}/users/${encodeURIComponent(userId)}/disable`,
    { method: 'POST', body: { reason }, expectedStatus: 200 },
  )
  if (result?.disabled !== true) unknownAcknowledgement()
}

/**
 * 恢复已禁用用户（已删除用户不可恢复）。携带读取到的 session_epoch 做并发校验；
 * 恢复后旧会话保持撤销，用户需重新登录。409/结果未知须 GET 读回后再决定。
 */
export async function enableUser(appId: string, userId: string, input: EnableUserInput) {
  const value = await apiFetch<unknown>(
    `/apps/${encodeURIComponent(appId)}/users/${encodeURIComponent(userId)}/enable`,
    { method: 'POST', body: input },
  )
  const data = value as User | null
  if (
    !data ||
    data.app_id !== appId ||
    data.id !== userId ||
    data.status !== 'active' ||
    data.session_epoch !== input.session_epoch + 1
  )
    unknownAcknowledgement()
  return data
}

/** 设置/撤销用户的固定 App 管理员角色（role 为空串即撤销）；仅 owner 可调用 */
export async function setAppAdministrator(
  appId: string,
  userId: string,
  role: AdminRole | '',
  reason: string,
) {
  const result = await apiFetch<{ user_id: string; role: string }>(
    `/apps/${encodeURIComponent(appId)}/administrators/${encodeURIComponent(userId)}`,
    { method: 'PUT', body: { role, reason }, expectedStatus: 200 },
  )
  if (result?.user_id !== userId || result.role !== role) unknownAcknowledgement()
}

export function listUserSessions(appId: string, userId: string, options: ListOptions = {}) {
  return apiFetch<ListResponse<UserSession>>(
    `/apps/${encodeURIComponent(appId)}/users/${encodeURIComponent(userId)}/sessions`,
    { query: { cursor: options.cursor, limit: options.limit } },
  )
}

export function revokeUserSession(
  appId: string,
  userId: string,
  sessionId: string,
  reason: string,
) {
  return apiFetch<null>(
    `/apps/${encodeURIComponent(appId)}/users/${encodeURIComponent(userId)}/sessions/${encodeURIComponent(sessionId)}`,
    { method: 'DELETE', body: { reason }, expectedStatus: 204 },
  )
}
