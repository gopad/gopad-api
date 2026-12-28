import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const listDeadLetters = vi.fn()
const retryDeadLetter = vi.fn()
const discardDeadLetter = vi.fn()

vi.mock('../../../client', () => ({
  listDeadLetters: (...args: unknown[]) => listDeadLetters(...args),
  retryDeadLetter: (...args: unknown[]) => retryDeadLetter(...args),
  discardDeadLetter: (...args: unknown[]) => discardDeadLetter(...args),
}))

import DeadLetters from './DeadLetters.vue'

const letter = {
  sequence: 7,
  queue: 'mail',
  error: 'mailbox full',
  attempts: 5,
  failed_at: '2026-12-28T10:00:00Z',
  size: 12,
}

function page(items: unknown[]) {
  return {
    data: { total: items.length, limit: 25, offset: 0, dead_letters: items },
  }
}

describe('DeadLetters', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    document.body.innerHTML = ''
  })

  it('shows the empty state', async () => {
    listDeadLetters.mockResolvedValue(page([]))

    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.find('[data-test="empty"]').text()).toBe('No dead letters')
  })

  it('shows the error of a failed load', async () => {
    listDeadLetters.mockResolvedValue({ error: { message: 'queue is down' } })

    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').text()).toBe('queue is down')
  })

  it('lists the dead letters', async () => {
    listDeadLetters.mockResolvedValue(page([letter]))

    const wrapper = mount(DeadLetters)
    await flushPromises()

    const row = wrapper.find('[data-test="row"]')

    expect(row.text()).toContain('mail')
    expect(row.text()).toContain('mailbox full')
    expect(row.text()).toContain('5')
    expect(wrapper.text()).toContain('1 in total')
  })

  it('sorts on the server when a header is clicked', async () => {
    listDeadLetters.mockResolvedValue(page([letter]))

    const wrapper = mount(DeadLetters)
    await flushPromises()

    const header = wrapper
      .findAll('th button')
      .find((b) => b.text().startsWith('Queue'))
    await header!.trigger('click')
    await flushPromises()

    expect(listDeadLetters).toHaveBeenLastCalledWith({
      query: { sort: 'queue', order: 'asc', limit: 25, offset: 0 },
    })
  })

  it('retries a dead letter', async () => {
    listDeadLetters.mockResolvedValue(page([letter]))
    retryDeadLetter.mockResolvedValue({ data: {} })

    const wrapper = mount(DeadLetters)
    await flushPromises()

    await wrapper.find('[data-test="retry"]').trigger('click')
    await flushPromises()

    expect(retryDeadLetter).toHaveBeenCalledWith({ path: { sequence: 7 } })
  })

  it('asks before it cancels a dead letter', async () => {
    listDeadLetters.mockResolvedValue(page([letter]))
    discardDeadLetter.mockResolvedValue({ data: {} })

    const wrapper = mount(DeadLetters, { attachTo: document.body })
    await flushPromises()

    await wrapper.find('[data-test="cancel"]').trigger('click')
    await flushPromises()

    expect(discardDeadLetter).not.toHaveBeenCalled()

    const confirm = document.body.querySelector(
      '[data-test="confirm"]'
    ) as HTMLElement

    expect(confirm).not.toBeNull()

    confirm.click()
    await flushPromises()

    expect(discardDeadLetter).toHaveBeenCalledWith({ path: { sequence: 7 } })

    wrapper.unmount()
  })
})
