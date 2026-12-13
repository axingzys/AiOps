<template><div :id="`investigation-panel-${sessionId}`" ref="root" class="investigation-session" role="tabpanel" :aria-labelledby="`investigation-tab-${sessionId}`"><component :is="pageComponent" /></div></template>

<script setup lang="ts">
import { computed, nextTick, onActivated, onBeforeUnmount, provide, reactive, ref, type Component } from 'vue'
import { routeLocationKey, routerKey, routerViewLocationKey, useRouter, type Router, type RouteLocationNormalizedLoaded, type RouteLocationRaw } from 'vue-router'
import { investigationKind, useInvestigationWorkspace, workspaceQueryKey } from '@/stores/investigationWorkspace'
import { investigationSessionKey, type CaptureScrollPosition } from './investigationContext'

const props = defineProps<{ sessionId: string; pageComponent: Component }>()
const router = useRouter()
const store = useInvestigationWorkspace()
const tab = computed(() => store.tabs.find(tab => tab.id === props.sessionId))
const initial = tab.value!
const initialRoute = router.resolve(initial.location)
const ownRoute = computed(() => router.resolve(tab.value?.location || initial.location, initialRoute))
// useRoute normally observes the global URL, including while a page is cached.
// Provide the owning tab's route so a different tab cannot reset this page's form/results.
const isolatedRoute = reactive(Object.fromEntries(Object.keys(router.currentRoute.value).map(key => [key, computed(() => ownRoute.value[key as keyof typeof ownRoute.value])])) )
provide(routeLocationKey, isolatedRoute as unknown as RouteLocationNormalizedLoaded)
// Kubernetes has a nested RouterView below Layout. It must use the same isolated
// location, otherwise it replaces the cached log page when a trace tab opens.
provide(routerViewLocationKey, computed(() => ownRoute.value as RouteLocationNormalizedLoaded))
const active = computed(() => router.currentRoute.value.query[workspaceQueryKey] === props.sessionId && investigationKind(router.currentRoute.value.path) !== undefined)
async function navigate(location: RouteLocationRaw, replace: boolean) {
  const resolved = router.resolve(location, ownRoute.value)
  const samePage = resolved.path === initial.location.path
  const query = { ...resolved.query }
  if (samePage) {
    query[workspaceQueryKey] = props.sessionId
    if (!active.value) {
      // A request completing in the background may update its own address, never the active page.
      store.updateLocation(props.sessionId, { path: resolved.path, query, hash: resolved.hash })
      return
    }
  } else if (investigationKind(resolved.path)) {
    delete query[workspaceQueryKey]
    query.sourceWorkspace = props.sessionId
    if (investigationKind(resolved.path) === 'logging') query.newWorkspace = '1'
  }
  return router[replace ? 'replace' : 'push']({ path: resolved.path, query, hash: resolved.hash })
}
const scopedRouter = Object.create(router) as Router
scopedRouter.resolve = (location, current) => router.resolve(location, current || ownRoute.value)
scopedRouter.push = location => navigate(location, false)
scopedRouter.replace = location => navigate(location, true)
provide(routerKey, scopedRouter)
const registeredScrollAreas = new Map<HTMLElement, CaptureScrollPosition>()
provide(investigationSessionKey, {
  id: props.sessionId, owner: store.owner, active, restored: initial.restored === true, remembered: initial.remembered === true, autoQuery: initial.autoQuery === true,
  updateDraft: query => store.updateDraft(props.sessionId, query),
  registerScrollArea: (element, capture) => {
    registeredScrollAreas.set(element, capture)
    return () => { registeredScrollAreas.delete(element) }
  },
  returnToSource: () => {
    const source = store.tabs.find(tab => tab.id === initial.sourceId)
    if (!source) return false
    void router.push(source.location)
    return true
  },
})
const root = ref<HTMLElement>()
let restoreScrollPositions: (() => void)[] = []
const removeGuard = router.beforeEach(to => {
  if (router.currentRoute.value.query[workspaceQueryKey] !== props.sessionId || to.query[workspaceQueryKey] === props.sessionId || !root.value) return
  // Fullscreen viewers are teleported to the body and still belong to this tab.
  const elements = new Set([root.value.closest('.el-main'), ...root.value.querySelectorAll('*'), ...registeredScrollAreas.keys()])
  restoreScrollPositions = []
  for (const element of elements) {
    if (!(element instanceof HTMLElement) || (element.scrollHeight <= element.clientHeight && element.scrollWidth <= element.clientWidth)) continue
    const capture = registeredScrollAreas.get(element)
    if (capture) {
      const restore = capture()
      if (restore) restoreScrollPositions.push(restore)
      continue
    }
    const { scrollTop, scrollLeft } = element
    restoreScrollPositions.push(() => { element.scrollTop = scrollTop; element.scrollLeft = scrollLeft })
  }
})
onActivated(async () => {
  await nextTick()
  if (!active.value) return
  for (const restore of restoreScrollPositions.splice(0)) restore()
})
onBeforeUnmount(removeGuard)
</script>

<style scoped>
.investigation-session { min-width: 0; }
</style>
