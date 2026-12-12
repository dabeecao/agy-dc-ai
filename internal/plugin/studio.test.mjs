import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { createContext, runInContext } from 'node:vm';

const source = readFileSync(new URL('../../plugin/sidecars/dcai_studio/main.mjs', import.meta.url), 'utf8');
const html = runInContext(source.slice(source.indexOf('const HTML = '), source.indexOf('\nconst app = ')) + '\nHTML;', createContext());
const [, script] = html.match(/<script>([\s\S]*?)<\/script>/);

test('offline maintenance only copies commands and requires fresh confirmation for purge', async () => {
  const markup = html.slice(html.indexOf('id="panel-settings"'), html.indexOf('</main>'));
  assert.doesNotMatch(markup, /--purge/);
  assert.match(markup, /id="uninstall-warning"[^>]*>.*permanently deletes/);
  assert.match(markup, /id="uninstall-details" hidden/);
  assert.match(markup, /<form method="dialog"[^>]*>\s*<button[^>]*autofocus>Cancel/);
  assert.doesNotMatch(source, /child_process|app\.api\([^\n]*(?:repair|uninstall|purge)/);
  const elements = new Map();
  function get(selector) {
    const id = selector.slice(1);
    assert.ok(markup.includes('id="' + id + '"'), selector);
    if (!elements.has(id)) elements.set(id, {
      textContent: markup.match(new RegExp('<code id="' + id + '"[^>]*>(.*?)</code>'))?.[1] ?? '',
      classList: { add() {}, remove() {} },
      addEventListener(event, handler) { this[event] = handler; },
      showModal() { this.open = true; },
      focus() {},
    });
    return elements.get(id);
  }
  const copied = [];
  let selected;
  const navigator = { clipboard: { writeText: async text => copied.push(text) } };
  const context = createContext({ document: { querySelector: get }, navigator,
    window: { getSelection: () => ({ selectAllChildren(code) { selected = code.textContent; } }) },
  });
  runInContext(script.replace(/\ninit\(\);\s*$/, '\nstate.offline = true; initMaintenance();'), context);
  await get('#copy-repair').click();
  const dialog = get('#uninstall-dialog');
  const command = get('#uninstall-command');
  const purge = 'agy-dc-ai uninstall --purge --yes';
  get('#review-uninstall').click();
  assert.equal(dialog.open, true);
  assert.equal(command.textContent, '');
  await get('#copy-uninstall').click();
  dialog.close();
  get('#review-uninstall').click();
  get('#reveal-uninstall').click();
  assert.equal(get('#uninstall-details').hidden, false);
  assert.equal(command.textContent, purge);
  assert.deepEqual(copied, ['agy-dc-ai repair']);
  await get('#copy-uninstall').click();
  assert.deepEqual(copied, ['agy-dc-ai repair', purge]);
  navigator.clipboard = undefined;
  await get('#copy-uninstall').click();
  assert.equal(selected, purge);
  assert.match(get('#uninstall-status').textContent, /manually/);
  dialog.close();
  assert.equal(command.textContent, '');
  get('#review-uninstall').click();
  assert.equal(get('#uninstall-details').hidden, true);
  assert.equal(get('#uninstall-status').textContent, '');
});

test('refresh models renders the update banner and only links to HTTPS releases', async () => {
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
