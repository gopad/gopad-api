<script setup lang="ts">
import { reactive, ref } from 'vue'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import type { AccessToken, CreateAccessTokenBody } from '../../../client'

const props = defineProps<{
  tokens: AccessToken[]
  isLoading: boolean
  error: string | null
  // The secret of the token that was just created, shown once.
  secret: string | null
}>()

const emit = defineEmits<{
  create: [body: CreateAccessTokenBody]
  revoke: [id: string]
  dismiss: []
}>()

const creating = ref(false)
const revoking = ref<AccessToken | null>(null)
const copied = ref(false)
const copyFailed = ref(false)

const form = reactive({
  name: '',
  scope: 'write' as 'read' | 'write',
  expires: '',
})

function formatDate(value?: string) {
  if (!value) {
    return 'Never'
  }

  return new Intl.DateTimeFormat('en-US', { dateStyle: 'medium' }).format(
    new Date(value)
  )
}

function submit() {
  const name = form.name.trim()

  if (!name) {
    return
  }

  const body: CreateAccessTokenBody = { name, scope: form.scope }

  if (form.expires) {
    // The end of the chosen day, in the time of the browser.
    body.expires_at = new Date(`${form.expires}T23:59:59`).toISOString()
  }

  emit('create', body)

  form.name = ''
  form.scope = 'write'
  form.expires = ''
  creating.value = false
}

function confirmRevoke() {
  if (revoking.value) {
    emit('revoke', revoking.value.id)
  }

  revoking.value = null
}

async function copy() {
  copied.value = false
  copyFailed.value = false

  try {
    await navigator.clipboard.writeText(props.secret ?? '')
    copied.value = true
  } catch {
    copyFailed.value = true
  }
}

function dismiss() {
  copied.value = false
  copyFailed.value = false
  emit('dismiss')
}
</script>

<template>
  <div class="w-full">
    <div class="flex justify-end py-4">
      <Button data-test="new" @click="creating = true">New token</Button>
    </div>

    <p v-if="error" role="alert" class="mb-4 text-sm text-destructive">
      {{ error }}
    </p>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Token</TableHead>
            <TableHead>Scope</TableHead>
            <TableHead>Expires</TableHead>
            <TableHead>Last used</TableHead>
            <TableHead class="text-end">Actions</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-if="isLoading && tokens.length === 0">
            <TableCell colspan="6" class="h-24 text-center" data-test="loading">
              Loading
            </TableCell>
          </TableRow>
          <TableRow v-else-if="tokens.length === 0">
            <TableCell colspan="6" class="h-24 text-center" data-test="empty">
              No access tokens
            </TableCell>
          </TableRow>
          <TableRow
            v-for="token in tokens"
            v-else
            :key="token.id"
            data-test="row"
          >
            <TableCell>{{ token.name }}</TableCell>
            <TableCell class="font-mono">{{ token.prefix }}...</TableCell>
            <TableCell>
              {{ token.scope === 'read' ? 'Read only' : 'Read and write' }}
            </TableCell>
            <TableCell>{{ formatDate(token.expires_at) }}</TableCell>
            <TableCell>{{ formatDate(token.last_used_at) }}</TableCell>
            <TableCell class="text-end">
              <Button
                size="sm"
                variant="destructive"
                data-test="revoke"
                @click="revoking = token"
              >
                Revoke
              </Button>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <Dialog
      :open="creating"
      @update:open="(open: boolean) => !open && (creating = false)"
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New access token</DialogTitle>
          <DialogDescription>
            A token acts as its owner and never has more rights than the owner.
          </DialogDescription>
        </DialogHeader>
        <form class="grid gap-4" @submit.prevent="submit">
          <label class="grid gap-1 text-sm">
            Name
            <Input v-model="form.name" data-test="name" required />
          </label>
          <label class="grid gap-1 text-sm">
            Scope
            <select
              v-model="form.scope"
              data-test="scope"
              class="h-10 rounded-md border border-input bg-background px-3"
            >
              <option value="write">Read and write</option>
              <option value="read">Read only</option>
            </select>
          </label>
          <label class="grid gap-1 text-sm">
            Expires on (optional, the server limits the lifetime)
            <Input v-model="form.expires" type="date" data-test="expires" />
          </label>
          <DialogFooter>
            <Button type="button" variant="outline" @click="creating = false">
              Cancel
            </Button>
            <Button type="submit" data-test="create">Create</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="secret !== null"
      @update:open="(open: boolean) => !open && dismiss()"
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Your new access token</DialogTitle>
          <DialogDescription>
            Copy it now. It is shown only once and cannot be read again.
          </DialogDescription>
        </DialogHeader>
        <code
          class="block break-all rounded-md bg-muted p-3 text-sm"
          data-test="secret"
        >
          {{ secret }}
        </code>
        <p v-if="copied" class="text-sm" data-test="copied">Copied</p>
        <p
          v-if="copyFailed"
          class="text-sm text-destructive"
          data-test="copy-failed"
        >
          Copying failed, select the token and copy it by hand.
        </p>
        <DialogFooter>
          <Button variant="outline" data-test="copy" @click="copy">Copy</Button>
          <Button data-test="done" @click="dismiss">Done</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="revoking !== null"
      @update:open="(open: boolean) => !open && (revoking = null)"
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Revoke this token?</DialogTitle>
          <DialogDescription>
            Everything that uses
            <strong>{{ revoking?.name }}</strong> stops working at once.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" @click="revoking = null">Keep it</Button>
          <Button
            variant="destructive"
            data-test="confirm"
            @click="confirmRevoke"
          >
            Revoke
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
