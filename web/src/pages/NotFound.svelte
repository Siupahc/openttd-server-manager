<script lang="ts">
  import Compass from '@lucide/svelte/icons/compass';
  import { link, router } from '../lib/router.svelte';
</script>

<section class="py-20 text-center">
  <Compass class="mx-auto size-10 text-faint" />
  <p class="mt-4 font-mono text-sm text-subtle">404</p>
  <h2 class="mt-1 text-xl title font-semibold text-fg-strong">This track leads nowhere</h2>
  <p class="mt-2 text-sm text-muted">
    There is no page at <code class="font-mono break-all text-fg-soft">{router.path}</code>.
  </p>
  <a href="/" use:link class="btn mt-6 border-line-strong bg-raised/60 hover:bg-raised">
    Back to Dashboard
  </a>
</section>
