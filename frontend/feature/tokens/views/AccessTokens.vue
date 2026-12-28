<script setup lang="ts">
import { storeToRefs } from 'pinia'
import { onMounted } from 'vue'
import TokenManager from '../components/TokenManager.vue'
import { useAccessTokensStore } from '../store/accessTokens'

const store = useAccessTokensStore()
const { items, isLoading, error, secret } = storeToRefs(store)

onMounted(() => store.load())
</script>

<template>
  <div class="w-full">
    <h1 class="text-2xl font-bold">Access tokens</h1>
    <p class="text-sm text-muted-foreground">
      Tokens let scripts and tools act as you. They can be read only, they
      expire and you can revoke them at any time. A token cannot create other
      tokens.
    </p>
    <TokenManager
      :tokens="items"
      :is-loading="isLoading"
      :error="error"
      :secret="secret"
      @create="store.create($event)"
      @revoke="store.revoke($event)"
      @dismiss="store.dismissSecret()"
    />
  </div>
</template>
