import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const listProfileTokens = vi.fn()
const createProfileToken = vi.fn()
const deleteProfileToken = vi.fn()

vi.mock('../../../client', () => ({
  listProfileTokens: (...args: unknown[]) => listProfileTokens(...args),
  createProfileToken: (...args: unknown[]) => createProfileToken(...args),
  deleteProfileToken: (...args: unknown[]) => deleteProfileToken(...args),
}))

import { useAccessTokensStore } from './accessTokens'

const token = {
  id: 't1',
  name: 'laptop',
  prefix: 'gpt_pat_AbCd',
  kind: 'personal',
  scope: 'write',
  created_at: '2026-12-28T10:00:00Z',
}

describe('useAccessTokensStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    listProfileTokens.mockResolvedValue({
      data: { total: 1, limit: 100, offset: 0, tokens: [token] },
    })
  })

  it('loads the tokens', async () => {
    const store = useAccessTokensStore()
    await store.load()

    expect(store.items).toEqual([token])
    expect(store.isLoading).toBe(false)
    expect(store.error).toBeNull()
  })

  it('keeps the error of a failed load', async () => {
    listProfileTokens.mockResolvedValue({ error: { message: 'nope' } })

    const store = useAccessTokensStore()
    await store.load()

    expect(store.error).toBe('nope')
  })

  it('keeps the error of a rejected request', async () => {
    listProfileTokens.mockRejectedValue(new Error('network'))

    const store = useAccessTokensStore()
    await store.load()

    expect(store.error).toBe('network')
  })

  it('creates a token and keeps its secret until dismissed', async () => {
    createProfileToken.mockResolvedValue({
      data: { ...token, token: 'gpt_pat_secret' },
    })

    const store = useAccessTokensStore()

    expect(await store.create({ name: 'laptop', scope: 'read' })).toBe(true)
    expect(createProfileToken).toHaveBeenCalledWith({
      body: { name: 'laptop', scope: 'read' },
    })
    expect(store.secret).toBe('gpt_pat_secret')
    expect(listProfileTokens).toHaveBeenCalledTimes(1)

    store.dismissSecret()
    expect(store.secret).toBeNull()
  })

  it('reports a failed create without a secret', async () => {
    createProfileToken.mockResolvedValue({ error: { message: 'too long' } })

    const store = useAccessTokensStore()

    expect(await store.create({ name: 'x' })).toBe(false)
    expect(store.error).toBe('too long')
    expect(store.secret).toBeNull()
  })

  it('revokes a token and reloads', async () => {
    deleteProfileToken.mockResolvedValue({ data: {} })

    const store = useAccessTokensStore()

    expect(await store.revoke('t1')).toBe(true)
    expect(deleteProfileToken).toHaveBeenCalledWith({
      path: { token_id: 't1' },
    })
    expect(listProfileTokens).toHaveBeenCalledTimes(1)
  })

  it('reports a failed revoke', async () => {
    deleteProfileToken.mockResolvedValue({ error: { message: 'gone' } })

    const store = useAccessTokensStore()

    expect(await store.revoke('t1')).toBe(false)
    expect(store.error).toBe('gone')
  })
})
