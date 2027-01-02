/** Minimal History API router. */
import { msg } from './i18n.svelte';

/** Whether a page holds edits that leaving it would lose. */
type LeaveGuard = () => boolean;

interface NavigateOptions {
  replace?: boolean;
  /** Leaves without asking, whatever the guards say. */
  force?: boolean;
}

/** `title` is English: translate it with `t()` where it is shown. */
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
  ['/', { name: 'dashboard', title: msg('Dashboard') }],
  ['/servers/new', { name: 'server-create', title: msg('Create Server') }],
  ['/newgrfs', { name: 'newgrfs', title: msg('NewGRF Library') }],
  ['/webhooks', { name: 'webhooks', title: msg('Webhooks & Notifications') }],
  ['/system', { name: 'system', title: msg('System & Diagnostics') }],
]);

const NOT_FOUND: Route = { name: 'not-found', title: msg('Page not found') };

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
    return id === null ? NOT_FOUND : { name: 'public-status', title: msg('Server status'), params: { id } };
  }
  const segment = SERVER_PATH.exec(path)?.[1];
  const id = segment === undefined ? null : decodeSegment(segment);
  return id === null ? NOT_FOUND : { name: 'server-detail', title: msg('Server'), params: { id } };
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

/** Position of a history entry, as stored in its state by the router. */
function entryIndex(state: unknown): number | null {
  return typeof state === 'object' && state !== null && 'index' in state && typeof state.index === 'number'
    ? state.index
    : null;
}

class Router {
  #path = $state(normalizePath(window.location.pathname));
  #route = $derived(matchRoute(this.#path));
  #search = $state(window.location.search);

  readonly #guards = new Set<LeaveGuard>();
  /** The navigation held back until the user agrees to lose their edits. */
  #held = $state.raw<(() => void) | null>(null);
  /** Position in the history, which tells a back from a forward. */
  #index = entryIndex(window.history.state) ?? 0;
  /** What to do with the next `popstate`, when the router caused it. */
  #expecting: 'undo' | 'leave' | null = null;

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

  /** Whether the page holds edits that leaving it would lose. */
  get dirty(): boolean {
    return [...this.#guards].some((guard) => guard());
  }

  /** Whether a navigation waits for {@link confirmLeave} or {@link cancelLeave}. */
  get leaving(): boolean {
    return this.#held !== null;
  }

  /** Asks before leaving the page while `guard` holds. Returns a cleanup function. */
  guard(guard: LeaveGuard): () => void {
    this.#guards.add(guard);
    return () => {
      this.#guards.delete(guard);
    };
  }

  confirmLeave(): void {
    const proceed = this.#held;
    this.#held = null;
    proceed?.();
  }

  cancelLeave(): void {
    this.#held = null;
  }

  /** Follows browser back/forward navigation. Returns a cleanup function. */
  start(): () => void {
    const sync = (): void => {
      this.#path = normalizePath(window.location.pathname);
      this.#search = window.location.search;
    };
    const onPopState = (): void => {
      const expected = this.#expecting;
      this.#expecting = null;
      if (expected === 'undo') return;
      const index = entryIndex(window.history.state) ?? this.#index;
      const delta = index - this.#index;
      const leaves = normalizePath(window.location.pathname) !== this.#path;
      if (leaves && delta !== 0 && expected !== 'leave' && this.dirty) {
        // The browser has already moved: go back to the page, then ask.
        this.#expecting = 'undo';
        window.history.go(-delta);
        this.#held = () => {
          this.#expecting = 'leave';
          window.history.go(delta);
        };
        return;
      }
      this.#index = index;
      sync();
    };
    window.history.replaceState({ index: this.#index }, '');
    window.addEventListener('popstate', onPopState);
    sync();
    return () => window.removeEventListener('popstate', onPopState);
  }

  navigate(to: string, options: NavigateOptions = {}): void {
    const url = new URL(to, window.location.origin);
    const target = `${url.pathname}${url.search}${url.hash}`;
    const current = `${window.location.pathname}${window.location.search}${window.location.hash}`;
    if (target === current) return;
    const path = normalizePath(url.pathname);
    if (path !== this.#path && !options.force && this.dirty) {
      this.#held = () => this.navigate(to, { ...options, force: true });
      return;
    }
    if (!options.replace) this.#index += 1;
    const state = { index: this.#index };
    if (options.replace) window.history.replaceState(state, '', target);
    else window.history.pushState(state, '', target);
    this.#path = path;
    this.#search = url.search;
    window.scrollTo(0, 0);
  }

  /**
   * Sets or, with `null`, removes a query parameter of the current page without
   * scrolling. Back returns to the previous value.
   */
  setQuery(name: string, value: string | null): void {
    const url = new URL(window.location.href);
    if (value === null) url.searchParams.delete(name);
    else url.searchParams.set(name, value);
    if (url.search === window.location.search) return;
    this.#index += 1;
    window.history.pushState({ index: this.#index }, '', `${url.pathname}${url.search}${url.hash}`);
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
