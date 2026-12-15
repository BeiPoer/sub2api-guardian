import { createRouter, createWebHistory } from 'vue-router'

const upstreamChannelsView = () => import('@/views/UpstreamChannelsView.vue')

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'overview', component: () => import('@/views/OverviewView.vue') },
    { path: '/groups', name: 'groups', component: () => import('@/views/GroupsView.vue') },
    { path: '/channels', name: 'channels', component: () => import('@/views/ChannelsView.vue') },
    {
      path: '/upstream-channels',
      redirect: to => ({
        path: to.query.id ? '/upstream-channels/list' : '/upstream-channels/summary',
        query: to.query
      })
    },
    {
      path: '/upstream-channels/summary',
      name: 'upstream-channel-summary',
      component: upstreamChannelsView
    },
    {
      path: '/upstream-channels/list',
      name: 'upstream-channel-list',
      component: upstreamChannelsView
    },
    {
      path: '/upstream-channels/multiplier-source',
      name: 'upstream-multiplier-source',
      component: () => import('@/views/MultiplierSourceView.vue')
    },
    { path: '/policy', name: 'policy', component: () => import('@/views/PolicyView.vue') },
    { path: '/events', name: 'events', component: () => import('@/views/EventsView.vue') },
    { path: '/reports', redirect: '/reports/channel-usage' },
    {
      path: '/reports/source',
      name: 'report-source',
      component: () => import('@/views/ReportSourceView.vue')
    },
    {
      path: '/reports/notifications',
      name: 'report-notifications',
      component: () => import('@/views/ReportNotificationsView.vue')
    },
    {
      path: '/reports/channel-usage',
      name: 'channel-usage-report',
      component: () => import('@/views/ChannelUsageReportView.vue')
    },
    {
      path: '/reports/daily',
      name: 'daily-report',
      redirect: '/reports/periodic?period=daily'
    },
    {
      path: '/reports/periodic',
      name: 'periodic-report',
      component: () => import('@/views/PeriodicReportView.vue')
    },
    {
      path: '/connection',
      name: 'connection',
      component: () => import('@/views/ConnectionView.vue')
    },
    {
      path: '/tools/uploads',
      name: 'uploads',
      component: () => import('@/views/UploadsView.vue')
    },
    {
      path: '/tools/image2',
      name: 'image2',
      component: () => import('@/views/Image2View.vue')
    },
    {
      path: '/tools/model-check',
      name: 'model-check',
      component: () => import('@/views/ModelCheckView.vue')
    },
    {
      path: '/tools/memos',
      name: 'memos',
      component: () => import('@/views/MemosView.vue')
    },
    { path: '/tools/binance-payments', name: 'binance-payments', component: () => import('@/views/BinancePaymentsView.vue') },
    { path: '/account', name: 'account', component: () => import('@/views/AccountView.vue') },
    { path: '/:pathMatch(.*)*', redirect: '/' }
  ]
})

export default router
