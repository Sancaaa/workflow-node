import { mount } from 'svelte';
import '@xyflow/svelte/dist/style.css';
import './styles/app.css';
import App from './App.svelte';

const target = document.getElementById('app');
if (!target) {
  throw new Error('missing #app mount point');
}

mount(App, { target });
