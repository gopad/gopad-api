import { defineStore } from 'pinia'
import { ref } from 'vue'
import {
  createProfileToken,
  deleteProfileToken,
  listProfileTokens,
  type AccessToken,
  type CreateAccessTokenBody,
} from '../../../client'

export const useAccessTokensStore = defineStore('accessTokens', () => {
  const items = ref<AccessToken[]>([])
  const isLoading = ref(false)
  const error = ref<string | null>(null)
  // The secret of the token that was just created, it is shown once and
  // dropped when the dialog is closed.
  const secret = ref<string | null>(null)

  async function load() {
    isLoading.value = true
    error.value = null

    try {
      const { data, error: failure } = await listProfileTokens({
        query: { sort: 'created_at', order: 'desc', limit: 100 },
      })

      if (failure || !data) {
        error.value = failure?.message ?? 'Failed to load the access tokens'
        return
      }

      items.value = data.tokens
    } catch (e) {
      error.value =
        e instanceof Error ? e.message : 'Failed to load the access tokens'
    } finally {
      isLoading.value = false
    }
  }

  async function create(body: CreateAccessTokenBody): Promise<boolean> {
    error.value = null

    try {
      const { data, error: failure } = await createProfileToken({ body })

      if (failure || !data) {
        error.value = failure?.message ?? 'Failed to create the access token'
        return false
      }

      secret.value = data.secret
    } catch (e) {
      error.value =
        e instanceof Error ? e.message : 'Failed to create the access token'
      return false
    }

    await load()

    return true
  }

  async function revoke(id: string): Promise<boolean> {
    error.value = null

    try {
      const { error: failure } = await deleteProfileToken({
        path: { token_id: id },
      })

      if (failure) {
        error.value = failure.message ?? 'Failed to revoke the access token'
        return false
      }
    } catch (e) {
      error.value =
        e instanceof Error ? e.message : 'Failed to revoke the access token'
      return false
    }

    await load()

    return true
  }

  function dismissSecret() {
    secret.value = null
  }

  return {
    items,
    isLoading,
    error,
    secret,
    load,
    create,
    revoke,
    dismissSecret,
  }
})
