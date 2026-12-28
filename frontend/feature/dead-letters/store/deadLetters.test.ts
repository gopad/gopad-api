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

import { useDeadLettersStore } from './deadLetters'

const letter = {
  sequence: 7,
  queue: 'mail',
  error: 'mailbox full',
  attempts: 5,
  failed_at: '2026-12-28T10:00:00Z',
  size: 12,
}

describe('useDeadLettersStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('loads a page with the sorting of the server', async () => {
    listDeadLetters.mockResolvedValue({
      data: { total: 1, limit: 25, offset: 0, dead_letters: [letter] },
    })

    const store = useDeadLettersStore()
    await store.load()

    expect(listDeadLetters).toHaveBeenCalledWith({
      query: { sort: 'failed_at', order: 'desc', limit: 25, offset: 0 },
    })
    expect(store.items).toEqual([letter])
    expect(store.total).toBe(1)
    expect(store.isLoading).toBe(false)
    expect(store.error).toBeNull()
  })

  it('keeps the error of a failed load', async () => {
    listDeadLetters.mockResolvedValue({ error: { message: 'queue is down' } })

    const store = useDeadLettersStore()
    await store.load()

    expect(store.error).toBe('queue is down')
    expect(store.items).toEqual([])
    expect(store.isLoading).toBe(false)
  })

  it('keeps the error of a rejected request', async () => {
    listDeadLetters.mockRejectedValue(new Error('network'))

    const store = useDeadLettersStore()
    await store.load()

    expect(store.error).toBe('network')
  })

  it('sorts by a column and flips the order on the second click', async () => {
    listDeadLetters.mockResolvedValue({
      data: { total: 0, limit: 25, offset: 0, dead_letters: [] },
    })

    const store = useDeadLettersStore()

    await store.setSort('queue')
    expect(store.sort).toBe('queue')
    expect(store.order).toBe('asc')

    await store.setSort('queue')
    expect(store.order).toBe('desc')

    expect(listDeadLetters).toHaveBeenLastCalledWith({
      query: { sort: 'queue', order: 'desc', limit: 25, offset: 0 },
    })
  })

  it('moves between pages within bounds', async () => {
    listDeadLetters.mockResolvedValue({
      data: { total: 60, limit: 25, offset: 0, dead_letters: [letter] },
    })

    const store = useDeadLettersStore()
    await store.load()

    expect(store.pages).toBe(3)

    await store.setPage(3)
    expect(store.offset).toBe(50)
    expect(store.page).toBe(3)

    await store.setPage(99)
    expect(store.offset).toBe(50)

    await store.setPage(0)
    expect(store.offset).toBe(0)
  })

  it('retries and reloads', async () => {
    retryDeadLetter.mockResolvedValue({ data: {} })
    listDeadLetters.mockResolvedValue({
      data: { total: 0, limit: 25, offset: 0, dead_letters: [] },
    })

    const store = useDeadLettersStore()

    expect(await store.retry(7)).toBe(true)
    expect(retryDeadLetter).toHaveBeenCalledWith({ path: { sequence: 7 } })
    expect(listDeadLetters).toHaveBeenCalledTimes(1)
    expect(store.busy).toBeNull()
  })

  it('discards and reloads', async () => {
    discardDeadLetter.mockResolvedValue({ data: {} })
    listDeadLetters.mockResolvedValue({
      data: { total: 0, limit: 25, offset: 0, dead_letters: [] },
    })

    const store = useDeadLettersStore()

    expect(await store.discard(7)).toBe(true)
    expect(discardDeadLetter).toHaveBeenCalledWith({ path: { sequence: 7 } })
  })

  it('reports a failed action and does not reload', async () => {
    retryDeadLetter.mockResolvedValue({ error: { message: 'not found' } })

    const store = useDeadLettersStore()

    expect(await store.retry(7)).toBe(false)
    expect(store.error).toBe('not found')
    expect(listDeadLetters).not.toHaveBeenCalled()
    expect(store.busy).toBeNull()
  })
})
