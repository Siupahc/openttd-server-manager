<script lang="ts">
  import Compass from '@lucide/svelte/icons/compass';
  import { link, router } from '../lib/router.svelte';
</script>

<section class="py-20 text-center">
  <Compass class="mx-auto size-10 text-zinc-600" />
  <p class="mt-4 font-mono text-sm text-zinc-500">404</p>
  <h2 class="mt-1 text-xl font-semibold text-zinc-50">This track leads nowhere</h2>
  <p class="mt-2 text-sm text-zinc-400">
    There is no page at <code class="font-mono break-all text-zinc-300">{router.path}</code>.
  </p>
  <a href="/" use:link class="btn mt-6 border-zinc-700 bg-zinc-800/60 hover:bg-zinc-800">
    Back to Dashboard
  </a>
</section>
