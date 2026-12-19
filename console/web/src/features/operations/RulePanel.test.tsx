import { afterEach, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { readRule, saveRule } from '../../api/governance'
import { jsonResponse, stubFetch, makeSession, renderWithSession } from '../../test/utils'
import { RulePanel } from './RulePanel'

afterEach(() => vi.unstubAllGlobals())
const principal = '00000000-0000-4000-8000-000000000001'
const rule = { principal, revision: 2, profile: 'security' as const, expires: 1 }
it('全局与单人策略不能混用，临时策略必须提供到期时间', async () => {
  for (const delta of [
    { principal: '' },
    { profile: 'strict' },
    { profile: 'typo' },
    { expires: 0 },
    { expires: 1.5 },
    { revision: 0 },
    { profile: 'default' },
  ]) {
    const result = { ...rule, ...delta }
    stubFetch(() => jsonResponse(result))
    await expect(readRule('/jobs', result.principal, new AbortController().signal)).rejects.toThrow(
      '权限策略不匹配',
    )
  }
})
it('保存策略核对原请求的精确到期秒，过期时间差一秒也不能提示成功', async () => {
  for (const offset of [1, 0]) {
    const { calls } = stubFetch(({ body }) =>
      jsonResponse({
        ...rule,
        expires: (body as { expires: number }).expires + offset,
        revision: 3,
      }),
    )
    const result = saveRule('/jobs', rule, principal, 'security', 1, '风险处置')
    if (offset) await expect(result).rejects.toMatchObject({ code: 'outcome_unknown' })
    else await expect(result).resolves.toBeUndefined()
    expect(calls).toHaveLength(1)
  }
})
it('已过期授权明确显示当前只读，取消后不更改权限', async () => {
  const user = userEvent.setup()
  const { calls } = stubFetch(({ url }) =>
    jsonResponse(
      url.includes(principal)
        ? rule
        : { profile: 'default', expires: 0, revision: 0, principal: '' },
    ),
  )
  renderWithSession(<RulePanel path="/jobs" />, makeSession())
  await user.click(screen.getByText('限制应用管理员的操作权限'))
  await user.type(screen.getByLabelText('应用管理员用户 ID'), principal)
  await user.click(screen.getByText('读取限制'))
  expect(await screen.findByText('当前限制 · 只读')).toBeInTheDocument()
  expect(screen.getByText(/已过期/)).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: '申诉处理' }))
  const dialog = within(screen.getByRole('dialog'))
  expect(dialog.getByText(/风险处置 → 新配置：申诉处理/)).toBeInTheDocument()
  await user.click(dialog.getByText('取消'))
  expect(calls.every((c) => c.method === 'GET')).toBe(true)
})
