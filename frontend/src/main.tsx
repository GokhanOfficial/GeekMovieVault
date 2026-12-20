import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import App from './App'
import '@fontsource-variable/sofia-sans'
import '@fontsource-variable/sofia-sans-extra-condensed'
import './styles/globals.css'
import './styles/player.css'

// The app is dark-only (`<html class="dark">` is fixed in index.html). The old
// ThemeContext stored a 'tus-theme' key from a previous project; a leftover
// "light" value used to flip the whole palette to a light theme whose surfaces
// were never designed for it. Clear it once, then never read it again.
localStorage.removeItem('tus-theme')

createRoot(document.getElementById('root')!).render(
  <BrowserRouter>
    <App />
  </BrowserRouter>
)
