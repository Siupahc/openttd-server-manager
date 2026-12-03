/** Minimal History API router. */

export type RouteName = 'dashboard' | 'system' | 'not-found';

export interface Route {
  name: RouteName;
  title: string;
}

const ROUTES: ReadonlyMap<string, Route> = new Map<string, Route>([
  ['/', { name: 'dashboard', title: 'Dashboard' }],
  ['/system', { name: 'system', title: 'System & Diagnostics' }],
]);

const NOT_FOUND: Route = { name: 'not-found', title: 'Page not found' };

function normalizePath(pathname: string): string {
  return pathname.replace(/\/+$/, '') || '/';
}

class Router {
  #path = $state(normalizePath(window.location.pathname));
  #route = $derived(ROUTES.get(this.#path) ?? NOT_FOUND);

  get path(): string {
    return this.#path;
  }

  get route(): Route {
    return this.#route;
  }

  /** Follows browser back/forward navigation. Returns a cleanup function. */
  start(): () => void {
    const sync = (): void => {
      this.#path = normalizePath(window.location.pathname);
    };
    window.addEventListener('popstate', sync);
    sync();
    return () => window.removeEventListener('popstate', sync);
  }

  navigate(to: string, options: { replace?: boolean } = {}): void {
    const url = new URL(to, window.location.origin);
    const target = `${url.pathname}${url.search}${url.hash}`;
    const current = `${window.location.pathname}${window.location.search}${window.location.hash}`;
    if (target === current) return;
    if (options.replace) window.history.replaceState(null, '', target);
    else window.history.pushState(null, '', target);
    this.#path = normalizePath(url.pathname);
    window.scrollTo(0, 0);
  }
}

export const router = new Router();

/**
 * Action turning an internal `<a href>` into a client-side navigation while
 * keeping native behaviour for modified clicks and new tabs.
 */
export function link(node: HTMLAnchorElement): { destroy: () => void } {
  const onClick = (event: MouseEvent): void => {
    if (event.defaultPrevented || event.button !== 0) return;
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    if (node.target && node.target !== '_self') return;
    if (node.origin !== window.location.origin) return;
    event.preventDefault();
    router.navigate(node.href);
  };
  node.addEventListener('click', onClick);
  return { destroy: () => node.removeEventListener('click', onClick) };
}
