import { createApp } from 'vue'
import { createPinia } from 'pinia'
import 'element-plus/dist/index.css'
import './styles/index.scss'
import './styles/environment.scss'
import App from './App.vue'
import { router } from './router'
createApp(App).use(createPinia()).use(router).mount('#app')
