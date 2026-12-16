import { apiFetch, ApiError } from './client'
import type {
  AppLoginResponse,
  AuditEvent,
  CreatedOperator,
  CreateOperatorInput,
  ListResponse,
  OperatorPatch,
  OperatorPasswordPatch,
  OperatorUpdated,
  PlatformOperator,
  SessionInfo,
} from './types'
import { type ListOptions } from './endpointShared'

// ---- 会话 ----

export function login(input: { email: string; password: string; totp: string }) {
  // 登录失败的 401 是凭据错误，不触发全局“会话失效”处理
  return apiFetch<SessionInfo>('/login', {
    method: 'POST',
    body: input,
    skipUnauthorizedHandler: true,
  })
}

/** App 管理入口：换取真实 App OIDC + PKCE + MFA 流程的重定向地址 */
export function appLogin(appKey: string) {
  return apiFetch<AppLoginResponse>('/app-login', {
    method: 'POST',
    body: { app_key: appKey },
    skipUnauthorizedHandler: true,
  })
}

export function fetchMe() {
  return apiFetch<SessionInfo>('/me')
}

export function logout() {
  // 主动登出由 signOut 自行清理本地状态，不走全局 401 处理
  return apiFetch<null>('/logout', {
    method: 'POST',
    skipUnauthorizedHandler: true,
    expectedStatus: 204,
  })
}

// ---- 审计 ----

export function listAudit(appId: string, options: ListOptions = {}) {
  return apiFetch<ListResponse<AuditEvent>>(`/apps/${encodeURIComponent(appId)}/audit`, {
    query: { cursor: options.cursor, limit: options.limit },
  })
}

// ---- 平台运营账号（App 级管理员不可见） ----

export function listPlatformOperators(options: ListOptions = {}) {
  return apiFetch<ListResponse<PlatformOperator>>('/platform/operators', {
    query: { cursor: options.cursor, limit: options.limit },
  })
}

export function createPlatformOperator(input: CreateOperatorInput) {
  return apiFetch<CreatedOperator>('/platform/operators', { method: 'POST', body: input })
}

export function updatePlatformOperator(operatorId: string, patch: OperatorPatch) {
  return apiFetch<OperatorUpdated>(`/platform/operators/${encodeURIComponent(operatorId)}`, {
    method: 'PATCH',
    body: patch,
  })
}

/** Passwords stay in this request only; never store them as pending mutations. */
export async function updatePlatformOperatorPassword(
  operatorId: string,
  patch: OperatorPasswordPatch,
) {
  const result = await apiFetch<OperatorUpdated>(
    `/platform/operators/${encodeURIComponent(operatorId)}`,
    {
      method: 'PATCH',
      body: patch,
    },
  )
  if (result?.updated !== true)
    throw new ApiError({ status: 0, detail: '改密结果未确认，请勿重复提交。' })
  return result
}
