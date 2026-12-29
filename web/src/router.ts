import { createRouter, createWebHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'
import Overview from '@/pages/Overview.vue'

// 旧网址（R-005 第 7 条）：书签、LuCI 与托盘里可能还有
const moved: RouteRecordRaw[] = [
  { path: '/bridges', redirect: '/' },
  { path: '/terminal', redirect: (to) => (typeof to.query.id === 'string' ? { name: 'serial', params: { id: to.query.id }, query: {} } : '/') },
  { path: '/routes', redirect: { name: 'subnet-new' } },
  { path: '/deploy', redirect: { name: 'settings' } },
  { path: '/:rest(.*)*', redirect: '/' },
]

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'overview', component: Overview },
    { path: '/serial/new', name: 'serial-new', component: () => import('@/pages/SerialNew.vue') },
    { path: '/serial/:id/:tab(recordings|settings)?', name: 'serial', component: () => import('@/pages/Serial.vue'), props: true },
    { path: '/forwards/new', name: 'forward-new', component: () => import('@/pages/ForwardNew.vue') },
    { path: '/forwards/:id', name: 'forward', component: () => import('@/pages/Forward.vue'), props: true },
    { path: '/usb/new', name: 'usb-new', component: () => import('@/pages/UsbNew.vue') },
    { path: '/usb/:id', name: 'usb', component: () => import('@/pages/Usb.vue'), props: true },
    { path: '/subnets/new', name: 'subnet-new', component: () => import('@/pages/SubnetNew.vue') },
    { path: '/subnets/:slug', name: 'subnet', component: () => import('@/pages/Subnet.vue'), props: true },
    { path: '/remotes/new', name: 'remote-new', component: () => import('@/pages/RemoteNew.vue') },
    { path: '/remotes/:id/serial/:device/:tab(settings)?', name: 'remote-serial', component: () => import('@/pages/RemoteSerial.vue'), props: true },
    { path: '/remotes/:id/:tab(settings)?', name: 'remote', component: () => import('@/pages/Remote.vue'), props: true },
    { path: '/tailscale/:tab(peers|settings)?', name: 'tailscale', component: () => import('@/pages/Tailscale.vue'), props: true },
    { path: '/tailcat', name: 'tailcat', component: () => import('@/pages/Tailcat.vue') },
    { path: '/direct', name: 'direct', component: () => import('@/pages/Direct.vue') },
    { path: '/access', name: 'access', component: () => import('@/pages/Access.vue') },
    { path: '/settings', name: 'settings', component: () => import('@/pages/Settings.vue') },
    { path: '/logs', name: 'logs', component: () => import('@/pages/Logs.vue') },
    { path: '/about', name: 'about', component: () => import('@/pages/About.vue') },
    ...moved,
  ],
})
