import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const listProfileTokens = vi.fn()

vi.mock('../../../client', () => ({
  listProfileTokens: (...args: unknown[]) => listProfileTokens(...args),
  createProfileToken: vi.fn(),
  deleteProfileToken: vi.fn(),
}))

import AccessTokens from './AccessTokens.vue'

describe('AccessTokens', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('loads and lists the tokens of the signed in person', async () => {
    listProfileTokens.mockResolvedValue({
      data: {
        total: 1,
        limit: 100,
        offset: 0,
        tokens: [
          {
            id: 't1',
            name: 'laptop',
            prefix: 'gpt_pat_AbCd',
            kind: 'personal',
            scope: 'write',
            created_at: '2026-12-28T10:00:00Z',
          },
        ],
      },
    })

    const wrapper = mount(AccessTokens)
    await flushPromises()

    expect(wrapper.text()).toContain('Access tokens')
    expect(wrapper.find('[data-test="row"]').text()).toContain('laptop')
  })

  it('shows the error of a failed load', async () => {
    listProfileTokens.mockResolvedValue({ error: { message: 'down' } })

    const wrapper = mount(AccessTokens)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').text()).toBe('down')
  })
})
