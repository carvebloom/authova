import type { Connection } from '../../api/types'
import { Button } from '../../shared/components/Button'
import { CopyButton } from '../../shared/components/CopyButton'
import { StatusBadge } from '../../shared/components/StatusBadge'
import { providerLabel } from '../../shared/utils/providers'

type Props = {
  connections: Connection[]
  availability: string | null
  canMutate: boolean
  isEditBlocked: (connection: Connection) => boolean
  onEdit: (connection: Connection) => void
}

export function ConnectionTable({
  connections,
  availability,
  canMutate,
  isEditBlocked,
  onEdit,
}: Props) {
  return (
    <div className="table-scroll" role="region" aria-label="登录连接列表，可横向滚动" tabIndex={0}>
      <table className="table table-connections">
        <thead>
          <tr>
            <th scope="col">名称</th>
            <th scope="col">类型</th>
            <th scope="col">Issuer</th>
            <th scope="col">Client ID</th>
            <th scope="col">状态</th>
            {canMutate ? (
              <th scope="col">
                <span className="visually-hidden">操作</span>
              </th>
            ) : null}
          </tr>
        </thead>
        <tbody>
          {connections.map((conn) => (
            <tr key={conn.id}>
              <td data-label="名称">{conn.name}</td>
              <td data-label="类型">{providerLabel(conn.provider_type)}</td>
              <td data-label="Issuer" className="mono" title={conn.issuer}>
                {conn.issuer}
              </td>
              <td data-label="Client ID" className="mono" title={conn.client_id}>
                {conn.client_id} <CopyButton value={conn.client_id} label="复制 ID" />
              </td>
              <td data-label="状态">
                <StatusBadge status={conn.status} />
                {conn.status === 'active' && availability ? (
                  <p className="cell-sub">{availability}</p>
                ) : null}
              </td>
              {canMutate ? (
                <td data-label="操作" className="table-actions">
                  <Button size="sm" disabled={isEditBlocked(conn)} onClick={() => onEdit(conn)}>
                    编辑
                  </Button>
                </td>
              ) : null}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
