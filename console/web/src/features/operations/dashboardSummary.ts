import type { Row, Report } from '../../api/dashboard'

type Activity = { app: Row['app']; event: Report['recent'][number] }

// Input dates have already been checked against a shared reporting calendar.
// Keep the latest six across apps, retaining directory order on a time tie.
function includeActivity(recent: Activity[], item: Activity) {
  const index = recent.findIndex((r) => r.event.created_at < item.event.created_at)
  if (index < 0 && recent.length === 6) return
  recent.splice(index < 0 ? recent.length : index, 0, item)
  if (recent.length > 6) recent.pop()
}

export function summarize(rows: Row[]) {
  const series = rows[0]!.report.days.map(({ date }) => ({
    date,
    new: 0,
    active: 0,
    logins: 0,
    failed: 0,
    verified: 0,
  }))
  const recent: Activity[] = []
  const ranked = rows.map(({ app, report }) => {
    let added = 0
    for (const [i, day] of report.days.entries()) {
      const totals = series[i]!
      totals.new += day.new
      totals.active += day.active
      totals.logins += day.logins
      totals.failed += day.failed
      totals.verified += day.verified
      added += day.new
    }
    for (const event of report.recent) includeActivity(recent, { app, event })
    return { app, report, added }
  })
  ranked.sort((a, b) => b.added - a.added)
  return { series, recent, ranked }
}
