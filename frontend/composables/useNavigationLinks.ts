import {
  Group,
  KeyRound,
  LayoutDashboard,
  Skull,
  Users,
  Bot,
} from 'lucide-vue-next'
import { computed } from 'vue'

export function useNavigationLinks() {
  const links = computed(() => {
    return {
      general: [
        {
          name: 'Dashboard',
          url: `/`,
          icon: LayoutDashboard,
        },
        {
          name: 'Access tokens',
          url: `/profile/tokens`,
          icon: KeyRound,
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
          url: `/admin/service-accounts`,
          icon: Bot,
        },
        {
          name: 'Dead letters',
          url: `/admin/dead-letters`,
          icon: Skull,
        },
      ],
    }
  })

  return { links }
}
