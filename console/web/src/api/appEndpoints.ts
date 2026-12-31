import { readView } from './recoverableRead'
import { apiFetch, ApiError } from './client'
import type {
  App,
  AppInput,
  AppPatch,
  KeyRevoked,
  ListResponse,
  ResourceConfig,
  ResourceLimits,
  ResourcePolicyPatch,
  SigningKeyPage,
  VersionedReason,
} from './types'
import { unknownAcknowledgement, type ListOptions } from './endpointShared'

// ---- 应用 ----

export function listApps(options: ListOptions = {}, signal?: AbortSignal) {
  return readView<ListResponse<App>>('/apps', {
    ...(signal ? { signal } : {}),
    query: { cursor: options.cursor, limit: options.limit },
  })
}

/**
 * 创建应用。契约要求 Idempotency-Key：同一 payload 重试必须复用同一键（服务端去重），
 * payload 变化或创建成功后必须更换新键。若缺省，BFF 会为每次 POST 生成随机键，
 * 结果未知时的重试将产生重复应用。
 */
function appChanged<T>(value: T): T {
  window.dispatchEvent(new Event('authova:apps-changed'))
  return value
}

export function createApp(input: AppInput, idempotencyKey: string) {
  return apiFetch<App>('/apps', { method: 'POST', body: input, idempotencyKey }).then(appChanged)
}

export function getApp(appId: string, signal?: AbortSignal) {
  return apiFetch<App>(`/apps/${encodeURIComponent(appId)}`, { signal })
}

/** 更新应用名称 / MFA 策略；携带 config_version 乐观锁，409 须读回后再提交 */
export function updateApp(appId: string, patch: AppPatch) {
  return apiFetch<App>(`/apps/${encodeURIComponent(appId)}`, { method: 'PATCH', body: patch }).then(
    appChanged,
  )
}

export function suspendApp(appId: string, reason: string) {
  return apiFetch<null>(`/apps/${encodeURIComponent(appId)}/suspend`, {
    method: 'POST',
    body: { reason },
  }).then(appChanged)
}

export function resumeApp(appId: string, reason: string) {
  return apiFetch<null>(`/apps/${encodeURIComponent(appId)}/resume`, {
    method: 'POST',
    body: { reason },
  }).then(appChanged)
}

export function rotateKeys(appId: string, reason: string) {
  return apiFetch<null>(`/apps/${encodeURIComponent(appId)}/keys/rotate`, {
    method: 'POST',
    body: { reason },
  })
}

/**
 * 签名密钥列表与密钥配置版本（409/未知结果后的权威核对入口）。
 * 时间为 Unix 秒；返回的是密钥元数据，绝不包含私钥材料。
 */
export function listSigningKeys(appId: string) {
  return apiFetch<SigningKeyPage>(`/apps/${encodeURIComponent(appId)}/keys`)
}

/**
 * 紧急吊销指定签名密钥：立即从 JWKS 移除；吊销当前签名密钥时服务端同时生成继任者。
 * config_version 来自最近一次 GET /keys；409 或结果未知须重新读取后再决定。
 */
export async function revokeSigningKey(appId: string, keyId: string, input: VersionedReason) {
  const value = await apiFetch<unknown>(
    `/apps/${encodeURIComponent(appId)}/keys/${encodeURIComponent(keyId)}/revoke`,
    { method: 'POST', body: input },
  )
  const data = value as KeyRevoked | null
  if (
    !data ||
    data.key_id !== keyId ||
    typeof data.new_key_id !== 'string' ||
    data.new_key_id === keyId ||
    data.config_version !== input.config_version + 1
  )
    unknownAcknowledgement()
  return data
}

// ---- 应用资源限额 ----

/** 应用资源限额（配置值与当前生效值）；生效并发可因服务端预留全局容量低于配置值 */
const RESOURCE_KEYS: (keyof ResourceLimits)[] = [
  'http_concurrency',
  'kdf_concurrency',
  'db_concurrency',
  'requests_per_second',
  'email_challenges_per_hour',
  'sms_challenges_per_hour',
]
function validResourceConfig(data: ResourceConfig | null): data is ResourceConfig {
  return (
    !!data &&
    Number.isSafeInteger(data.config_version) &&
    data.config_version > 0 &&
    data.concurrency_scope === 'per_process' &&
    data.counter_scope === 'shared_limiter' &&
    data.propagation_seconds === 5 &&
    !!data.limits &&
    !!data.effective_limits &&
    RESOURCE_KEYS.every(
      (key) =>
        Number.isSafeInteger(data.limits[key]) &&
        data.limits[key] >= 1 &&
        Number.isSafeInteger(data.effective_limits[key]) &&
        data.effective_limits[key] >= 1 &&
        data.effective_limits[key] <= data.limits[key],
    )
  )
}
export async function getResourcePolicy(appId: string) {
  const data = await apiFetch<ResourceConfig>(`/apps/${encodeURIComponent(appId)}/resource-policy`)
  if (!validResourceConfig(data))
    throw new ApiError({
      status: 502,
      code: 'invalid_response',
      detail: '资源预算响应不完整，请重新读取。',
    })
  return data
}

/**
 * 更新资源限额（完整六项 + config_version 乐观锁 + reason）。
 * 响应缺少关键确认字段视为结果未知：冻结并读回核对，绝不自动重放。
 */
export async function updateResourcePolicy(appId: string, patch: ResourcePolicyPatch) {
  const value = await apiFetch<unknown>(`/apps/${encodeURIComponent(appId)}/resource-policy`, {
    method: 'PATCH',
    body: patch,
  })
  const data = value as ResourceConfig | null
  const limitsOk =
    data?.limits &&
    Object.entries(patch.limits).every(
      ([key, value]) => data.limits[key as keyof typeof data.limits] === value,
    )
  const effectiveOk =
    data?.effective_limits &&
    Object.keys(patch.limits).every((key) => {
      const v = data.effective_limits[key as keyof ResourceLimits]
      return Number.isSafeInteger(v) && v >= 1
    })
  if (
    !validResourceConfig(data) ||
    data.config_version !== patch.config_version + 1 ||
    !limitsOk ||
    !effectiveOk ||
    data.concurrency_scope !== 'per_process' ||
    data.counter_scope !== 'shared_limiter' ||
    data.propagation_seconds !== 5
  )
    unknownAcknowledgement()
  return data
}
