/** Minimal History API router. */

export type Route =
  | { name: 'dashboard'; title: string }
  | { name: 'server-create'; title: string }
  | { name: 'server-detail'; title: string; params: { id: string } }
  | { name: 'public-status'; title: string; params: { id: string } }
  | { name: 'newgrfs'; title: string }
  | { name: 'webhooks'; title: string }
  | { name: 'system'; title: string }
  | { name: 'not-found'; title: string };

export type RouteName = Route['name'];

const STATIC_ROUTES: ReadonlyMap<string, Route> = new Map<string, Route>([
  ['/', { name: 'dashboard', title: 'Dashboard' }],
  ['/servers/new', { name: 'server-create', title: 'Create Server' }],
  ['/newgrfs', { name: 'newgrfs', title: 'NewGRF Library' }],
  ['/webhooks', { name: 'webhooks', title: 'Webhooks & Notifications' }],
  ['/system', { name: 'system', title: 'System & Diagnostics' }],
]);

const NOT_FOUND: Route = { name: 'not-found', title: 'Page not found' };

const SERVER_PATH = /^\/servers\/([^/]+)$/;
const PUBLIC_STATUS_PATH = /^\/status\/([^/]+)$/;

function decodeSegment(segment: string): string | null {
  try {
    return decodeURIComponent(segment);
  } catch {
    return null;
  }
}

function matchRoute(path: string): Route {
  const fixed = STATIC_ROUTES.get(path);
  if (fixed) return fixed;
  const publicSegment = PUBLIC_STATUS_PATH.exec(path)?.[1];
  if (publicSegment !== undefined) {
    const id = decodeSegment(publicSegment);
    return id === null ? NOT_FOUND : { name: 'public-status', title: 'Server status', params: { id } };
  }
  const segment = SERVER_PATH.exec(path)?.[1];
  const id = segment === undefined ? null : decodeSegment(segment);
  return id === null ? NOT_FOUND : { name: 'server-detail', title: 'Server', params: { id } };
}

export function serverHref(id: string): string {
  return `/servers/${encodeURIComponent(id)}`;
}

/** The public, login-free status page of a server. */
export function publicStatusHref(id: string): string {
  return `/status/${encodeURIComponent(id)}`;
}

function normalizePath(pathname: string): string {
  return pathname.replace(/\/+$/, '') || '/';
}

class Router {
  #path = $state(normalizePath(window.location.pathname));
  #route = $derived(matchRoute(this.#path));
  #search = $state(window.location.search);

  get path(): string {
    return this.#path;
  }

  get route(): Route {
    return this.#route;
  }

  /** Query string of the current URL, including its `?`. */
  get search(): string {
    return this.#search;
  }

  /** Follows browser back/forward navigation. Returns a cleanup function. */
  start(): () => void {
    const sync = (): void => {
      this.#path = normalizePath(window.location.pathname);
      this.#search = window.location.search;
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
    this.#search = url.search;
    window.scrollTo(0, 0);
  }

  /**
   * Sets or, with `null`, removes a query parameter of the current page without
   * adding a history entry or scrolling.
   */
  setQuery(name: string, value: string | null): void {
    const url = new URL(window.location.href);
    if (value === null) url.searchParams.delete(name);
    else url.searchParams.set(name, value);
    window.history.replaceState(window.history.state, '', `${url.pathname}${url.search}${url.hash}`);
    this.#search = url.search;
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
