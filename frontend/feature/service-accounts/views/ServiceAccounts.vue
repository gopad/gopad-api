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
import { Input } from '@/components/ui/input'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import TokenManager from '../../tokens/components/TokenManager.vue'
import type { ServiceAccount } from '../../../client'
import { useServiceAccountsStore } from '../store/serviceAccounts'

const store = useServiceAccountsStore()
const { items, tokens, selected, isLoading, error, secret } = storeToRefs(store)

const creating = ref(false)
const username = ref('')
const fullname = ref('')
const deleting = ref<ServiceAccount | null>(null)

async function submit() {
  const name = username.value.trim()

  if (name.length < 3) {
    return
  }

  if (await store.create(name, fullname.value.trim() || undefined)) {
    username.value = ''
    fullname.value = ''
    creating.value = false
  }
}

async function confirmDelete() {
  const account = deleting.value

  deleting.value = null

  if (account) {
    await store.remove(account)
  }
}

onMounted(() => store.load())
</script>

<template>
  <div class="w-full">
    <div class="flex items-center justify-between py-4">
      <div>
        <h1 class="text-2xl font-bold">Service accounts</h1>
        <p class="text-sm text-muted-foreground">
          Accounts for CI and scripts. They cannot sign in, they act through
          access tokens only.
        </p>
      </div>
      <Button data-test="new" @click="creating = true">New account</Button>
    </div>

    <p
      v-if="error && !selected"
      role="alert"
      class="mb-4 text-sm text-destructive"
    >
      {{ error }}
    </p>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Full name</TableHead>
            <TableHead>Active</TableHead>
            <TableHead class="text-end">Actions</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-if="isLoading && items.length === 0">
            <TableCell colspan="4" class="h-24 text-center" data-test="loading">
              Loading
            </TableCell>
          </TableRow>
          <TableRow v-else-if="items.length === 0">
            <TableCell colspan="4" class="h-24 text-center" data-test="empty">
              No service accounts
            </TableCell>
          </TableRow>
          <TableRow
            v-for="account in items"
            v-else
            :key="account.id"
            data-test="row"
          >
            <TableCell>{{ account.username }}</TableCell>
            <TableCell>{{ account.fullname }}</TableCell>
            <TableCell>{{ account.active ? 'Yes' : 'No' }}</TableCell>
            <TableCell class="space-x-2 text-end">
              <Button
                size="sm"
                variant="outline"
                data-test="tokens"
                @click="store.select(account)"
              >
                Tokens
              </Button>
              <Button
                size="sm"
                variant="outline"
                data-test="toggle"
                @click="store.setActive(account, !account.active)"
              >
                {{ account.active ? 'Deactivate' : 'Activate' }}
              </Button>
              <Button
                size="sm"
                variant="destructive"
                data-test="delete"
                @click="deleting = account"
              >
                Delete
              </Button>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <section v-if="selected" class="mt-8" data-test="token-section">
      <h2 class="text-xl font-bold">Tokens of {{ selected.username }}</h2>
      <TokenManager
        :tokens="tokens"
        :is-loading="false"
        :error="error"
        :secret="secret"
        @create="store.createToken($event)"
        @revoke="store.revokeToken($event)"
        @dismiss="store.dismissSecret()"
      />
    </section>

    <Dialog
      :open="creating"
      @update:open="(open: boolean) => !open && (creating = false)"
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New service account</DialogTitle>
          <DialogDescription>
            It gets no rights of its own besides the ones granted to it.
          </DialogDescription>
        </DialogHeader>
        <form class="grid gap-4" @submit.prevent="submit">
          <label class="grid gap-1 text-sm">
            Name
            <Input v-model="username" data-test="username" required />
          </label>
          <label class="grid gap-1 text-sm">
            Full name (optional)
            <Input v-model="fullname" data-test="fullname" />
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
      :open="deleting !== null"
      @update:open="(open: boolean) => !open && (deleting = null)"
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Delete this service account?</DialogTitle>
          <DialogDescription>
            <strong>{{ deleting?.username }}</strong> and all its tokens are
            removed, whatever uses them stops working.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" @click="deleting = null">Keep it</Button>
          <Button
            variant="destructive"
            data-test="confirm"
            @click="confirmDelete"
          >
            Delete
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
