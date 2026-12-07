import { createApp } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import TDesign from 'tdesign-vue-next'
import 'tdesign-vue-next/dist/tdesign.css'
import '../../src/assets/theme/theme.css'
import '../../src/assets/theme/tdesign-overrides.less'
import i18n from '../../src/i18n'
import FixtureApp from './FixtureApp.vue'
import { installTDesignIconOfflineGuard } from '../../src/utils/tdesign-icon-offline'
import { initTheme, useTheme } from '../../src/composables/useTheme'
import { initFont } from '../../src/composables/useFont'

installTDesignIconOfflineGuard()
initTheme()
initFont()
i18n.global.locale.value = 'zh-CN'

const router = createRouter({
  history: createMemoryHistory(),
  routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div />' } }],
})

;(window as any).__inviteFixture = {
  t: (key: string) => i18n.global.t(key),
  setTheme: useTheme().setTheme,
}

createApp(FixtureApp).use(router).use(i18n).use(TDesign).mount('#app')
