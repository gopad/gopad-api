import { defineStore } from 'pinia'
import { ref } from 'vue'
import {
  createServiceAccount,
  createServiceAccountToken,
  deleteServiceAccount,
  deleteServiceAccountToken,
  listServiceAccounts,
  listServiceAccountTokens,
  updateServiceAccount,
  type AccessToken,
  type CreateAccessTokenBody,
  type ServiceAccount,
} from '../../../client'

function message(failure: { message?: string } | undefined, fallback: string) {
  return failure?.message ?? fallback
}

export const useServiceAccountsStore = defineStore('serviceAccounts', () => {
  const items = ref<ServiceAccount[]>([])
  const tokens = ref<AccessToken[]>([])
  const selected = ref<ServiceAccount | null>(null)
  const isLoading = ref(false)
  const error = ref<string | null>(null)
  const secret = ref<string | null>(null)

  async function guard<T>(
    fallback: string,
    run: () => Promise<{ data?: T; error?: { message?: string } }>
  ): Promise<T | undefined> {
    error.value = null

    try {
      const { data, error: failure } = await run()

      if (failure || data === undefined) {
        error.value = message(failure, fallback)
        return undefined
      }

      return data
    } catch (e) {
      error.value = e instanceof Error ? e.message : fallback
      return undefined
    }
  }

  async function load() {
    isLoading.value = true

    const data = await guard('Failed to load the service accounts', () =>
      listServiceAccounts({ query: { limit: 100 } })
    )

    if (data) {
      items.value = data.service_accounts
    }

    isLoading.value = false
  }

  async function create(username: string, fullname?: string) {
    const data = await guard('Failed to create the service account', () =>
      createServiceAccount({ body: { username, fullname } })
    )

    if (!data) {
      return false
    }

    await load()

    return true
  }

  async function setActive(account: ServiceAccount, active: boolean) {
    const data = await guard('Failed to update the service account', () =>
      updateServiceAccount({
        path: { service_account_id: account.id },
        body: { active },
      })
    )

    if (!data) {
      return false
    }

    await load()

    return true
  }

  async function remove(account: ServiceAccount) {
    const data = await guard('Failed to delete the service account', () =>
      deleteServiceAccount({ path: { service_account_id: account.id } })
    )

    if (!data) {
      return false
    }

    if (selected.value?.id === account.id) {
      selected.value = null
      tokens.value = []
    }

    await load()

    return true
  }

  async function select(account: ServiceAccount | null) {
    selected.value = account
    tokens.value = []
    secret.value = null

    if (account) {
      await loadTokens()
    }
  }

  async function loadTokens() {
    if (!selected.value) {
      return
    }

    const id = selected.value.id

    const data = await guard('Failed to load the access tokens', () =>
      listServiceAccountTokens({
        path: { service_account_id: id },
        query: { sort: 'created_at', order: 'desc', limit: 100 },
      })
    )

    if (data) {
      tokens.value = data.tokens
    }
  }

  async function createToken(body: CreateAccessTokenBody) {
    if (!selected.value) {
      return false
    }

    const id = selected.value.id

    const data = await guard('Failed to create the access token', () =>
      createServiceAccountToken({ path: { service_account_id: id }, body })
    )

    if (!data) {
      return false
    }

    secret.value = data.secret

    await loadTokens()

    return true
  }

  async function revokeToken(tokenId: string) {
    if (!selected.value) {
      return false
    }

    const id = selected.value.id

    const data = await guard('Failed to revoke the access token', () =>
      deleteServiceAccountToken({
        path: { service_account_id: id, token_id: tokenId },
      })
    )

    if (!data) {
      return false
    }

    await loadTokens()

    return true
  }

  function dismissSecret() {
    secret.value = null
  }

  return {
    items,
    tokens,
    selected,
    isLoading,
    error,
    secret,
    load,
    create,
    setActive,
    remove,
    select,
    loadTokens,
    createToken,
    revokeToken,
    dismissSecret,
  }
})
