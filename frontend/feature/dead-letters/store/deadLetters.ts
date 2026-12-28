import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import {
  discardDeadLetter,
  listDeadLetters,
  retryDeadLetter,
  type DeadLetter,
} from '../../../client'

export type DeadLetterSort =
  'sequence' | 'queue' | 'attempts' | 'failed_at' | 'size' | 'error'

export const useDeadLettersStore = defineStore('deadLetters', () => {
  const items = ref<DeadLetter[]>([])
  const total = ref(0)
  const limit = ref(25)
  const offset = ref(0)
  const sort = ref<DeadLetterSort>('failed_at')
  const order = ref<'asc' | 'desc'>('desc')
  const isLoading = ref(false)
  const error = ref<string | null>(null)
  const busy = ref<number | null>(null)

  const page = computed(() => Math.floor(offset.value / limit.value) + 1)
  const pages = computed(() =>
    Math.max(1, Math.ceil(total.value / limit.value))
  )

  async function load() {
    isLoading.value = true
    error.value = null

    try {
      const { data, error: failure } = await listDeadLetters({
        query: {
          sort: sort.value,
          order: order.value,
          limit: limit.value,
          offset: offset.value,
        },
      })

      if (failure || !data) {
        error.value = failure?.message ?? 'Failed to load the dead letters'
        return
      }

      items.value = data.dead_letters
      total.value = data.total

      // The last page can vanish after a retry or a discard.
      if (items.value.length === 0 && offset.value > 0) {
        offset.value = Math.max(0, (pages.value - 1) * limit.value)
        await load()
      }
    } catch (e) {
      error.value =
        e instanceof Error ? e.message : 'Failed to load the dead letters'
    } finally {
      isLoading.value = false
    }
  }

  async function setSort(column: DeadLetterSort) {
    if (sort.value === column) {
      order.value = order.value === 'asc' ? 'desc' : 'asc'
    } else {
      sort.value = column
      order.value = 'asc'
    }

    offset.value = 0
    await load()
  }

  async function setPage(next: number) {
    const bounded = Math.min(Math.max(1, next), pages.value)

    offset.value = (bounded - 1) * limit.value
    await load()
  }

  async function act(
    sequence: number,
    call: typeof retryDeadLetter | typeof discardDeadLetter
  ): Promise<boolean> {
    busy.value = sequence
    error.value = null

    try {
      const { error: failure } = await call({ path: { sequence } })

      if (failure) {
        error.value = failure.message ?? 'The action failed'
        return false
      }
    } catch (e) {
      error.value = e instanceof Error ? e.message : 'The action failed'
      return false
    } finally {
      busy.value = null
    }

    await load()

    return true
  }

  function retry(sequence: number) {
    return act(sequence, retryDeadLetter)
  }

  function discard(sequence: number) {
    return act(sequence, discardDeadLetter)
  }

  return {
    items,
    total,
    limit,
    offset,
    sort,
    order,
    isLoading,
    error,
    busy,
    page,
    pages,
    load,
    setSort,
    setPage,
    retry,
    discard,
  }
})
