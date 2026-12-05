import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { createContext, runInContext } from 'node:vm';

test('refresh models renders the update banner and only links to HTTPS releases', async () => {
  const source = readFileSync(new URL('../../plugin/sidecars/dcai_studio/main.mjs', import.meta.url), 'utf8');
  const html = runInContext(source.slice(source.indexOf('const HTML = '), source.indexOf('\nconst app = ')) + '\nHTML;', createContext());
  const [, script] = html.match(/<script>([\s\S]*?)<\/script>/);
  const elements = new Map();
  const refreshCalls = [];
  const context = createContext({
    document: {
      querySelector(selector) {
        if (!elements.has(selector)) {
          const classes = new Set(['hidden']);
          elements.set(selector, {
            checked: true,
            classList: {
              add: (name) => classes.add(name),
              remove: (name) => classes.delete(name),
              contains: (name) => classes.has(name),
              toggle: (name, enabled) => enabled ? classes.add(name) : classes.delete(name),
            },
            removeAttribute(name) { delete this[name]; },
          });
        }
        return elements.get(selector);
      },
    },
    refreshCalls,
  });
  runInContext(script.replace(/\ninit\(\);\s*$/, '\n') + `
    state.config = { providers: [{ id: 'dc-ai', enabled: true, apiKey: 'test' }] };
    state.update = { ok: true, updateAvailable: true, latestVersion: 'v0.2.2' };
    api = async (path, method) => { refreshCalls.push([path, method]); return { ok: true, models: 2 }; };
    toast = () => {};
    loadAll = async () => { renderAlerts(); renderUpdate(); };
  `, context);
  const httpsRelease = 'https://example.com/releases/v0.2.2';
  for (const [releaseUrl, expectedLink] of [[httpsRelease, httpsRelease], ['javascript:alert(1)', undefined]]) {
    context.releaseUrl = releaseUrl;
    await runInContext('state.update.releaseUrl = releaseUrl; refreshModels();', context);
    assert.equal(elements.get('#alert-update-link').href, expectedLink);
    assert.equal(elements.get('#alert-update-link').classList.contains('hidden'), !expectedLink);
  }
  assert.equal(JSON.stringify(refreshCalls), JSON.stringify([
    ['/api/dcai/refresh', 'POST'], ['/api/dcai/refresh', 'POST'],
  ]));
});
