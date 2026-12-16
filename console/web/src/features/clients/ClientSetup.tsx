import { IntegrationCheck } from './IntegrationCheck'
import { useState } from 'react'
import type { App, Client } from '../../api/types'
import { Button } from '../../shared/components/Button'
import { CopyButton } from '../../shared/components/CopyButton'
import { Dialog } from '../../shared/components/Dialog'

/** Only derive public login parameters from the selected App and client. */
export function ClientSetup({ app, client }: { app: App; client: Client }) {
  const [open, setOpen] = useState(false)
  if (
    client.system ||
    client.app_id !== app.id ||
    !client.client_id ||
    app.status !== 'active' ||
    client.status !== 'active' ||
    !['public', 'confidential'].includes(client.kind) ||
    !client.grant_types?.includes('authorization_code') ||
    !client.allowed_scopes?.includes('openid') ||
    !client.redirect_uris?.length ||
    !app.issuer
  )
    return null
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>
        接入指南
      </Button>
      {open && (
        <Guide
          key={JSON.stringify([app.issuer, client.client_id, client.config_version])}
          issuer={app.issuer}
          client={client}
          close={() => setOpen(false)}
        />
      )}
    </>
  )
}

function Guide({ issuer, client, close }: { issuer: string; client: Client; close: () => void }) {
  const [redirect, setRedirect] = useState(
    client.redirect_uris.length === 1 ? client.redirect_uris[0] : '',
  )
  const confidential = client.kind === 'confidential'
  const discovery = issuer + '/.well-known/openid-configuration'
  const config = JSON.stringify(
    {
      issuer,
      client_id: client.client_id,
      redirect_uri: redirect,
      response_type: 'code',
      scope: client.allowed_scopes.includes('profile') ? 'openid profile' : 'openid',
      token_endpoint_auth_method: confidential ? 'client_secret_basic' : 'none',
      code_challenge_method: 'S256',
    },
    null,
    2,
  )
  return (
    <Dialog open title="登录接入指南" onClose={close} wide>
      <section className="oidc-guide">
        <header>
          <strong>
            <bdi>{client.name}</bdi>
          </strong>
          <span>{confidential ? '机密客户端 · 服务端换码' : '公开客户端 · 无密钥'}</span>
        </header>
        <label>
          1. 确认回调地址
          <select className="input" value={redirect} onChange={(e) => setRedirect(e.target.value)}>
            {client.redirect_uris.length > 1 && <option value="">选择本次接入使用的地址</option>}
            {client.redirect_uris.map((uri) => (
              <option key={uri} value={uri}>
                {uri}
              </option>
            ))}
          </select>
        </label>
        {redirect && <code>{redirect}</code>}
        <div className="guide-line">
          <strong>2. 配置 OIDC 客户端</strong>
          {redirect && <CopyButton key={config} value={config} label="复制登录配置" />}
        </div>
        {redirect ? (
          <pre>{config}</pre>
        ) : (
          <p role="status">该客户端登记了多个地址，请先选定一个回调地址。</p>
        )}
        <p>
          {confidential
            ? '密钥请单独放入服务端的秘密管理系统，不要传给浏览器。'
            : '浏览器或移动端使用 PKCE，不要配置客户端密钥。'}
        </p>
        <div className="guide-line">
          <strong>3. 验证登录</strong>
          <CopyButton value={discovery} label="复制发现地址" />
        </div>
        <code>{discovery}</code>
        <p>
          用发现文档加载端点和公钥。每次请求生成新的 state、nonce 和 PKCE 验证串。回调时核对
          state，换码后验证 ID Token 签名、签发方、客户端 ID、有效期和 nonce。
        </p>
        <p>团队接入还需在「组织 → 成员与准入」为成员开放此客户端。业务角色由接入项目单独管理。</p>
        {redirect && (
          <IntegrationCheck key={redirect} issuer={issuer} client={client} redirect={redirect} />
        )}
      </section>
    </Dialog>
  )
}
