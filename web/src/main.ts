import { mount } from 'svelte';
import App from './App.svelte';
// Self-hosted fonts of both themes. Browsers only download the faces a page
// actually renders, so the inactive theme costs nothing but binary size.
import '@fontsource/barlow/400.css';
import '@fontsource/barlow/500.css';
import '@fontsource/barlow/600.css';
import '@fontsource/barlow-condensed/600.css';
import '@fontsource/barlow-condensed/700.css';
import '@fontsource/barlow-condensed/800.css';
import '@fontsource-variable/jetbrains-mono';
import '@fontsource-variable/space-grotesk';
import '@fontsource/space-mono/400.css';
import '@fontsource/space-mono/700.css';
import '@fontsource-variable/pixelify-sans';
import '@fontsource/silkscreen/400.css';
import '@fontsource/vt323/400.css';
import './app.css';

const target = document.getElementById('app');
if (!target) {
  throw new Error('Missing #app mount element');
}

export default mount(App, { target });
