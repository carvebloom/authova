import { Button } from '../../shared/components/Button'
import { useState } from 'react'
import type { Client } from '../../api/types'

export function IntegrationCheck({
  issuer,
  client,
  redirect,
}: {
  issuer: string
  client: Client
  redirect: string
}) {
  const [input, edit] = useState('')
  const [result, set] = useState<string[] | null>(null)
  function compare() {
    const incorrect: string[] = []
    try {
      const value: unknown = JSON.parse(input)
      if (!value || typeof value !== 'object' || Array.isArray(value)) throw Error()
      const fields = value as Record<string, unknown>
      const expected: Record<string, string> = {
        issuer,
        client_id: client.client_id,
        redirect_uri: redirect,
        response_type: 'code',
        code_challenge_method: 'S256',
        token_endpoint_auth_method: client.kind === 'public' ? 'none' : 'client_secret_basic',
      }
      if (Object.keys(fields).some((key) => !(Object.hasOwn(expected, key) || key === 'scope')))
        throw Error()
      for (const [key, ref] of Object.entries(expected))
        if (fields[key] !== ref) incorrect.push(key)
      const scopes = typeof fields.scope === 'string' ? fields.scope.split(' ') : []
      if (
        !scopes.includes('openid') ||
        new Set(scopes).size !== scopes.length ||
        scopes.some((s) => !client.allowed_scopes.includes(s)) ||
        (scopes.includes('offline_access') && !client.grant_types.includes('refresh_token'))
      )
        incorrect.push('scope')
      set(incorrect)
    } catch {
      set(['只支持上述七项公开配置组成的 JSON 对象。'])
    }
    edit('')
  }
  return (
    <details>
      <summary>4. 在本机核对接入配置</summary>
      <p>
        仅粘贴上方格式的公开
        JSON，禁止粘贴密钥、令牌或带授权码的回调链接。内容不发送给服务器，核对后清空。
      </p>
      <textarea
        aria-label="公开登录配置"
        className="input"
        rows={6}
        autoComplete="off"
        spellCheck={false}
        maxLength={8192}
        value={input}
        onChange={(e) => {
          edit(e.target.value)
          set(null)
        }}
      />
      <Button disabled={!input || !redirect} onClick={compare}>
        核对配置
      </Button>
      {result && (
        <p role="status">
          {result.length ? '请核对 ' + result.join('、') : '公开参数匹配，仍需真实登录和验签。'}
        </p>
      )}
      <p>
        身份令牌的受众是客户端 ID。访问令牌受众为 {client.allowed_audiences?.join('、') || '未配置'}
        。普通登录不传 resource。
      </p>
    </details>
  )
}
