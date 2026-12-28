import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = {
  listServiceAccounts: vi.fn(),
  createServiceAccount: vi.fn(),
  updateServiceAccount: vi.fn(),
  deleteServiceAccount: vi.fn(),
  listServiceAccountTokens: vi.fn(),
  createServiceAccountToken: vi.fn(),
  deleteServiceAccountToken: vi.fn(),
}

vi.mock('../../../client', () => ({
  listServiceAccounts: (...a: unknown[]) => api.listServiceAccounts(...a),
  createServiceAccount: (...a: unknown[]) => api.createServiceAccount(...a),
  updateServiceAccount: (...a: unknown[]) => api.updateServiceAccount(...a),
  deleteServiceAccount: (...a: unknown[]) => api.deleteServiceAccount(...a),
  listServiceAccountTokens: (...a: unknown[]) =>
    api.listServiceAccountTokens(...a),
  createServiceAccountToken: (...a: unknown[]) =>
    api.createServiceAccountToken(...a),
  deleteServiceAccountToken: (...a: unknown[]) =>
    api.deleteServiceAccountToken(...a),
}))

import { useServiceAccountsStore } from './serviceAccounts'

const account = { id: 'a1', username: 'deploy-bot', active: true }

describe('useServiceAccountsStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    api.listServiceAccounts.mockResolvedValue({
      data: { total: 1, limit: 100, offset: 0, service_accounts: [account] },
    })
    api.listServiceAccountTokens.mockResolvedValue({
      data: { total: 0, limit: 100, offset: 0, tokens: [] },
    })
  })

  it('loads the accounts', async () => {
    const store = useServiceAccountsStore()
    await store.load()

    expect(store.items).toEqual([account])
    expect(store.isLoading).toBe(false)
  })

  it('keeps the error of a failed load', async () => {
    api.listServiceAccounts.mockResolvedValue({ error: { message: 'no' } })

    const store = useServiceAccountsStore()
    await store.load()

    expect(store.error).toBe('no')
    expect(store.isLoading).toBe(false)
  })

  it('creates an account and reloads', async () => {
    api.createServiceAccount.mockResolvedValue({ data: account })

    const store = useServiceAccountsStore()

    expect(await store.create('deploy-bot', 'Deploy bot')).toBe(true)
    expect(api.createServiceAccount).toHaveBeenCalledWith({
      body: { username: 'deploy-bot', fullname: 'Deploy bot' },
    })
    expect(api.listServiceAccounts).toHaveBeenCalledTimes(1)
  })

  it('reports a failed create', async () => {
    api.createServiceAccount.mockResolvedValue({
      error: { message: 'is already taken' },
    })

    const store = useServiceAccountsStore()

    expect(await store.create('deploy-bot')).toBe(false)
    expect(store.error).toBe('is already taken')
  })

  it('deactivates an account', async () => {
    api.updateServiceAccount.mockResolvedValue({ data: account })

    const store = useServiceAccountsStore()

    expect(await store.setActive(account, false)).toBe(true)
    expect(api.updateServiceAccount).toHaveBeenCalledWith({
      path: { service_account_id: 'a1' },
      body: { active: false },
    })
  })

  it('manages the tokens of the selected account', async () => {
    api.createServiceAccountToken.mockResolvedValue({
      data: { token: {}, secret: 'gpt_sat_secret' },
    })
    api.deleteServiceAccountToken.mockResolvedValue({ data: {} })

    const store = useServiceAccountsStore()

    expect(await store.createToken({ name: 'x' })).toBe(false)

    await store.select(account)
    expect(api.listServiceAccountTokens).toHaveBeenCalledTimes(1)

    expect(await store.createToken({ name: 'ci' })).toBe(true)
    expect(api.createServiceAccountToken).toHaveBeenCalledWith({
      path: { service_account_id: 'a1' },
      body: { name: 'ci' },
    })
    expect(store.secret).toBe('gpt_sat_secret')

    expect(await store.revokeToken('t1')).toBe(true)
    expect(api.deleteServiceAccountToken).toHaveBeenCalledWith({
      path: { service_account_id: 'a1', token_id: 't1' },
    })

    await store.select(null)
    expect(store.tokens).toEqual([])
    expect(store.secret).toBeNull()
  })

  it('deletes an account and drops its selection', async () => {
    api.deleteServiceAccount.mockResolvedValue({ data: {} })

    const store = useServiceAccountsStore()
    await store.select(account)

    expect(await store.remove(account)).toBe(true)
    expect(store.selected).toBeNull()
  })

  it('reports a rejected request', async () => {
    api.deleteServiceAccount.mockRejectedValue(new Error('network'))

    const store = useServiceAccountsStore()

    expect(await store.remove(account)).toBe(false)
    expect(store.error).toBe('network')
  })
})
