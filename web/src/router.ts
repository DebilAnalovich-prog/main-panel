import { createRouter, createWebHistory } from 'vue-router'
import { ensureSession, session } from './session'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('./views/LoginView.vue'),
      meta: { public: true, title: 'Вход' },
    },
    {
      path: '/',
      name: 'dashboard',
      component: () => import('./views/DashboardView.vue'),
      meta: { title: 'Боты' },
    },
    {
      path: '/bots/new',
      name: 'bot-new',
      component: () => import('./views/BotView.vue'),
      meta: { title: 'Новый бот' },
    },
    {
      path: '/bots/:id(\\d+)',
      name: 'bot',
      component: () => import('./views/BotView.vue'),
      meta: { title: 'Бот' },
    },
    {
      path: '/bots/:id(\\d+)/status',
      name: 'bot-status',
      component: () => import('./views/BotStatusView.vue'),
      meta: { title: 'Статус' },
    },
    {
      path: '/events',
      name: 'events',
      component: () => import('./views/EventsView.vue'),
      meta: { title: 'События' },
    },
    {
      path: '/audit',
      name: 'audit',
      component: () => import('./views/AuditView.vue'),
      meta: { title: 'Аудит' },
    },
    {
      path: '/tokens',
      name: 'tokens',
      component: () => import('./views/TokensView.vue'),
      meta: { title: 'API' },
    },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach(async (to) => {
  if (!session.ready) await ensureSession()
  if (to.meta.public) {
    if (session.user && to.name === 'login') return { name: 'dashboard' }
    return true
  }
  if (!session.user) {
    return { name: 'login', query: { next: to.fullPath } }
  }
  return true
})

router.afterEach((to) => {
  const title = typeof to.meta.title === 'string' ? to.meta.title : ''
  document.title = title ? `${title} · main-panel` : 'main-panel'
})

export default router
