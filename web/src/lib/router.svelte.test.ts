import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

/** A router of its own for each test, starting on `url`. */
async function load(url = '/') {
  window.history.replaceState(null, '', url);
  vi.resetModules();
  return import('./router.svelte');
}

/** Runs `action` and waits for the `count` popstate events it causes. */
function popstates(count: number, action: () => void): Promise<void> {
  return new Promise((resolve) => {
    let seen = 0;
    const listener = (): void => {
      seen += 1;
      if (seen < count) return;
      window.removeEventListener('popstate', listener);
      resolve();
    };
    window.addEventListener('popstate', listener);
    action();
  });
}

describe('router', () => {
  let stop: (() => void) | undefined;

  beforeEach(() => {
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
  });

  afterEach(() => {
    stop?.();
    stop = undefined;
    vi.restoreAllMocks();
    window.history.replaceState(null, '', '/');
  });

  async function start(url = '/') {
    const module = await load(url);
    stop = module.router.start();
    return module;
  }

  it.each([
    ['/', 'dashboard'],
    ['/servers/new', 'server-create'],
    ['/newgrfs', 'newgrfs'],
    ['/webhooks', 'webhooks'],
    ['/system', 'system'],
    ['/system/', 'system'],
    ['/system///', 'system'],
    ['/nope', 'not-found'],
    ['/servers', 'not-found'],
    ['/servers/a/b', 'not-found'],
    ['/status', 'not-found'],
  ])('routes %s to %s', async (url, expected) => {
    const { router } = await start(url);
    expect(router.route.name).toBe(expected);
  });

  it.each([
    ['server-detail', '/servers/a%20b%2Fc/'],
    ['public-status', '/status/a%20b%2Fc'],
  ])('decodes the id of %s', async (expected, url) => {
    const { router } = await start(url);
    expect(router.route).toMatchObject({ name: expected, params: { id: 'a b/c' } });
  });

  it.each(['/servers/%', '/servers/%E0%A4%A', '/status/%zz'])('treats %s as not found', async (url) => {
    const { router } = await start(url);
    expect(router.route.name).toBe('not-found');
  });

  it('builds encoded hrefs', async () => {
    const { serverHref, publicStatusHref } = await load();
    expect(serverHref('a b/c')).toBe('/servers/a%20b%2Fc');
    expect(publicStatusHref('a?')).toBe('/status/a%3F');
  });

  it('navigates, pushing or replacing', async () => {
    const { router } = await start();
    const length = window.history.length;
    router.navigate('/system/?tab=1');
    expect(router.path).toBe('/system');
    expect(router.search).toBe('?tab=1');
    expect(window.history.length).toBe(length + 1);
    router.navigate('/webhooks', { replace: true });
    expect(router.route.name).toBe('webhooks');
    expect(window.history.length).toBe(length + 1);
    router.navigate('/webhooks');
    expect(window.history.length).toBe(length + 1);
  });

  it('follows back and forward', async () => {
    const { router } = await start();
    router.navigate('/system');
    await popstates(1, () => window.history.back());
    expect(router.path).toBe('/');
    await popstates(1, () => window.history.forward());
    expect(router.path).toBe('/system');
  });

  it('sets and removes query parameters, undone by back', async () => {
    const { router } = await start('/system');
    router.setQuery('tab', 'a b');
    expect(router.search).toBe('?tab=a+b');
    const length = window.history.length;
    router.setQuery('tab', 'a b');
    expect(window.history.length).toBe(length);
    router.setQuery('tab', null);
    expect(router.search).toBe('');
    await popstates(1, () => window.history.back());
    expect(router.search).toBe('?tab=a+b');
    expect(router.path).toBe('/system');
  });

  describe('leave guard', () => {
    it('holds navigate() until confirmed', async () => {
      const { router } = await start();
      let dirty = true;
      const release = router.guard(() => dirty);

      router.navigate('/system');
      expect(router.leaving).toBe(true);
      expect(router.path).toBe('/');
      expect(window.location.pathname).toBe('/');
      router.cancelLeave();
      expect(router.leaving).toBe(false);
      router.confirmLeave();
      expect(router.path).toBe('/');

      router.navigate('/system');
      router.confirmLeave();
      expect(router.path).toBe('/system');
      expect(router.leaving).toBe(false);

      dirty = false;
      router.navigate('/webhooks');
      expect(router.path).toBe('/webhooks');
      dirty = true;
      release();
      router.navigate('/');
      expect(router.path).toBe('/');
    });

    it('lets forced and same-page navigations through', async () => {
      const { router } = await start();
      router.guard(() => true);
      router.navigate('/?a=1');
      expect(router.search).toBe('?a=1');
      router.navigate('/system', { force: true });
      expect(router.path).toBe('/system');
      expect(router.leaving).toBe(false);
    });

    it.each([
      ['back', -1, '/webhooks', '/system'],
      ['forward', 1, '/', '/system'],
    ])('holds a %s until confirmLeave()', async (_name, delta, origin, target) => {
      const { router } = await start();
      router.navigate('/system');
      router.navigate('/webhooks');
      // A forward starts from the first entry.
      if (delta > 0) await popstates(1, () => window.history.go(-2));
      router.guard(() => true);

      // The router moves back to the page it was on before asking.
      await popstates(2, () => window.history.go(delta));
      expect(router.leaving).toBe(true);
      expect(router.path).toBe(origin);
      expect(window.location.pathname).toBe(origin);

      router.cancelLeave();
      expect(window.location.pathname).toBe(origin);

      await popstates(2, () => window.history.go(delta));
      await popstates(1, () => router.confirmLeave());
      expect(router.path).toBe(target);
      expect(window.location.pathname).toBe(target);
      expect(router.leaving).toBe(false);
    });
  });

  describe('link action', () => {
    async function click(init: MouseEventInit, target = '') {
      const { router, link } = await start();
      const anchor = document.createElement('a');
      anchor.href = '/system';
      anchor.target = target;
      const action = link(anchor);
      const event = new MouseEvent('click', { cancelable: true, ...init });
      // Keeps jsdom from attempting a real navigation.
      let prevented = false;
      anchor.addEventListener('click', (clicked) => {
        prevented = clicked.defaultPrevented;
        clicked.preventDefault();
      });
      anchor.dispatchEvent(event);
      action.destroy();
      return { prevented, path: router.path };
    }

    it('turns a plain click into a navigation', async () => {
      await expect(click({})).resolves.toEqual({ prevented: true, path: '/system' });
    });

    it.each([
      ['a middle click', { button: 1 }, ''],
      ['a modified click', { ctrlKey: true }, ''],
      ['a new tab', {}, '_blank'],
    ])('leaves %s to the browser', async (_name, init, target) => {
      await expect(click(init, target)).resolves.toEqual({ prevented: false, path: '/' });
    });
  });
});
