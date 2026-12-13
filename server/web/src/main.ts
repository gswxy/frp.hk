import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'

import App from './App.vue'
import { bootState, setUnauthorizedHandler, store } from './lib/store'
import { initTheme } from './lib/theme'
import { syncDocumentLang } from './i18n'
import LoginView from './views/LoginView.vue'
import SetupView from './views/SetupView.vue'
import WorkspaceView from './views/WorkspaceView.vue'

import './styles/main.css'

initTheme()
// The i18n module already detected the locale (localStorage, then navigator);
// just reflect it on <html lang>.
syncDocumentLang()

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'workspace', component: WorkspaceView },
    { path: '/login', name: 'login', component: LoginView },
    { path: '/setup', name: 'setup', component: SetupView },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach((to) => {
  if (to.path === '/setup') {
    return store.setupRequired ? true : { path: '/' }
  }
  if (store.setupRequired) return { path: '/setup' }
  if (to.path === '/login') {
    return store.authed ? { path: '/' } : true
  }
  return store.authed ? true : { path: '/login' }
})

setUnauthorizedHandler(() => {
  void router.replace('/login')
})

async function start(): Promise<void> {
  try {
    await bootState()
  } catch {
    // State endpoint unreachable: still mount so the UI can render errors.
    store.booted = true
  }
  createApp(App).use(router).mount('#app')
}

void start()
