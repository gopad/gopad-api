import { computed } from 'vue'
import { useRoute } from 'vue-router'

export function useBreadcrumbs() {
  const route = useRoute()

  const breadcrumbs = computed(() => {
    const res: { name: string; url: string }[] = []

    res.push({
      name: String(route.name ?? ''),
      url: route.path,
    })

    return res
  })

  return { breadcrumbs }
}
