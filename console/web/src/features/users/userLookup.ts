import { getUser, listUsers } from '../../api/endpoints'
import { E164_RE, EMAIL_RE } from '../../shared/utils/format'

const identifier = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i

export function validUserQuery(q: string) {
  return !q || identifier.test(q) || EMAIL_RE.test(q) || E164_RE.test(q)
}

export async function lookupUsers(appId: string, q: string, cursor?: string, signal?: AbortSignal) {
  if (!identifier.test(q)) return listUsers(appId, { signal, cursor, limit: 20, q: q || undefined })
  const user = await getUser(appId, q.toLowerCase(), signal)
  return { items: [user], next_cursor: null }
}
