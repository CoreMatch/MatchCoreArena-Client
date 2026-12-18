import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import './index.css'

// Fonts are bundled locally (no CDN): Inter for UI text, JetBrains Mono
// for numerals, addresses and logs.
import '@fontsource/inter/400.css'
import '@fontsource/inter/500.css'
import '@fontsource/inter/600.css'
import '@fontsource/inter/700.css'
import '@fontsource/jetbrains-mono/400.css'
import '@fontsource/jetbrains-mono/500.css'
import '@fontsource/jetbrains-mono/700.css'

// One-way cleanup of pre-broker WebView credentials.
for (const key of ['access_token', 'refresh_token']) {
  try { localStorage.removeItem(key) } catch { /* storage disabled */ }
}

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
)
