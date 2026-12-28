import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = {
  listServiceAccounts: vi.fn(),
  updateServiceAccount: vi.fn(),
  deleteServiceAccount: vi.fn(),
  listServiceAccountTokens: vi.fn(),
}

vi.mock('../../../client', () => ({
  listServiceAccounts: (...a: unknown[]) => api.listServiceAccounts(...a),
  updateServiceAccount: (...a: unknown[]) => api.updateServiceAccount(...a),
  deleteServiceAccount: (...a: unknown[]) => api.deleteServiceAccount(...a),
  listServiceAccountTokens: (...a: unknown[]) =>
    api.listServiceAccountTokens(...a),
  createServiceAccount: vi.fn(),
  createServiceAccountToken: vi.fn(),
  deleteServiceAccountToken: vi.fn(),
}))

import ServiceAccounts from './ServiceAccounts.vue'

const account = {
  id: 'a1',
  username: 'deploy-bot',
  fullname: 'Bot',
  active: true,
}

function list(items: unknown[]) {
  return {
    data: {
      total: items.length,
      limit: 100,
      offset: 0,
      service_accounts: items,
    },
  }
}

describe('ServiceAccounts', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    document.body.innerHTML = ''
    api.listServiceAccountTokens.mockResolvedValue({
      data: { total: 0, limit: 100, offset: 0, tokens: [] },
    })
  })

  it('shows the empty state', async () => {
    api.listServiceAccounts.mockResolvedValue(list([]))

    const wrapper = mount(ServiceAccounts)
    await flushPromises()

    expect(wrapper.find('[data-test="empty"]').text()).toBe(
      'No service accounts'
    )
  })

  it('shows the error of a failed load', async () => {
    api.listServiceAccounts.mockResolvedValue({ error: { message: 'down' } })

    const wrapper = mount(ServiceAccounts)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').text()).toBe('down')
  })

  it('lists accounts and deactivates one', async () => {
    api.listServiceAccounts.mockResolvedValue(list([account]))
    api.updateServiceAccount.mockResolvedValue({ data: account })

    const wrapper = mount(ServiceAccounts)
    await flushPromises()

    expect(wrapper.find('[data-test="row"]').text()).toContain('deploy-bot')

    await wrapper.find('[data-test="toggle"]').trigger('click')
    await flushPromises()

    expect(api.updateServiceAccount).toHaveBeenCalledWith({
      path: { service_account_id: 'a1' },
      body: { active: false },
    })
  })

  it('opens the tokens of an account', async () => {
    api.listServiceAccounts.mockResolvedValue(list([account]))

    const wrapper = mount(ServiceAccounts)
    await flushPromises()

    expect(wrapper.find('[data-test="token-section"]').exists()).toBe(false)

    await wrapper.find('[data-test="tokens"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-test="token-section"]').text()).toContain(
      'Tokens of deploy-bot'
    )
  })

  it('asks before it deletes an account', async () => {
    api.listServiceAccounts.mockResolvedValue(list([account]))
    api.deleteServiceAccount.mockResolvedValue({ data: {} })

    const wrapper = mount(ServiceAccounts, { attachTo: document.body })
    await flushPromises()

    await wrapper.find('[data-test="delete"]').trigger('click')
    await flushPromises()

    expect(api.deleteServiceAccount).not.toHaveBeenCalled()
    ;(
      document.body.querySelector('[data-test="confirm"]') as HTMLElement
    ).click()
    await flushPromises()

    expect(api.deleteServiceAccount).toHaveBeenCalledWith({
      path: { service_account_id: 'a1' },
    })

    wrapper.unmount()
  })
})
