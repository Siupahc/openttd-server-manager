<script lang="ts">
  import { onMount } from 'svelte';
  import Sidebar from './components/Sidebar.svelte';
  import ToastContainer from './components/ToastContainer.svelte';
  import Topbar from './components/Topbar.svelte';
  import { router } from './lib/router.svelte';
  import { system } from './lib/system.svelte';
  import { toasts } from './lib/toasts.svelte';
  import { ws } from './lib/ws.svelte';
  import Dashboard from './pages/Dashboard.svelte';
  import NotFound from './pages/NotFound.svelte';
  import System from './pages/System.svelte';

  const COLLAPSED_KEY = 'ottd.sidebar.collapsed';

  function readCollapsed(): boolean {
    try {
      return localStorage.getItem(COLLAPSED_KEY) === '1';
    } catch {
      return false;
    }
  }

  let drawerOpen = $state(false);
  let collapsed = $state(readCollapsed());

  function toggleCollapsed(): void {
    collapsed = !collapsed;
    try {
      localStorage.setItem(COLLAPSED_KEY, collapsed ? '1' : '0');
    } catch {
      // The preference is only a convenience; ignore unavailable storage.
    }
  }

  // Close the mobile drawer on any navigation, including back/forward.
  $effect(() => {
    void router.path;
    drawerOpen = false;
  });

  onMount(() => {
    const cleanups = [
      router.start(),
      system.watch(),
      ws.on('error', ({ data }) => {
        const message =
          typeof data === 'object' && data !== null && 'message' in data
            ? String(data.message)
            : undefined;
        toasts.error('Server error', message);
      }),
    ];
    system.load();
    ws.connect();
    return () => {
      ws.disconnect();
      for (const cleanup of cleanups) cleanup();
    };
  });
</script>

<svelte:head>
  <title>{router.route.title} · OpenTTD Server Manager</title>
</svelte:head>

<svelte:window
  onkeydown={(event) => {
    if (event.key === 'Escape') drawerOpen = false;
  }}
/>

<Sidebar
  open={drawerOpen}
  {collapsed}
  onclose={() => (drawerOpen = false)}
  ontogglecollapse={toggleCollapsed}
/>

<div
  class="flex min-h-screen flex-col transition-[padding] duration-200 motion-reduce:transition-none {collapsed
    ? 'lg:pl-16'
    : 'lg:pl-64'}"
>
  <Topbar title={router.route.title} menuOpen={drawerOpen} onmenu={() => (drawerOpen = true)} />
  <main class="mx-auto w-full max-w-7xl flex-1 p-4 sm:p-6">
    {#if router.route.name === 'dashboard'}
      <Dashboard />
    {:else if router.route.name === 'system'}
      <System />
    {:else}
      <NotFound />
    {/if}
  </main>
</div>

<ToastContainer />
