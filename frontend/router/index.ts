import { unref } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'

import NotFound from '@/feature/not-found/views/NotFound.vue'
import { useAuthStore } from '@/feature/auth/store/auth'

const routes = [
  {
    name: 'signin',
    path: '/auth/signin',
    component: () => import('../feature/auth/views/Signin.vue'),
  },
  {
    name: 'callback',
    path: '/auth/callback',
    component: () => import('../feature/auth/views/Callback.vue'),
  },

  {
    name: 'welcome',
    path: '/',
    component: () => import('../feature/dashboard/views/Dashboard.vue'),
    meta: { auth: true },
  },

  {
    name: 'access-tokens',
    path: '/profile/tokens',
    component: () => import('../feature/tokens/views/AccessTokens.vue'),
    meta: { auth: true },
  },

  {
    name: 'users',
    path: '/admin/users',
    component: () => import('../feature/users/views/Users.vue'),
    meta: { auth: true, admin: true },
  },
  {
    name: 'groups',
    path: '/admin/groups',
    component: () => import('../feature/groups/views/Groups.vue'),
    meta: { auth: true, admin: true },
  },
  {
    name: 'service-accounts',
    path: '/admin/service-accounts',
    component: () =>
      import('../feature/service-accounts/views/ServiceAccounts.vue'),
    meta: { auth: true, admin: true },
  },
  {
    name: 'dead-letters',
    path: '/admin/dead-letters',
    component: () => import('../feature/dead-letters/views/DeadLetters.vue'),
    meta: { auth: true, admin: true },
  },

  {
    path: '/:pathMatch(.*)*',
    name: 'NotFound',
    component: NotFound,
  },
]

const router = createRouter({
  history: createWebHistory(),
  routes,
})

router.beforeEach(async (to) => {
  const authStore = useAuthStore()

  // A session of this tab is restored before the first decision.
  await authStore.init()

  if (
    to.meta.auth &&
    !unref(authStore.isAuthenticated) &&
    to.name !== 'signin'
  ) {
    return { name: 'signin', query: { redirect: to.fullPath } }
  }

  if (to.name === 'signin' && unref(authStore.isAuthenticated)) {
    return { name: 'welcome' }
  }

  if (to.meta.admin && !unref(authStore.user.isAdmin)) {
    return { name: 'welcome' }
  }
})

export default router
