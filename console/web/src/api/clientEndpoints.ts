import { apiFetch, ApiError } from './client'
import type {
  Client,
  ClientInput,
  ClientPatch,
  ClientSecretRotateInput,
  ClientSecretRotated,
  CreatedClient,
  ListResponse,
  VersionedReason,
} from './types'
import { unknownAcknowledgement, type ListOptions } from './endpointShared'

// ---- 客户端 ----

export function listClients(appId: string, options: ListOptions = {}) {
  return apiFetch<ListResponse<Client>>(`/apps/${encodeURIComponent(appId)}/clients`, {
    query: { cursor: options.cursor, limit: options.limit },
  })
}

/** 创建客户端；幂等键规则同 createApp。confidential 类型的 client_secret 仅此响应返回一次。 */
export function createClient(appId: string, input: ClientInput, idempotencyKey: string) {
  return apiFetch<CreatedClient>(`/apps/${encodeURIComponent(appId)}/clients`, {
    method: 'POST',
    body: input,
    idempotencyKey,
  })
}

export function getClient(appId: string, clientId: string) {
  return apiFetch<Client>(
    `/apps/${encodeURIComponent(appId)}/clients/${encodeURIComponent(clientId)}`,
  )
}

export function updateClient(appId: string, clientId: string, patch: ClientPatch) {
  return apiFetch<Client>(
    `/apps/${encodeURIComponent(appId)}/clients/${encodeURIComponent(clientId)}`,
    { method: 'PATCH', body: patch },
  )
}

/**
 * 轮换机密客户端密钥：响应中的 client_secret 仅此一次返回，GET 永不返回密钥。
 * grace_seconds=0 表示旧密钥立即失效；>0 表示旧密钥在宽限期内继续可用。
 * 无幂等回放：409 或结果未知时必须 GET 读回客户端，版本号上升即视为可能已生效。
 */
export async function rotateClientSecret(
  appId: string,
  clientId: string,
  input: ClientSecretRotateInput,
) {
  const value = await apiFetch<unknown>(
    `/apps/${encodeURIComponent(appId)}/clients/${encodeURIComponent(clientId)}/secret/rotate`,
    { method: 'POST', body: input },
  )
  const data = value as Partial<ClientSecretRotated> | null
  const current = data?.client
  if (
    !data ||
    !current ||
    current.app_id !== appId ||
    current.client_id !== clientId ||
    current.kind !== 'confidential' ||
    current.system === true ||
    current.config_version !== input.config_version + 1 ||
    typeof data.client_secret !== 'string' ||
    data.client_secret.length === 0 ||
    data.client_secret.length > 4096 ||
    typeof data.previous_secret_expires_at !== 'number' ||
    !Number.isSafeInteger(data.previous_secret_expires_at) ||
    data.previous_secret_expires_at < 0 ||
    current.previous_secret_expires_at !== data.previous_secret_expires_at
  ) {
    // The mutation may have committed. Never render a fabricated secret or
    // mistake an invalid acknowledgement for a definite failure to retry.
    throw new ApiError({
      status: 503,
      code: 'outcome_unknown',
      detail: '密钥轮换响应不完整，请读取客户端当前状态核对；系统不会自动重试。',
    })
  }
  return data as ClientSecretRotated
}

/** 显式撤销仍在宽限期内的旧客户端密钥；宽限期内服务端拒绝新的轮换，须先撤销或等待过期 */
export async function revokePreviousClientSecret(
  appId: string,
  clientId: string,
  input: VersionedReason,
) {
  const value = await apiFetch<unknown>(
    `/apps/${encodeURIComponent(appId)}/clients/${encodeURIComponent(clientId)}/secret/revoke-previous`,
    { method: 'POST', body: input },
  )
  const data = value as Client | null
  if (
    !data ||
    data.app_id !== appId ||
    data.client_id !== clientId ||
    data.kind !== 'confidential' ||
    data.config_version !== input.config_version + 1 ||
    data.previous_secret_expires_at !== 0
  )
    unknownAcknowledgement()
  return data
}
