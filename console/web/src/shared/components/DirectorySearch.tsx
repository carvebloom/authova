import { Icon } from './Icon'
import { Button } from './Button'

interface Props {
  label: string
  hint: string
  value: string
  change: (value: string) => void
  shown: number
  total: number
  more: boolean
  remote?: boolean
  loading?: boolean
}

export function DirectorySearch({
  label,
  hint,
  value,
  change,
  shown,
  total,
  more,
  remote,
  loading,
}: Props) {
  return (
    <div className="directory-filter">
      <label className="directory-search">
        <Icon name="search" size={17} />
        <input
          type="search"
          aria-label={label}
          placeholder={hint}
          value={value}
          onChange={(e) => change(e.currentTarget.value)}
        />
      </label>
      {value && (
        <Button type="button" variant="ghost" size="sm" onClick={() => change('')}>
          清除筛选
        </Button>
      )}
      <span role="status">
        {remote ? (
          loading ? (
            '正在搜索…'
          ) : (
            '已显示 ' + shown + ' 项' + (more ? '，可加载更多' : '')
          )
        ) : (
          <>
            {more ? '仅搜索已加载项 · ' : ''}
            {value.trim() ? `匹配 ${shown} / ${total} 项` : `共 ${total} 项`}
          </>
        )}
      </span>
    </div>
  )
}
