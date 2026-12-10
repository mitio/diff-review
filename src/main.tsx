import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import './styles.css';
import { App, Home } from './ui/App.tsx';
import { startRouter, useRoute } from './ui/router.ts';
import { installTooltips } from './ui/tooltips.ts';
import { toast } from './ui/store.ts';

startRouter();
// After an update the server no longer has this page's lazy chunks.
window.addEventListener('vite:preloadError', () => toast('diff-review was updated: reload the page to finish', true));
installTooltips();

function Root() {
  const ref = useRoute(s => s.ref);
  return ref ? <App reviewRef={ref} /> : <Home />;
}

createRoot(document.getElementById('root')!).render(
  <StrictMode><Root /></StrictMode>,
);
