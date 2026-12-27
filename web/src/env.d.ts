/// <reference types="vite/client" />

declare module '*.vue' {
  import type { DefineComponent } from 'vue'
  const component: DefineComponent<{}, {}, any>
  export default component
}

// 在 WebView2 里才有
interface Window {
  chrome?: { webview?: { postMessage(message: string): void } }
}
