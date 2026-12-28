<script setup lang="ts">
import { storeToRefs } from 'pinia'
import { onMounted, ref } from 'vue'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { useDeadLettersStore, type DeadLetterSort } from '../store/deadLetters'

const store = useDeadLettersStore()
const { items, total, sort, order, isLoading, error, busy, page, pages } =
  storeToRefs(store)

const columns: { key: DeadLetterSort; label: string }[] = [
  { key: 'queue', label: 'Queue' },
  { key: 'error', label: 'Error' },
  { key: 'attempts', label: 'Attempts' },
  { key: 'failed_at', label: 'Failed at' },
  { key: 'size', label: 'Size' },
]

const discarding = ref<number | null>(null)

function indicator(key: DeadLetterSort) {
  if (sort.value !== key) {
    return ''
  }

  return order.value === 'asc' ? ' \u25B2' : ' \u25BC'
}

function ariaSort(key: DeadLetterSort) {
  if (sort.value !== key) {
    return 'none'
  }

  return order.value === 'asc' ? 'ascending' : 'descending'
}

function formatDate(value: string) {
  return new Intl.DateTimeFormat('en-US', {
    dateStyle: 'medium',
    timeStyle: 'short',
  }).format(new Date(value))
}

async function confirmDiscard() {
  if (discarding.value === null) {
    return
  }

  const sequence = discarding.value

  discarding.value = null
  await store.discard(sequence)
}

onMounted(() => store.load())
</script>

<template>
  <div class="w-full">
    <div class="flex items-center justify-between py-4">
      <div>
        <h1 class="text-2xl font-bold">Dead letters</h1>
        <p class="text-sm text-muted-foreground">
          Jobs that gave up. Retry one after the cause is fixed, or cancel it to
          discard it.
        </p>
      </div>
      <Button variant="outline" :disabled="isLoading" @click="store.load()">
        Refresh
      </Button>
    </div>

    <p v-if="error" role="alert" class="mb-4 text-sm text-destructive">
      {{ error }}
    </p>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead
              v-for="column in columns"
              :key="column.key"
              :aria-sort="ariaSort(column.key)"
            >
              <button
                type="button"
                class="font-medium"
                @click="store.setSort(column.key)"
              >
                {{ column.label }}{{ indicator(column.key) }}
              </button>
            </TableHead>
            <TableHead class="text-end">Actions</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-if="isLoading && items.length === 0">
            <TableCell
              :colspan="columns.length + 1"
              class="h-24 text-center"
              data-test="loading"
            >
              Loading
            </TableCell>
          </TableRow>
          <TableRow v-else-if="items.length === 0">
            <TableCell
              :colspan="columns.length + 1"
              class="h-24 text-center"
              data-test="empty"
            >
              No dead letters
            </TableCell>
          </TableRow>
          <TableRow
            v-for="letter in items"
            v-else
            :key="letter.sequence"
            data-test="row"
          >
            <TableCell>{{ letter.queue }}</TableCell>
            <TableCell class="max-w-md truncate" :title="letter.error">
              {{ letter.error }}
            </TableCell>
            <TableCell>{{ letter.attempts }}</TableCell>
            <TableCell>{{ formatDate(letter.failed_at) }}</TableCell>
            <TableCell>{{ letter.size }} B</TableCell>
            <TableCell class="space-x-2 text-end">
              <Button
                size="sm"
                variant="outline"
                data-test="retry"
                :disabled="busy === letter.sequence"
                @click="store.retry(letter.sequence)"
              >
                Retry
              </Button>
              <Button
                size="sm"
                variant="destructive"
                data-test="cancel"
                :disabled="busy === letter.sequence"
                @click="discarding = letter.sequence"
              >
                Cancel
              </Button>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <div class="flex items-center justify-between py-4 text-sm">
      <span>{{ total }} in total</span>
      <div class="flex items-center gap-2">
        <Button
          size="sm"
          variant="outline"
          :disabled="page <= 1 || isLoading"
          @click="store.setPage(page - 1)"
        >
          Previous
        </Button>
        <span>Page {{ page }} of {{ pages }}</span>
        <Button
          size="sm"
          variant="outline"
          :disabled="page >= pages || isLoading"
          @click="store.setPage(page + 1)"
        >
          Next
        </Button>
      </div>
    </div>

    <Dialog
      :open="discarding !== null"
      @update:open="(open: boolean) => !open && (discarding = null)"
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Cancel this job?</DialogTitle>
          <DialogDescription>
            The job is removed from the dead letters and is not run again.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" @click="discarding = null">Keep it</Button>
          <Button
            variant="destructive"
            data-test="confirm"
            @click="confirmDiscard"
          >
            Cancel job
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
