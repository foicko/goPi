import '@fontsource-variable/geist'
import '@fontsource-variable/geist-mono'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import App from './App'
import './index.css'
import './theme.css'

// beui-scope 放在 body 上：组件和它们的浮层（portal 到 body 的 toast、popover）都拿得到 token 和字体。
document.body.classList.add('beui-scope')

// 跟随系统的浅色 / 深色：beui 的深色 token 挂在 .dark 上。
const dark = window.matchMedia('(prefers-color-scheme: dark)')
const applyTheme = () => document.body.classList.toggle('dark', dark.matches)
applyTheme()
dark.addEventListener('change', applyTheme)

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
