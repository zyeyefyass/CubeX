import { createApp } from 'vue'
import './style.css'
import App from './App.vue'

const app = createApp(App)
app.config.errorHandler = (err) => {
  // 防御弱网或离线瞬态异常导致白屏，统一降级记录
  console.warn('[CubeX Deployer] Handled UI runtime notice:', err?.message || err)
}
app.mount('#deployer-app')
