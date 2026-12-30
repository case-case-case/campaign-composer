import { nextTick } from 'vue'
import { createRouter, type RouterHistory } from 'vue-router'
import CampaignsPage from './pages/CampaignsPage.vue'
import ComposerPage from './pages/ComposerPage.vue'
import NotFoundPage from './pages/NotFoundPage.vue'
import TrackingPage from './pages/TrackingPage.vue'

export function createAppRouter(history: RouterHistory) {
  const router = createRouter({
    history,
    // A filter in the address isn't a new page.
    scrollBehavior: (to, from, saved) => saved ?? (to.path === from.path ? false : { top: 0 }),
    // The titles say nothing about a campaign, because the browser keeps them in
    // its history.
    routes: [
      { path: '/', component: CampaignsPage, meta: { title: 'Kampanyalar' } },
      { path: '/campaigns/:id', component: ComposerPage, props: true, meta: { title: 'Kampanya taslağı' } },
      { path: '/campaigns/:id/tracking', component: TrackingPage, props: true, meta: { title: 'Onaylanan kampanya' } },
      { path: '/:any(.*)*', component: NotFoundPage, meta: { title: 'Sayfa bulunamadı' } },
    ],
  })
  router.afterEach(async (to, from, failure) => {
    if (failure) return
    document.title = String(to.meta.title)
    if (from.matched.length === 0) return // the first page, which the browser announces
    if (to.path === from.path) return // a filter, which keeps the focus
    await nextTick()
    document.querySelector('main')?.focus({ preventScroll: true })
  })
  return router
}
