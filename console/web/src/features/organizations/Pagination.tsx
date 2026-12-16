import { type PagedListState } from '../../shared/hooks/usePagedList'
import { Loading } from '../../shared/components/States'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { LoadMore } from '../../shared/components/LoadMore'

export function Pagination<T>({ list }: { list: PagedListState<T> }) {
  if (list.loading) return <Loading />
  if (list.error) return <ErrorNotice error={list.error} onRetry={list.reload} />
  return (
    <>
      {list.loadMoreError && <ErrorNotice error={list.loadMoreError} />}
      <LoadMore
        nextCursor={list.nextCursor}
        loading={list.loadingMore}
        onLoadMore={list.loadMore}
      />
    </>
  )
}
