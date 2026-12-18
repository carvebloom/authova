import { afterEach, expect, it, vi } from 'vitest'
import { jsonResponse, stubFetch } from '../../test/utils'
import { changeJob, listJobs, validJob, type Job } from '../../api/reportJobs'
import { downloadCurrent } from './reportJobs'

afterEach(() => vi.unstubAllGlobals())
const job: Job = {
  kind: 'export',
  state: 'queued',
  revision: 1,
  id: 'report',
  maker: 'actor',
  expires: 1999999999,
  rows: 0,
  from: 100,
  to: 200,
}

it('拒绝重复或申请人自己的审批目标', () => {
  const review: Job = {
    ...job,
    kind: 'review',
    state: 'pending',
    command: { action: 'flag', reason: '核对', until: 0, targets: [{ id: 'one' }] },
  }
  expect(validJob(review)).toBe(true)
  for (const ids of [['one', 'one'], ['actor']]) {
    expect(
      validJob({ ...review, command: { ...review.command!, targets: ids.map((id) => ({ id })) } }),
    ).toBe(false)
  }
})
it('下一页游标必须锚定当前最后一项', async () => {
  stubFetch(() =>
    jsonResponse({
      items: [job],
      viewer: 'actor',
      owner: true,
      can_export: true,
      next_cursor: 'different',
    }),
  )
  await expect(listJobs('/jobs', '', new AbortController().signal)).rejects.toThrow(
    '任务列表格式异常',
  )
})
it('暂停回执即使版本正确也必须匹配任务与目标状态', async () => {
  const result = { ...job, revision: 2, state: 'paused' }
  for (const delta of [
    { state: 'queued' },
    { maker: 'other' },
    { expires: 1 },
    { from: 101 },
    { revision: 3 },
  ]) {
    stubFetch(() => jsonResponse({ ...result, ...delta }))
    await expect(changeJob('/jobs', { action: 'pause', job }, 1, '暂停')).rejects.toMatchObject({
      code: 'outcome_unknown',
    })
  }
  stubFetch(() => jsonResponse(result))
  await expect(changeJob('/jobs', { action: 'pause', job }, 1, '暂停')).resolves.toBeUndefined()
})
it('下载前校验报表归属、汇总和真实日历日期', async () => {
  const completed: Job = { ...job, state: 'completed' }
  for (const delta of [
    { maker: 'other' },
    { rows: 1 },
    { days: [] },
    { days: { '2026-02-31': { total: 0, disabled: 0, risk: 0, mfa: 0, appeals: 0 } } },
  ]) {
    stubFetch(() => jsonResponse({ ...completed, ...delta }))
    await expect(downloadCurrent('/jobs', completed, new AbortController().signal)).rejects.toThrow(
      /报表状态已变更|报表格式异常/,
    )
  }
})
