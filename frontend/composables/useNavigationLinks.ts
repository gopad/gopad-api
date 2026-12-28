import {
  Group,
  KeyRound,
  LayoutDashboard,
  OctagonAlert,
  Users,
} from 'lucide-vue-next'
import { computed, type Component } from 'vue'

// A link of the navigation. A link with a labelKey shows the translation of
// that key instead of its name.
export interface NavigationLink {
  name: string
  url: string
  icon: Component
  labelKey?: string
}

export function useNavigationLinks() {
  const links = computed<{
    general: NavigationLink[]
    admin: NavigationLink[]
  }>(() => {
    return {
      general: [
        {
          name: 'Dashboard',
          url: `/`,
          icon: LayoutDashboard,
        },
      ],
      admin: [
        {
          name: 'Users',
          url: `/admin/users`,
          icon: Users,
        },
        {
          name: 'Groups',
          url: `/admin/groups`,
          icon: Group,
        },
        {
          name: 'Service accounts',
          labelKey: 'nav.service_accounts',
          url: `/admin/service-accounts`,
          icon: KeyRound,
        },
        {
          name: 'Dead letters',
          labelKey: 'nav.dead_letters',
          url: `/admin/dead-letters`,
          icon: OctagonAlert,
        },
      ],
    }
  })

  return { links }
}
