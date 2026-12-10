import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
// Imported through the module graph so Vite HMR-updates and cache-busts it,
// unlike a public/ stylesheet linked from index.html.
import './styles.css'

ReactDOM.createRoot(document.getElementById('root') as HTMLElement).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
)
