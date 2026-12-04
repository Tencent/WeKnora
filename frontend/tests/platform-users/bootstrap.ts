import { createApp } from 'vue'
import TDesign from 'tdesign-vue-next'
import 'tdesign-vue-next/es/style/index.css'
import i18n from '../../src/i18n'
import FixtureApp from './FixtureApp.vue'
i18n.global.locale.value = 'en-US'
;(window as any).__platformFixture = { t: (key: string) => i18n.global.t(key) }
createApp(FixtureApp).use(i18n).use(TDesign).mount('#app')
