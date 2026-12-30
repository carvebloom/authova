import { useEffect, useState } from 'react'
import { listOrganizations } from '../../api/organizations'
import { usePagedList } from '../../shared/hooks/usePagedList'

export function useOrganizationSearch(activeOnly = false) {
  const [query, setQuery] = useState('')
  const [term, setTerm] = useState('')
  const pending = query.trim() !== term
  useEffect(() => {
    if (!pending) return
    const timer = window.setTimeout(() => setTerm(query.trim()), 250)
    return () => window.clearTimeout(timer)
  }, [query, pending])
  const list = usePagedList(
    JSON.stringify(['organizations', activeOnly, term]),
    (cursor) => listOrganizations(cursor, term, activeOnly),
    !pending,
  )
  return { list, pending, query, setQuery }
}
