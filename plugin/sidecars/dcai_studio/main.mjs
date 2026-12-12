import { SidecarApp, Response } from 'sidecar_sdk';

const GATEWAY = (process.env.AGY_DC_AI_URL || 'http://127.0.0.1:24190').replace(/\/+$/, '');

async function proxyGateway(path, opts = {}, timeoutMs = 20000) {
  try {
    const res = await fetch(`${GATEWAY}${path}`, {
      ...opts,
      headers: { 'Content-Type': 'application/json', ...(opts.headers || {}) },
      signal: AbortSignal.timeout(timeoutMs),
    });
    const text = await res.text();
    let data;
    try {
      data = JSON.parse(text);
    } catch {
      data = { raw: text };
    }
    return new Response(JSON.stringify(data), {
      status: res.status,
      contentType: 'application/json; charset=utf-8',
    });
  } catch (err) {
    return new Response(JSON.stringify({ offline: true, error: String(err?.message || err) }), {
      status: 503,
      contentType: 'application/json; charset=utf-8',
    });
  }
}

const HTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>DC AI Studio</title>
<script src="/preload.js"></script>
<style>
  /*
   * Host-native styling modeled on Antigravity's Swarm aux pane.
   * Colors come from /preload.js host theme tokens (--background, --foreground,
   * --card, --secondary, --muted, --secondary-foreground, --muted-foreground,
   * --placeholder, --border, --card-border, --primary, --primary-foreground,
   * --error, --font-family, --editor-font-family) with light/dark fallbacks.
   * Monochrome hierarchy, 4px spacing scale, 11/12/13/14px type, hairlines.
   */
  :root {
    color-scheme: light;
    /* Surfaces */
    --by-bg: var(--background, #f7f7f8);
    --by-card: var(--card, #ffffff);
    --by-secondary: var(--secondary, #e6e7e9);
    --by-muted: var(--muted, #eff0f1);
    /* Text */
    --by-fg: var(--foreground, #1d1f21);
    --by-fg-2: var(--secondary-foreground, #3d4348);
    --by-fg-muted: var(--muted-foreground, #5d676f);
    --by-fg-faint: var(--placeholder, #9da5ab);
    /* Lines + accents */
    --by-border: var(--border, rgba(0, 0, 0, 0.08));
    --by-card-border: var(--card-border, rgba(0, 0, 0, 0.1));
    --by-primary: var(--primary, #007acc);
    --by-primary-fg: var(--primary-foreground, #ffffff);
    --by-error: var(--error, #cb3d3d);
    /* Status hues (no host token exists for these) */
    --by-success: #63984f;
    --by-warning: #bca136;
    /* Derived monochrome surfaces */
    --by-hover: color-mix(in srgb, var(--by-fg) 5%, transparent);
    --by-press: color-mix(in srgb, var(--by-fg) 9%, transparent);
    --by-ring: color-mix(in srgb, var(--by-primary) 70%, transparent);
    --by-line: color-mix(in srgb, var(--by-fg) 8%, transparent);
    --by-fill: color-mix(in srgb, var(--by-fg) 6%, transparent);
    --by-field: color-mix(in srgb, var(--by-fg) 4.5%, transparent);
    --by-success-soft: color-mix(in srgb, var(--by-success) 13%, transparent);
    --by-warning-soft: color-mix(in srgb, var(--by-warning) 14%, transparent);
    --by-error-soft: color-mix(in srgb, var(--by-error) 12%, transparent);
    --by-primary-soft: color-mix(in srgb, var(--by-primary) 12%, transparent);
    /* Type */
    --by-font: var(--font-family, "Google Sans Flex", "Google Sans", system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif);
    --by-mono: var(--editor-font-family, "Google Sans Code", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace);
    --text-2xs: 11px;
    --text-xs: 12px;
    --text-sm: 13px;
    --text-base: 14px;
    /* Radii */
    --r-sm: 4px;
    --r-md: 6px;
    --r-lg: 8px;
    /* Layout: 4px spacing scale, centered column on wide panes */
    --pad-x: 16px;
    --col: 760px;
    --inline: max(var(--pad-x), calc((100% - var(--col)) / 2));
  }
  @media (prefers-color-scheme: dark) {
    :root:not([data-theme-override]) {
      --by-bg: var(--background, #141517);
      --by-card: var(--card, #1c1e22);
      --by-secondary: var(--secondary, #272a30);
      --by-muted: var(--muted, #212429);
      --by-fg: var(--foreground, #e8eaed);
      --by-fg-2: var(--secondary-foreground, #c4c9d0);
      --by-fg-muted: var(--muted-foreground, #9299a3);
      --by-fg-faint: var(--placeholder, #68707a);
      --by-border: var(--border, rgba(255, 255, 255, 0.09));
      --by-card-border: var(--card-border, rgba(255, 255, 255, 0.12));
      --by-primary: var(--primary, #4ea1f3);
      --by-primary-fg: var(--primary-foreground, #0b1220);
      --by-error: var(--error, #e06363);
    }
  }
  :root[data-theme="dark"] {
    color-scheme: dark;
    --by-success: #7aae66;
    --by-warning: #cab43e;
    --by-hover: color-mix(in srgb, var(--by-fg) 6%, transparent);
    --by-press: color-mix(in srgb, var(--by-fg) 11%, transparent);
    --by-line: color-mix(in srgb, var(--by-fg) 9%, transparent);
    --by-fill: color-mix(in srgb, var(--by-fg) 8%, transparent);
    --by-field: color-mix(in srgb, var(--by-fg) 6.5%, transparent);
    --by-success-soft: color-mix(in srgb, var(--by-success) 15%, transparent);
    --by-warning-soft: color-mix(in srgb, var(--by-warning) 15%, transparent);
    --by-error-soft: color-mix(in srgb, var(--by-error) 15%, transparent);
    --by-primary-soft: color-mix(in srgb, var(--by-primary) 16%, transparent);
  }
  :root[data-theme-override="light"] {
    color-scheme: light;
    --by-bg: #f7f7f8;
    --by-card: #ffffff;
    --by-secondary: #e6e7e9;
    --by-muted: #eff0f1;
    --by-fg: #1d1f21;
    --by-fg-2: #3d4348;
    --by-fg-muted: #5d676f;
    --by-fg-faint: #9da5ab;
    --by-border: rgba(0, 0, 0, 0.08);
    --by-card-border: rgba(0, 0, 0, 0.1);
    --by-primary: #007acc;
    --by-primary-fg: #ffffff;
    --by-error: #cb3d3d;
  }
  :root[data-theme-override="dark"] {
    color-scheme: dark;
    --by-bg: #141517;
    --by-card: #1c1e22;
    --by-secondary: #272a30;
    --by-muted: #212429;
    --by-fg: #e8eaed;
    --by-fg-2: #c4c9d0;
    --by-fg-muted: #9299a3;
    --by-fg-faint: #68707a;
    --by-border: rgba(255, 255, 255, 0.09);
    --by-card-border: rgba(255, 255, 255, 0.12);
    --by-primary: #4ea1f3;
    --by-primary-fg: #0b1220;
    --by-error: #e06363;
  }

  * { box-sizing: border-box; }
  html { background: var(--by-bg) !important; }
  body {
    margin: 0 !important;
    padding: 0 !important;
    background: var(--by-bg) !important;
    color: var(--by-fg) !important;
    font-family: var(--by-font) !important;
    font-size: var(--text-sm);
    line-height: 1.5;
    -webkit-font-smoothing: antialiased;
    text-rendering: optimizeLegibility;
  }
  .hidden { display: none !important; }
  .spacer { flex: 1 1 auto; }
  button, input, select, textarea { font: inherit; color: inherit; }
  button { cursor: pointer; }
  :focus { outline: none; }
  :focus-visible { outline: 2px solid var(--by-ring); outline-offset: 1px; }
  ::selection { background: color-mix(in srgb, var(--by-primary) 28%, transparent); }

  /* Thin scrollbars matching host */
  * { scrollbar-width: thin; scrollbar-color: color-mix(in srgb, var(--by-fg) 22%, transparent) transparent; }
  ::-webkit-scrollbar { width: 10px; height: 10px; }
  ::-webkit-scrollbar-thumb {
    background: color-mix(in srgb, var(--by-fg) 20%, transparent);
    border: 3px solid transparent;
    background-clip: padding-box;
    border-radius: 10px;
  }
  ::-webkit-scrollbar-track { background: transparent; }

  code, pre { font-family: var(--by-mono); }
  code {
    font-size: var(--text-2xs);
    padding: 1px 4px;
    border-radius: var(--r-sm);
    background: var(--by-fill);
    color: var(--code-foreground, var(--by-fg-2));
  }
  pre {
    margin: 0;
    padding: 12px;
    font-size: var(--text-xs);
    line-height: 1.55;
    overflow-x: auto;
    border-radius: var(--r-md);
    background: var(--by-muted);
    border: 1px solid var(--by-border);
    color: var(--by-fg-2);
  }
  a { color: var(--by-primary); text-decoration: none; }
  a:hover { text-decoration: underline; }

  .icon {
    width: 15px;
    height: 15px;
    flex: none;
    fill: none;
    stroke: currentColor;
    stroke-width: 1.5;
    stroke-linecap: round;
    stroke-linejoin: round;
  }

  .studio { display: flex; flex-direction: column; min-height: 100vh; }

  /* Sticky Header + Underline Tabs (modeled on Swarm) */
  .header {
    position: sticky;
    top: 0;
    z-index: 20;
    background: var(--by-bg);
    border-bottom: 1px solid var(--by-border);
    padding: 12px var(--inline) 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .header-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-width: 0;
  }
  .studio-title {
    margin: 0;
    font-size: var(--text-base);
    font-weight: 600;
    line-height: 20px;
    letter-spacing: -0.01em;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .header-actions {
    display: flex;
    align-items: center;
    gap: 4px;
    flex: none;
  }

  .live {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 24px;
    padding: 0 6px;
    font-size: var(--text-xs);
    color: var(--by-fg-muted);
    white-space: nowrap;
  }
  .live-dot {
    position: relative;
    flex: none;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--by-fg-faint);
  }
  .live.is-live .live-dot { background: var(--by-success); }
  .live.is-live .live-dot::after {
    content: "";
    position: absolute;
    inset: 0;
    border-radius: 50%;
    background: inherit;
    opacity: 0.45;
    animation: ping 2.6s cubic-bezier(0.22, 1, 0.36, 1) infinite;
  }
  .live.is-warn { color: var(--by-fg-2); }
  .live.is-warn .live-dot { background: var(--by-warning); }
  .live.is-off { color: var(--by-error); }
  .live.is-off .live-dot { background: var(--by-error); }
  @keyframes ping { 0% { transform: scale(1); opacity: 0.45; } 70%, 100% { transform: scale(2.5); opacity: 0; } }

  .tabs {
    display: flex;
    gap: 20px;
    margin-top: 4px;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .tabs::-webkit-scrollbar { display: none; }
  .tab {
    position: relative;
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 32px;
    padding: 0;
    border: 0;
    background: transparent;
    color: var(--by-fg-muted);
    font-size: var(--text-sm);
    font-weight: 500;
    transition: color 0.12s ease;
  }
  .tab::after {
    content: "";
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: 2px;
    border-radius: 2px 2px 0 0;
    background: transparent;
    transition: background-color 0.12s ease;
  }
  .tab:hover { color: var(--by-fg); }
  .tab.active { color: var(--by-fg); font-weight: 600; }
  .tab.active::after { background: var(--by-fg); }
  .tab:focus-visible { outline-offset: -2px; border-radius: var(--r-sm); }
  .tab-count {
    font-size: var(--text-xs);
    font-weight: 400;
    font-variant-numeric: tabular-nums;
    color: var(--by-fg-muted);
  }
  .tab-count:empty { display: none; }

  .main {
    padding: 12px var(--inline) 32px;
    flex: 1;
  }
  .panel { display: none; }
  .panel.active { display: block; animation: fade-in 0.14s ease-out; }
  @keyframes fade-in { from { opacity: 0; } }

  /* More subviews bar */
  .subnav {
    display: flex;
    gap: 4px;
    padding-bottom: 12px;
    margin-bottom: 12px;
    border-bottom: 1px solid var(--by-border);
    overflow-x: auto;
    scrollbar-width: none;
  }
  .subnav::-webkit-scrollbar { display: none; }
  .subtab {
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--r-md);
    background: transparent;
    color: var(--by-fg-muted);
    font-size: var(--text-xs);
    font-weight: 500;
    white-space: nowrap;
    transition: background-color 0.12s ease, color 0.12s ease;
  }
  .subtab:hover { background: var(--by-hover); color: var(--by-fg); }
  .subtab.active { background: var(--by-fill); color: var(--by-fg); font-weight: 600; }
  .subview { display: none; }
  .subview.active { display: block; animation: fade-in 0.12s ease-out; }

  /* Actionable Alerts Stack */
  .alerts { display: flex; flex-direction: column; gap: 8px; margin-bottom: 12px; }
  .alerts:not(:has(.notice:not(.hidden))) { display: none; }
  .notice {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 12px;
    border-radius: var(--r-lg);
    border: 1px solid var(--by-border);
    background: var(--by-card);
    font-size: var(--text-xs);
  }
  .notice-warn {
    background: var(--by-warning-soft);
    border-color: color-mix(in srgb, var(--by-warning) 30%, transparent);
  }
  .notice-err {
    background: var(--by-error-soft);
    border-color: color-mix(in srgb, var(--by-error) 30%, transparent);
  }
  .notice-body { flex: 1 1 auto; min-width: 0; }
  .notice-title { font-size: var(--text-sm); font-weight: 600; color: var(--by-fg); line-height: 1.35; }
  .notice-text { color: var(--by-fg-2); margin-top: 2px; line-height: 1.45; }
  .notice-actions { display: flex; align-items: center; gap: 4px; flex: none; align-self: center; }

  /* Buttons */
  .btn, .icon-btn, .ghost-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    border-radius: var(--r-md);
    font-size: var(--text-xs);
    font-weight: 500;
    white-space: nowrap;
    transition: background-color 0.12s ease, border-color 0.12s ease, color 0.12s ease;
  }
  .btn {
    height: 28px;
    padding: 0 10px;
    border: 1px solid var(--by-card-border);
    background: var(--by-card);
    color: var(--by-fg);
  }
  .btn:hover:not(:disabled) { background: var(--by-secondary); border-color: color-mix(in srgb, var(--by-fg) 22%, transparent); }
  .btn:active:not(:disabled) { background: var(--by-press); }
  .btn:disabled { opacity: 0.45; cursor: not-allowed; }
  .btn-sm { height: 24px; padding: 0 8px; font-size: var(--text-xs); }
  .btn-primary {
    background: var(--by-primary);
    border-color: var(--by-primary);
    color: var(--by-primary-fg);
    font-weight: 600;
  }
  .btn-primary:hover:not(:disabled) {
    background: color-mix(in srgb, var(--by-primary) 88%, var(--by-fg));
    border-color: transparent;
  }
  .btn-danger {
    background: transparent;
    border-color: color-mix(in srgb, var(--by-error) 35%, transparent);
    color: var(--by-error);
  }
  .btn-danger:hover:not(:disabled) {
    background: var(--by-error-soft);
    border-color: var(--by-error);
  }
  .ghost-btn {
    height: 26px;
    padding: 0 8px;
    border: 0;
    background: transparent;
    color: var(--by-fg-muted);
  }
  .ghost-btn:hover:not(:disabled) { background: var(--by-hover); color: var(--by-fg); }
  .ghost-btn:active:not(:disabled) { background: var(--by-press); }
  .ghost-btn:disabled { opacity: 0.45; cursor: default; }
  .ghost-btn.sm { height: 24px; padding: 0 8px; font-size: var(--text-2xs); }
  .ghost-btn.danger:hover:not(:disabled) { background: var(--by-error-soft); color: var(--by-error); }
  .icon-btn {
    width: 28px;
    height: 28px;
    padding: 0;
    border: 0;
    background: transparent;
    color: var(--by-fg-muted);
  }
  .icon-btn.sm { width: 24px; height: 24px; }
  .icon-btn:hover:not(:disabled) { background: var(--by-hover); color: var(--by-fg); }
  .icon-btn:active:not(:disabled) { background: var(--by-press); }
  .icon-btn.active { color: var(--by-fg); background: var(--by-fill); }
  .icon-btn:disabled { opacity: 0.4; cursor: default; }

  /* Compact Switch (Swarm-inspired accessible full-hit-area track) */
  .switch {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    cursor: pointer;
    user-select: none;
    flex: none;
  }
  .switch input {
    position: absolute;
    inset: -4px;
    z-index: 1;
    opacity: 0;
    margin: 0;
    cursor: pointer;
  }
  .switch input:disabled { cursor: wait; }
  .switch-track {
    position: relative;
    flex: none;
    width: 28px;
    height: 16px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--by-fg) 20%, transparent);
    transition: background-color 0.15s ease, opacity 0.15s ease;
    pointer-events: none;
  }
  .switch-track::after {
    content: "";
    position: absolute;
    left: 2px;
    top: 2px;
    width: 12px;
    height: 12px;
    border-radius: 50%;
    background: var(--by-card);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.2);
    transition: transform 0.15s ease;
  }
  .switch input:checked + .switch-track { background: var(--by-fg-2); }
  .switch input:checked + .switch-track::after { transform: translateX(12px); }
  .switch input:disabled + .switch-track { opacity: 0.45; }
  .switch input:focus-visible + .switch-track { outline: 2px solid var(--by-ring); outline-offset: 2px; }

  /* Search bar (modeled on Swarm) */
  .search {
    flex: 1 1 180px;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    height: 32px;
    padding: 0 10px;
    border-radius: var(--r-lg);
    background: var(--by-field);
    border: 1px solid transparent;
    color: var(--by-fg-muted);
    transition: border-color 0.12s ease, background-color 0.12s ease;
  }
  .search .icon { width: 14px; height: 14px; }
  .search:focus-within {
    background: var(--by-card);
    border-color: color-mix(in srgb, var(--by-primary) 55%, transparent);
  }
  .search input {
    flex: 1;
    min-width: 0;
    height: 100%;
    border: 0;
    outline: none;
    background: transparent;
    font-size: var(--text-sm);
    color: var(--by-fg);
    padding: 0;
  }
  .search input::placeholder { color: var(--by-fg-faint); }
  .search input::-webkit-search-cancel-button { filter: grayscale(1); opacity: 0.6; cursor: pointer; }

  /* Cards & Sections */
  .card {
    background: var(--by-card);
    border: 1px solid var(--by-card-border);
    border-radius: var(--r-lg);
    padding: 12px 16px;
    margin-bottom: 12px;
    min-width: 0;
  }
  .card-flush { padding: 0; overflow: hidden; }
  .ch {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    margin-bottom: 8px;
    flex-wrap: wrap;
  }
  .ch-title {
    font-weight: 600;
    font-size: var(--text-sm);
    color: var(--by-fg);
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .mut { color: var(--by-fg-muted); font-size: var(--text-xs); }
  .mono { font-family: var(--by-mono); font-size: var(--text-2xs); }
  .divider { height: 1px; background: var(--by-line); margin: 12px 0; }
  .maintenance :is(h2, h3, p), #uninstall-dialog h1 { margin: 0 0 8px; }
  .command-row { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
  .command-row code { font-size: var(--text-xs); overflow-wrap: anywhere; user-select: all; }
  #uninstall-dialog:modal {
    width: min(400px, 90vw);
    padding: 16px;
    background: var(--by-card);
    color: var(--by-fg);
    border: 1px solid var(--by-card-border);
    border-radius: var(--r-lg);
    overscroll-behavior: contain;
  }
  #uninstall-dialog::backdrop {
    background: rgb(0 0 0 / 40%);
    overflow: hidden;
    overscroll-behavior: contain;
  }

  /* Quiet badges (monochrome by default; semantic hues only for exceptions/status) */
  .badge {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 18px;
    padding: 0 6px;
    border-radius: var(--r-sm);
    font-size: var(--text-2xs);
    font-weight: 500;
    white-space: nowrap;
    background: var(--by-fill);
    color: var(--by-fg-muted);
  }
  .b-ok { background: var(--by-success-soft); color: var(--by-success); }
  .b-warn { background: var(--by-warning-soft); color: var(--by-warning); }
  .b-err { background: var(--by-error-soft); color: var(--by-error); }
  .b-primary { background: var(--by-primary-soft); color: var(--by-primary); }
  .b-gray { background: var(--by-fill); color: var(--by-fg-muted); }

  /* Models Catalog */
  .catalog-tools {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
    margin-bottom: 12px;
  }
  .catalog-count {
    font-size: var(--text-xs);
    color: var(--by-fg-muted);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .catalog-group { border-bottom: 1px solid var(--by-border); }
  .catalog-group:last-child { border-bottom: 0; }
  .catalog-group-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 16px;
    background: var(--by-muted);
    border-bottom: 1px solid var(--by-line);
  }
  .catalog-group-title {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    min-width: 0;
    font-size: var(--text-xs);
    font-weight: 600;
    color: var(--by-fg);
  }
  .catalog-group-meta {
    font-size: var(--text-2xs);
    font-weight: 400;
    color: var(--by-fg-muted);
  }
  .catalog-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    padding: 8px 16px;
    border-bottom: 1px solid var(--by-line);
    transition: background-color 0.12s ease;
  }
  .catalog-row:last-child { border-bottom: 0; }
  .catalog-row:hover { background: var(--by-hover); }
  .catalog-row.is-dim .cat-name { color: var(--by-fg-muted); }
  .catalog-row .cat-name {
    font-weight: 500;
    font-size: var(--text-sm);
    color: var(--by-fg);
    overflow-wrap: anywhere;
  }
  .m-test-res {
    font-size: var(--text-2xs);
    font-family: var(--by-mono);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .m-test-res.ok { color: var(--by-success); }
  .m-test-res.err { color: var(--by-error); }

  /* Forms */
  .toolbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    margin-bottom: 12px;
  }
  .grid-2 { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px 12px; }
  .grid-1 { display: grid; grid-template-columns: 1fr; gap: 8px; }
  .field { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
  .field.span-2 { grid-column: 1 / -1; }
  .field label { font-size: var(--text-xs); color: var(--by-fg-muted); font-weight: 500; }
  input[type="text"], input[type="number"], input[type="password"], select, textarea {
    width: 100%;
    min-height: 30px;
    background: var(--by-field);
    border: 1px solid var(--by-border);
    color: var(--by-fg);
    border-radius: var(--r-md);
    padding: 4px 8px;
    font-size: var(--text-sm);
    transition: border-color 0.12s ease, background-color 0.12s ease;
  }
  select option { background: var(--by-card); color: var(--by-fg); }
  input::placeholder, textarea::placeholder { color: var(--by-fg-faint); opacity: 1; }
  input:focus, select:focus, textarea:focus {
    background: var(--by-card);
    border-color: color-mix(in srgb, var(--by-primary) 60%, transparent);
  }
  textarea { font-family: var(--by-mono); font-size: var(--text-xs); padding: 8px; resize: vertical; }

  .toggle-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    padding: 6px 0;
  }
  .toggle-label { font-size: var(--text-sm); font-weight: 500; color: var(--by-fg); }

  /* Progressive disclosure (<details>) */
  details.disclosure {
    margin-top: 8px;
    border-top: 1px solid var(--by-line);
    padding-top: 8px;
  }
  details.disclosure > summary {
    display: flex;
    align-items: center;
    gap: 6px;
    cursor: pointer;
    list-style: none;
    font-size: var(--text-xs);
    font-weight: 500;
    color: var(--by-fg-muted);
    user-select: none;
    padding: 2px 0;
  }
  details.disclosure > summary::-webkit-details-marker { display: none; }
  details.disclosure > summary::before {
    content: "";
    width: 6px;
    height: 6px;
    flex: none;
    border-right: 1.5px solid currentColor;
    border-bottom: 1.5px solid currentColor;
    transform: rotate(-45deg);
    transition: transform 0.14s ease;
    margin-right: 2px;
  }
  details.disclosure[open] > summary::before { transform: rotate(45deg); }
  details.disclosure > summary:hover { color: var(--by-fg); }
  .disclosure-body { padding-top: 8px; }

  /* Connect: Provider Cards & Model Items */
  .prov-card {
    background: var(--by-card);
    border: 1px solid var(--by-card-border);
    border-radius: var(--r-lg);
    padding: 12px 16px;
    margin-bottom: 12px;
    scroll-margin-top: 100px;
  }
  .prov-card.target-flash { animation: target-flash 1.6s ease-out; }
  @keyframes target-flash {
    from {
      border-color: var(--by-primary);
      box-shadow: 0 0 0 3px var(--by-primary-soft);
    }
  }
  .prov-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .prov-title {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    min-width: 0;
  }
  .prov-name { font-weight: 600; font-size: var(--text-sm); color: var(--by-fg); }
  .prov-actions { display: flex; align-items: center; gap: 4px; flex-wrap: wrap; }
  .prov-body {
    margin-top: 12px;
    padding-top: 12px;
    border-top: 1px solid var(--by-line);
  }
  .hdr-row {
    display: grid;
    grid-template-columns: 1fr 1.2fr auto;
    gap: 6px;
    margin-top: 6px;
    align-items: center;
  }
  .quick-add-bar {
    display: flex;
    gap: 6px;
    align-items: center;
    margin-top: 12px;
  }
  .quick-add-bar input { flex: 1; min-width: 0; }
  .model-rows { margin-top: 8px; display: flex; flex-direction: column; gap: 6px; }
  .model-item {
    background: var(--by-muted);
    border: 1px solid var(--by-border);
    border-radius: var(--r-md);
    padding: 6px 10px;
  }
  .model-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .model-row .m-label {
    font-weight: 500;
    font-size: var(--text-xs);
    font-family: var(--by-mono);
    color: var(--by-fg);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .model-item details.disclosure {
    margin-top: 6px;
    padding-top: 6px;
  }
  .model-item details.disclosure > summary { font-size: var(--text-2xs); }
  .model-adv { padding-top: 8px; }
  .pills { display: flex; gap: 6px; flex-wrap: wrap; margin-top: 8px; }
  .pill-chk {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 8px;
    border-radius: var(--r-sm);
    border: 1px solid var(--by-border);
    background: var(--by-card);
    font-size: var(--text-2xs);
    color: var(--by-fg-2);
    cursor: pointer;
  }
  .picker-box {
    margin-top: 8px;
    padding: 8px 10px;
    background: var(--by-muted);
    border: 1px solid var(--by-border);
    border-radius: var(--r-md);
  }
  .picker-list {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-top: 8px;
    max-height: 200px;
    overflow-y: auto;
  }
  .picker-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 8px;
    border-radius: var(--r-sm);
    border: 1px solid var(--by-border);
    background: var(--by-card);
    font-size: var(--text-2xs);
    font-family: var(--by-mono);
    color: var(--by-fg);
  }
  .picker-chip:hover:not(.added) { border-color: var(--by-primary); background: var(--by-hover); }
  .picker-chip.added { opacity: 0.55; cursor: default; color: var(--by-success); }

  .acct-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    padding: 8px 0;
    border-top: 1px solid var(--by-line);
  }
  .acct-name {
    font-size: var(--text-xs);
    font-weight: 600;
    color: var(--by-fg);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .signin-bar {
    margin: 8px 0;
    padding: 8px 10px;
    border-radius: var(--r-md);
    background: var(--by-muted);
    border: 1px solid var(--by-border);
    font-size: var(--text-xs);
    color: var(--by-fg-2);
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    word-break: break-all;
  }

  /* Usage KPIs, Context Bar, Chart, Tables */
  .meta-line {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    margin-bottom: 12px;
    font-size: var(--text-xs);
    color: var(--by-fg-muted);
    font-variant-numeric: tabular-nums;
  }
  .meta-line strong { color: var(--by-fg); font-weight: 600; }
  .kpi-strip {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    background: var(--by-card);
    border: 1px solid var(--by-card-border);
    border-radius: var(--r-lg);
    overflow: hidden;
    margin-bottom: 12px;
  }
  .kpi-cell {
    padding: 12px 14px;
    border-bottom: 1px solid var(--by-line);
    border-right: 1px solid var(--by-line);
  }
  .kpi-cell:nth-child(2n) { border-right: none; }
  .kpi-cell:nth-last-child(-n+2) { border-bottom: none; }
  .kl { font-size: var(--text-2xs); color: var(--by-fg-muted); font-weight: 500; }
  .kv {
    font-family: var(--by-mono);
    font-size: var(--text-base);
    font-weight: 600;
    color: var(--by-fg);
    margin: 2px 0;
    font-variant-numeric: tabular-nums;
  }
  .kv.ok { color: var(--by-success); }
  .ks { font-size: var(--text-2xs); color: var(--by-fg-muted); font-variant-numeric: tabular-nums; }

  .track {
    position: relative;
    height: 6px;
    background: var(--by-fill);
    border-radius: 999px;
    overflow: hidden;
  }
  .fill { height: 100%; background: var(--by-success); transition: width 0.25s ease; }
  .fill.warn { background: var(--by-warning); }
  .fill.danger { background: var(--by-error); }
  .tick { position: absolute; top: 0; bottom: 0; width: 1px; background: var(--by-border); }

  .chart-wrap { position: relative; min-height: 148px; }
  .chart-svg { width: 100%; height: 148px; display: block; overflow: visible; }
  .chart-hit { cursor: crosshair; transition: opacity 0.12s ease; }
  .chart-hit:hover { opacity: 1 !important; }
  .chart-tip {
    position: absolute;
    pointer-events: none;
    z-index: 20;
    background: var(--by-card);
    border: 1px solid var(--by-card-border);
    border-radius: var(--r-md);
    padding: 6px 8px;
    font-size: var(--text-2xs);
    color: var(--by-fg);
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.14);
    opacity: 0;
    transition: opacity 0.1s ease;
    white-space: nowrap;
  }
  .chart-tip.visible { opacity: 1; }
  .legend { display: flex; align-items: center; gap: 10px; font-size: var(--text-2xs); color: var(--by-fg-muted); }
  .legend span { display: inline-flex; align-items: center; gap: 4px; }
  .lg-dot { width: 7px; height: 7px; border-radius: 2px; display: inline-block; }

  .segmented {
    display: inline-flex;
    gap: 2px;
    padding: 2px;
    border-radius: var(--r-md);
    background: var(--by-fill);
  }
  .seg-btn {
    height: 24px;
    padding: 0 8px;
    border: 0;
    border-radius: var(--r-sm);
    background: transparent;
    color: var(--by-fg-muted);
    font-size: var(--text-2xs);
    font-weight: 500;
  }
  .seg-btn:hover { color: var(--by-fg); }
  .seg-btn.active {
    background: var(--by-card);
    color: var(--by-fg);
    font-weight: 600;
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.08);
  }

  .list-rows { display: flex; flex-direction: column; }
  .list-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--by-line);
  }
  .list-row:first-child { padding-top: 2px; }
  .list-row:last-child { border-bottom: none; padding-bottom: 2px; }

  .table-wrap { overflow-x: auto; }
  table { width: 100%; border-collapse: collapse; font-size: var(--text-xs); }
  th {
    text-align: left;
    color: var(--by-fg-muted);
    font-weight: 500;
    font-size: var(--text-2xs);
    padding: 6px 6px 8px;
    border-bottom: 1px solid var(--by-line);
  }
  td { padding: 8px 6px; border-bottom: 1px solid var(--by-line); vertical-align: middle; }
  tr:last-child td { border-bottom: none; }
  .num { text-align: right; font-variant-numeric: tabular-nums; font-family: var(--by-mono); }

  .pipe-strip {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    font-size: var(--text-2xs);
    color: var(--by-fg-muted);
    margin-bottom: 12px;
  }
  .pipe-node {
    padding: 2px 8px;
    border-radius: var(--r-sm);
    background: var(--by-card);
    border: 1px solid var(--by-border);
    color: var(--by-fg-2);
    font-weight: 500;
  }

  .empty-state {
    padding: 20px 16px;
    text-align: center;
    color: var(--by-fg-muted);
    font-size: var(--text-xs);
  }
  .empty-state strong { color: var(--by-fg); font-size: var(--text-sm); display: block; margin-bottom: 4px; }

  /* Quiet Toasts (Swarm-inspired) */
  .toasts {
    position: fixed;
    right: 16px;
    bottom: 16px;
    z-index: 60;
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-width: min(340px, calc(100vw - 32px));
  }
  .toast {
    background: var(--by-card);
    border: 1px solid var(--by-card-border);
    border-left: 3px solid var(--by-fg-2);
    color: var(--by-fg);
    padding: 8px 12px;
    border-radius: var(--r-md);
    font-size: var(--text-xs);
    box-shadow: 0 4px 16px rgba(0, 0, 0, 0.14);
  }
  .toast.ok { border-left-color: var(--by-success); }
  .toast.err { border-left-color: var(--by-error); }

  /* Provider Usage Accordion & Per-Account Quota Bars */
  .usage-section-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    margin: 14px 0 8px;
  }
  .usage-section-title {
    font-size: var(--text-xs);
    font-weight: 600;
    color: var(--by-fg-2);
    letter-spacing: 0.01em;
  }
  .usage-prov-list {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-bottom: 12px;
  }
  .usage-prov {
    background: var(--by-card);
    border: 1px solid var(--by-card-border);
    border-radius: var(--r-lg);
    overflow: hidden;
  }
  .usage-prov > summary {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 14px;
    cursor: pointer;
    list-style: none;
    user-select: none;
    flex-wrap: wrap;
    transition: background-color 0.12s ease;
  }
  .usage-prov > summary::-webkit-details-marker { display: none; }
  .usage-prov > summary:hover { background: var(--by-hover); }
  .usage-prov-chev {
    width: 6px;
    height: 6px;
    flex: none;
    border-right: 1.5px solid var(--by-fg-muted);
    border-bottom: 1.5px solid var(--by-fg-muted);
    transform: rotate(-45deg);
    transition: transform 0.14s ease;
    margin-right: 2px;
  }
  .usage-prov[open] > summary .usage-prov-chev { transform: rotate(45deg); }
  .usage-prov-dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    flex: none;
    background: var(--by-fg-faint);
  }
  .usage-prov-dot.ok { background: var(--by-success); }
  .usage-prov-dot.warn { background: var(--by-warning); }
  .usage-prov-dot.err { background: var(--by-error); }
  .usage-prov-main {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
    flex-wrap: wrap;
  }
  .usage-prov-name {
    font-size: var(--text-sm);
    font-weight: 600;
    color: var(--by-fg);
  }
  .usage-prov-kind {
    font-size: var(--text-xs);
    color: var(--by-fg-muted);
  }
  .usage-prov-metrics {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-family: var(--by-mono);
    font-size: var(--text-xs);
    color: var(--by-fg-muted);
    font-variant-numeric: tabular-nums;
  }
  .usage-prov-metrics strong { color: var(--by-fg); font-weight: 600; }
  .usage-prov-body {
    padding: 12px 14px;
    border-top: 1px solid var(--by-line);
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .usage-mini-grid {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 8px;
  }
  .usage-mini {
    background: var(--by-muted);
    border: 1px solid var(--by-border);
    border-radius: var(--r-md);
    padding: 8px 10px;
    min-width: 0;
  }
  .usage-mini-k {
    font-size: var(--text-2xs);
    color: var(--by-fg-muted);
    font-weight: 500;
  }
  .usage-mini-v {
    font-family: var(--by-mono);
    font-size: var(--text-sm);
    font-weight: 600;
    color: var(--by-fg);
    font-variant-numeric: tabular-nums;
    margin-top: 2px;
  }
  .usage-mini-s {
    font-size: var(--text-2xs);
    color: var(--by-fg-muted);
    font-variant-numeric: tabular-nums;
    margin-top: 1px;
  }
  .usage-subhead {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    font-size: var(--text-xs);
    font-weight: 600;
    color: var(--by-fg-2);
  }
  .usage-acct-list {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .usage-acct-card {
    background: var(--by-muted);
    border: 1px solid var(--by-border);
    border-radius: var(--r-md);
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .usage-acct-head {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .quota-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px 14px;
  }
  .quota-item {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .quota-row {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 6px;
    font-size: var(--text-2xs);
    font-variant-numeric: tabular-nums;
  }
  .quota-label { color: var(--by-fg-2); font-weight: 500; }
  .quota-val { font-family: var(--by-mono); color: var(--by-fg); font-weight: 600; }
  .quota-track {
    position: relative;
    height: 5px;
    border-radius: 999px;
    background: var(--by-fill);
    overflow: hidden;
  }
  .quota-fill {
    height: 100%;
    border-radius: 999px;
    background: var(--by-success);
    transition: width 0.2s ease;
  }
  .quota-fill.warn { background: var(--by-warning); }
  .quota-fill.err { background: var(--by-error); }
  .quota-meta {
    font-size: var(--text-2xs);
    color: var(--by-fg-muted);
    font-variant-numeric: tabular-nums;
  }
  .usage-acct-foot {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    padding-top: 6px;
    border-top: 1px solid var(--by-line);
    font-family: var(--by-mono);
    font-size: var(--text-2xs);
    color: var(--by-fg-muted);
    font-variant-numeric: tabular-nums;
  }
  .usage-prov-foot {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    padding-top: 4px;
  }

  @media (prefers-reduced-motion: reduce) {
    *, *::before, *::after { transition: none !important; animation: none !important; }
  }
  @media (max-width: 560px) {
    .usage-mini-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  }
  @media (max-width: 460px) {
    :root { --pad-x: 12px; }
    .grid-2, .kpi-strip, .quota-grid { grid-template-columns: 1fr; }
    .kpi-cell { border-right: none; }
    .kpi-cell:nth-last-child(-n+2) { border-bottom: 1px solid var(--by-line); }
    .kpi-cell:last-child { border-bottom: none; }
    .hdr-row { grid-template-columns: 1fr; }
  }
</style>
<style>
  .dc-key-row { display:flex; gap:8px; flex-wrap:wrap; align-items:flex-end; }
  .dc-key-row .field { flex:1; min-width:200px; margin:0; }
  .dc-efforts { display:inline-flex; gap:3px; flex-wrap:wrap; }
  .dc-hero { display:flex; flex-direction:column; gap:4px; }
  .dc-hero a { color: var(--by-primary); }
  .bill-grid { display:grid; grid-template-columns: repeat(auto-fill, minmax(140px, 1fr)); gap:8px; }
  .bill-metric { display:flex; flex-direction:column; gap:2px; padding:8px 10px; border:1px solid var(--by-border); border-radius:var(--r-md); background:var(--by-field); min-width:0; }
  .bill-metric.wide { grid-column: 1 / -1; }
  .bill-label { font-size:var(--text-2xs); color:var(--by-fg-muted); text-transform:uppercase; letter-spacing:.03em; }
  .bill-value { font-size:var(--text-base); font-weight:600; font-variant-numeric: tabular-nums; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  .bill-sub { font-size:var(--text-2xs); color:var(--by-fg-muted); }
  .bill-section { margin-top:12px; font-size:var(--text-xs); color:var(--by-fg-2); font-weight:600; }
  .bill-table { width:100%; border-collapse:collapse; margin-top:6px; font-size:var(--text-xs); font-variant-numeric: tabular-nums; }
  .bill-table th, .bill-table td { padding:5px 6px; border-bottom:1px solid var(--by-line); text-align:right; }
  .bill-table th:first-child, .bill-table td:first-child { text-align:left; }
  .bill-table th { color:var(--by-fg-muted); font-weight:500; }
</style>
</head>
<body>
<div class="studio">
  <header class="header">
    <div class="header-row">
      <h1 class="studio-title">DC AI Studio</h1>
      <div class="header-actions">
        <span class="live" id="status-pill" role="status" title="Connecting to agy-dc-ai gateway…">
          <span class="live-dot" aria-hidden="true"></span>
          <span id="status-label">Connecting</span>
        </span>
        <button type="button" class="btn btn-primary btn-sm hidden" id="btn-save">Save &amp; Apply</button>
        <button type="button" class="icon-btn" id="btn-refresh" title="Refresh" aria-label="Refresh status">
          <svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><path d="M13.5 8a5.5 5.5 0 1 1-1.4-3.67L13.5 5.5"/><path d="M13.5 2.5v3h-3"/></svg>
        </button>
        <button type="button" class="icon-btn" id="btn-theme" title="Theme: following host" aria-label="Toggle color theme">
          <svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="2.75"/><path d="M8 1.75v1.5M8 12.75v1.5M3.58 3.58l1.06 1.06M11.36 11.36l1.06 1.06M1.75 8h1.5M12.75 8h1.5M3.58 12.42l1.06-1.06M11.36 4.64l1.06-1.06"/></svg>
        </button>
      </div>
    </div>
    <nav class="tabs" id="tabs" role="tablist" aria-label="DC AI Studio sections">
      <button type="button" role="tab" class="tab active" data-tab="models" aria-selected="true">Models <span class="tab-count" id="cnt-models"></span></button>
      <button type="button" role="tab" class="tab" data-tab="account" aria-selected="false" tabindex="-1">Account</button>
      <button type="button" role="tab" class="tab" data-tab="usage" aria-selected="false" tabindex="-1">Usage</button>
      <button type="button" role="tab" class="tab" data-tab="activity" aria-selected="false" tabindex="-1">Activity <span class="tab-count" id="cnt-reqs"></span></button>
      <button type="button" role="tab" class="tab" data-tab="settings" aria-selected="false" tabindex="-1">Settings</button>
    </nav>
  </header>

  <main class="main">
    <div id="alerts" class="alerts" aria-live="polite">
      <div id="alert-offline" class="notice notice-err hidden" role="alert">
        <div class="notice-body">
          <div class="notice-title">Gateway offline</div>
          <div class="notice-text" id="alert-offline-msg">Cannot reach the local agy-dc-ai gateway.</div>
        </div>
        <div class="notice-actions"><button type="button" class="btn btn-sm" id="btn-retry-offline">Retry</button></div>
      </div>
      <div id="alert-welcome" class="notice hidden">
        <div class="notice-body">
          <div class="notice-title">Welcome to DC AI Studio</div>
          <div class="notice-text">Paste your DC AI API key in Account to load every DC AI model into Antigravity.</div>
        </div>
        <div class="notice-actions"><button type="button" class="btn btn-primary btn-sm" id="btn-welcome-connect">Add API key</button></div>
      </div>
      <div id="alert-pending" class="notice notice-warn hidden">
        <div class="notice-body">
          <div class="notice-title" id="alert-pending-title">Unsaved changes</div>
          <div class="notice-text" id="alert-pending-text"></div>
        </div>
        <div class="notice-actions"><button type="button" class="btn btn-primary btn-sm" id="btn-pending-apply">Apply now</button></div>
      </div>
      <div id="alert-restart" class="notice hidden" role="status">
        <div class="notice-body">
          <div class="notice-title">Antigravity settings updated</div>
          <div class="notice-text" id="alert-restart-text">Restart Antigravity if new models do not appear in the model picker.</div>
        </div>
        <div class="notice-actions">
          <button type="button" class="icon-btn sm" id="btn-dismiss-restart" title="Dismiss" aria-label="Dismiss restart hint">
            <svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8"/></svg>
          </button>
        </div>
      </div>
      <div id="alert-update" class="notice hidden" role="status">
        <div class="notice-body">
          <div class="notice-title" id="alert-update-title">Update available</div>
          <div class="notice-text" id="alert-update-text">Run <code>agy-dc-ai update</code> in a terminal to install.</div>
        </div>
        <div class="notice-actions">
          <a class="btn btn-sm hidden" id="alert-update-link" href="#" target="_blank" rel="noopener">Release notes</a>
          <button type="button" class="icon-btn sm" id="btn-dismiss-update" title="Dismiss" aria-label="Dismiss update notice">
            <svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8"/></svg>
          </button>
        </div>
      </div>
    </div>

    <!-- MODELS -->
    <section class="panel active" id="panel-models" role="tabpanel">
      <div class="catalog-tools">
        <label class="search">
          <svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4.25"/><path d="m10.25 10.25 3.25 3.25"/></svg>
          <input type="search" id="model-search" placeholder="Search DC AI models…" aria-label="Search models" autocomplete="off" />
        </label>
        <span class="catalog-count" id="catalog-count" aria-live="polite"></span>
        <button type="button" class="btn btn-sm" id="btn-enable-all">Enable all</button>
        <button type="button" class="btn btn-sm" id="btn-disable-all">Disable all</button>
        <button type="button" class="btn btn-primary btn-sm" id="btn-refresh-models">Refresh from DC AI</button>
      </div>
      <div class="card card-flush" id="models-catalog"></div>
    </section>

    <!-- ACCOUNT -->
    <section class="panel" id="panel-account" role="tabpanel">
      <div class="card">
        <div class="ch"><span class="ch-title" id="account-heading" tabindex="-1">DC AI account</span><span id="acct-badge"></span></div>
        <div class="mut dc-hero" style="margin-bottom:10px;">
          <span>DC AI gateway (Responses, Chat Completions, Anthropic Messages, or Google Gemini). Get an API key at <a href="https://dc-ai.dabeecao.org" target="_blank" rel="noopener">dc-ai.dabeecao.org</a>.</span>
          <span>The key is stored only in the local 0600 vault and never shown again.</span>
        </div>
        <div class="grid-1">
          <div class="field"><label for="acct-url">Base URL</label><input type="text" id="acct-url" placeholder="https://dc-ai.dabeecao.org/v1" autocomplete="off" /></div>
          <div class="field"><label for="acct-key">API key</label><input type="password" id="acct-key" placeholder="sk-…" autocomplete="off" /></div>
          <div class="field">
            <label for="acct-api">Wire protocol</label>
            <select id="acct-api">
              <option value="openai-responses">OpenAI Responses (/v1/responses)</option>
              <option value="openai-completions">OpenAI Chat Completions (/v1/chat/completions)</option>
              <option value="anthropic-messages">Anthropic Messages (/v1/messages)</option>
              <option value="google-generative-ai">Google Gemini (/v1beta/models)</option>
            </select>
            <div class="mut" style="margin-top:4px;">Used for every DC AI model. Changes apply immediately.</div>
          </div>
        </div>
        <div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:12px;">
          <button type="button" class="btn btn-primary btn-sm" id="btn-acct-connect">Save key &amp; load models</button>
          <button type="button" class="btn btn-sm" id="btn-acct-test">Test connection</button>
          <button type="button" class="btn btn-sm" id="btn-acct-tools">Test tool calling</button>
          <button type="button" class="btn btn-danger btn-sm" id="btn-acct-disable">Disable DC AI</button>
        </div>
        <div class="toggle-row" style="margin-top:10px;">
          <div><div class="toggle-label">Enable newly discovered models</div><div class="mut">When refreshing, new DC AI models are switched on automatically.</div></div>
          <label class="switch"><input type="checkbox" id="acct-enable-new" checked aria-label="Enable new models" /><span class="switch-track" aria-hidden="true"></span></label>
        </div>
        <div id="acct-result" class="mut" style="margin-top:8px;"></div>
      </div>
      <div class="card">
        <div class="ch"><span class="ch-title">Custom headers (optional)</span></div>
        <div class="field"><label for="acct-headers">One <code>Header: value</code> per line</label><textarea id="acct-headers" rows="2" placeholder="X-Org: my-team"></textarea></div>
      </div>
    </section>

    <!-- USAGE -->
    <section class="panel" id="panel-usage" role="tabpanel">
      <div class="card">
        <div class="ch">
          <span class="ch-title">Quota &amp; billing <span class="badge b-gray" id="bill-plan" hidden></span></span>
          <div style="display:flex;align-items:center;gap:8px;">
            <span class="mut" id="bill-updated"></span>
            <button type="button" class="ghost-btn sm" id="btn-bill-refresh">Refresh</button>
          </div>
        </div>
        <div id="bill-body" class="mut">Loading quota…</div>
      </div>
      <div class="meta-line">
        <span>Gateway <code id="meta-endpoint">127.0.0.1:24190</code> · <strong id="meta-inflight">0</strong> active · up <strong id="meta-uptime">0s</strong></span>
        <div style="display:flex;align-items:center;gap:6px;">
          <button type="button" class="ghost-btn sm" id="btn-reset-metrics">Clear metrics</button>
        </div>
      </div>
      <div class="kpi-strip">
        <div class="kpi-cell"><div class="kl">Requests</div><div class="kv" id="k-req">—</div><div class="ks" id="k-err">—</div></div>
        <div class="kpi-cell"><div class="kl">Cache hit rate</div><div class="kv ok" id="k-cache">—</div><div class="ks" id="k-ctok">—</div></div>
        <div class="kpi-cell"><div class="kl">Average latency</div><div class="kv" id="k-lat">—</div><div class="ks" id="k-ttft">TTFT: —</div></div>
        <div class="kpi-cell"><div class="kl">Tokens</div><div class="kv" id="k-tok">—</div><div class="ks" id="k-tok2">—</div></div>
      </div>
      <div class="card">
        <div class="ch">
          <span class="ch-title">Context window <span class="badge b-gray" id="ctx-mod">Idle</span></span>
          <span class="mono" id="ctx-txt">0 / 0 (0%)</span>
        </div>
        <div class="track"><div class="fill" id="ctx-bar" style="width:0%"></div><span class="tick" style="left:50%"></span><span class="tick" style="left:80%"></span></div>
      </div>
      <div class="card">
        <div class="ch">
          <span class="ch-title">Traffic &amp; cache share</span>
          <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
            <div class="legend">
              <span><i class="lg-dot" style="background:var(--by-primary)"></i>Requests</span>
              <span><i class="lg-dot" style="background:var(--by-success)"></i>Cached</span>
              <span><i class="lg-dot" style="background:var(--by-error)"></i>Errors</span>
            </div>
            <div class="segmented" id="chart-range">
              <button type="button" class="seg-btn active" data-range="hourly">24h</button>
              <button type="button" class="seg-btn" data-range="daily">14d</button>
            </div>
          </div>
        </div>
        <div class="chart-wrap" id="chart-wrap"></div>
      </div>
      <div class="card" style="padding:4px 16px;">
        <div class="ch" style="padding-top:10px;"><span class="ch-title">Per model</span></div>
        <div class="list-rows" id="usage-models"></div>
      </div>
    </section>

    <!-- ACTIVITY -->
    <section class="panel" id="panel-activity" role="tabpanel">
      <div class="toolbar">
        <div class="segmented" id="feed-qf">
          <button type="button" class="seg-btn active" data-q="">All</button>
          <button type="button" class="seg-btn" data-q="err">Errors</button>
          <button type="button" class="seg-btn" data-q="cached">Cached</button>
        </div>
        <label class="search" style="max-width:240px;">
          <svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4.25"/><path d="m10.25 10.25 3.25 3.25"/></svg>
          <input type="search" id="feed-search" placeholder="Filter model, status…" aria-label="Filter request activity" autocomplete="off" />
        </label>
      </div>
      <div class="card" style="padding:4px 16px;"><div class="list-rows" id="feed-list"></div></div>
    </section>

    <!-- SETTINGS -->
    <section class="panel" id="panel-settings" role="tabpanel">
      <div class="card">
        <div class="ch"><span class="ch-title">Vision</span></div>
        <div class="toggle-row">
          <div><div class="toggle-label">Route images from text-only models</div><div class="mut">When a model without image input (e.g. DeepSeek) gets an image or video, send that request to the vision model below</div></div>
          <label class="switch"><input type="checkbox" id="vs-route" class="cfg" aria-label="Route images from text-only models" /><span class="switch-track" aria-hidden="true"></span></label>
        </div>
        <div class="field"><label for="vs-model">Vision model</label><select id="vs-model" class="cfg"></select></div>
      </div>

      <div class="card">
        <div class="ch"><span class="ch-title">Network</span></div>
        <div class="toggle-row">
          <div><div class="toggle-label">Allow private / LAN gateway address</div><div class="mut">Turn on only if you self-host the gateway on a private IP (HTTP). Leave off for public HTTPS gateways.</div></div>
          <label class="switch"><input type="checkbox" id="srv-lan" class="cfg" aria-label="Allow private or LAN gateway address" /><span class="switch-track" aria-hidden="true"></span></label>
        </div>
      </div>

      <div class="card">
        <div class="ch"><span class="ch-title">Guardrails</span></div>
        <div class="grid-2">
          <div class="field"><label for="gd-rpm">Max requests / min</label><input type="number" id="gd-rpm" class="cfg" min="0" max="10000" /></div>
          <div class="field"><label for="gd-concurrent">Max concurrent requests</label><input type="number" id="gd-concurrent" class="cfg" min="1" max="128" /></div>
          <div class="field"><label for="gd-retries">Retries (0–5)</label><input type="number" id="gd-retries" class="cfg" min="0" max="5" /></div>
          <div class="field"><label for="srv-port">Listen port (restart required)</label><input type="number" id="srv-port" class="cfg" min="1024" max="65535" /></div>
        </div>
      </div>

      <div class="card">
        <div class="ch"><span class="ch-title">Antigravity integration</span></div>
        <div id="sync-status-box" style="margin-bottom:12px;">Checking…</div>
        <div class="grid-1">
          <div class="field"><label for="agy-prefix">Display label prefix (optional)</label><input type="text" id="agy-prefix" class="cfg" placeholder="e.g. DC · " /></div>
          <div class="field"><label for="agy-settings-path">CLI settings.json path</label><input type="text" id="agy-settings-path" class="cfg" placeholder="~/.gemini/antigravity-cli/settings.json" /></div>
          <div class="field"><label for="agy-ide-settings-path">IDE settings.json path (auto-detected)</label><input type="text" id="agy-ide-settings-path" class="cfg" placeholder="auto" /></div>
        </div>
        <div class="toggle-row" style="margin-top:8px;">
          <div><div class="toggle-label">Unlock Orchestrator mode (free tiers)</div><div class="mut">Injects the tier-gated Orchestrator selector and defaults Orchestrator/Executor to DC AI models. Restart Antigravity after applying.</div></div>
          <label class="switch"><input type="checkbox" id="agy-unlock-orch" class="cfg" aria-label="Unlock Orchestrator mode" /><span class="switch-track" aria-hidden="true"></span></label>
        </div>
        <div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:12px;">
          <button type="button" class="btn btn-primary btn-sm" id="btn-agy-apply">Apply integration</button>
          <button type="button" class="btn btn-danger btn-sm" id="btn-agy-remove">Remove integration</button>
        </div>
      </div>

      <div class="card">
        <div class="ch">
          <span class="ch-title">Updates</span>
          <span class="badge b-gray" id="upd-current">v—</span>
        </div>
        <div id="upd-status" class="mut">Checking GitHub Releases…</div>
        <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;margin-top:10px;">
          <button type="button" class="btn btn-sm" id="btn-check-update">Check for updates</button>
          <span class="mut">Install via <code>agy-dc-ai update</code></span>
        </div>
      </div>

      <section class="card maintenance">
        <h2 class="ch-title">Maintenance</h2>
        <p class="mut">Copy a command, quit Antigravity, then run it in an external terminal.</p>
        <h3 class="toggle-label">Repair</h3>
        <p class="mut">Repair restores the plugin and service without changing your API keys or model choices.</p>
        <div class="command-row">
          <code id="repair-command" tabindex="-1">agy-dc-ai repair</code>
          <button type="button" class="btn btn-sm" id="copy-repair">Copy repair command</button>
        </div>
        <div class="mut" role="status" id="repair-status"></div>
        <div class="divider"></div>
        <h3 class="toggle-label">Uninstall</h3>
        <p class="mut"><code>agy-dc-ai uninstall</code> removes the service, integrations and plugin but keeps your vault, CLI binary, logs and backups.</p>
        <button type="button" class="btn btn-danger btn-sm" id="review-uninstall" aria-haspopup="dialog">Review purge command</button>
        <dialog id="uninstall-dialog" aria-labelledby="uninstall-title" aria-describedby="uninstall-warning">
          <h1 class="ch-title" id="uninstall-title">Uninstall and purge local data</h1>
          <p id="uninstall-warning"><strong>Warning:</strong> Purge uninstalls the service and plugin and permanently deletes your local vault (settings, API keys and metrics), managed backups and macOS gateway logs. On Unix, it also removes the CLI binary from its standard location. Save anything you need elsewhere first. The command runs without another prompt.</p>
          <div id="uninstall-details" hidden>
            <div class="command-row">
              <code id="uninstall-command" tabindex="-1"></code>
              <button type="button" class="btn btn-sm" id="copy-uninstall">Copy purge command</button>
            </div>
            <div class="mut" role="status" id="uninstall-status"></div>
            <div class="divider"></div>
          </div>
          <form method="dialog" class="command-row">
            <button class="btn btn-sm" id="dismiss-uninstall" autofocus>Cancel</button>
            <button type="button" class="btn btn-danger btn-sm" id="reveal-uninstall">I understand. Show command</button>
          </form>
        </dialog>
      </section>
    </section>
  </main>
</div>

<div class="toasts" id="toasts" role="status" aria-live="polite" aria-atomic="false"></div>

<script>
const THEME_KEY = 'agy-dc-ai-sidecar-theme';
const PROVIDER_ID = 'dc-ai';
const DEFAULT_BASE = 'https://dc-ai.dabeecao.org/v1';
const state = {
  tab: 'models', overview: null, config: null, offline: false, offlineError: '',
  dirty: false, busy: false, modelSearch: '', chartRange: 'hourly', modelTest: {},
  feedQF: '', feedSearch: '', restartHint: false, lastFormSig: '',
  acctApiDirty: false,
  billing: null, billingErr: '', billingHasKey: true, billingLoading: false, billingAt: 0,
  update: null, updateErr: '', updateCheckedAt: '', updateLoading: false, updateDismissed: false,
};

const $ = (s) => document.querySelector(s);
const $$ = (s) => Array.from(document.querySelectorAll(s));
const fmt = (n) => { n = Number(n || 0); if (n >= 1e6) return (n / 1e6).toFixed(2) + 'M'; if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K'; return String(n); };
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const fmtUp = (s) => { s = Number(s || 0); const h = Math.floor(s / 3600); const m = Math.floor((s % 3600) / 60); return h ? h + 'h ' + m + 'm' : m ? m + 'm ' + (s % 60) + 's' : s + 's'; };

/* ---------- Theme ---------- */
function getThemeOverride() { try { const v = localStorage.getItem(THEME_KEY); return (v === 'light' || v === 'dark') ? v : ''; } catch { return ''; } }
function detectHostTheme() {
  const hostBg = getComputedStyle(document.documentElement).getPropertyValue('--background').trim();
  if (!hostBg) return (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) ? 'dark' : 'light';
  const probe = document.createElement('span');
  probe.style.cssText = 'position:absolute;visibility:hidden;pointer-events:none;color:var(--background, #f7f7f8)';
  document.documentElement.appendChild(probe);
  const c = getComputedStyle(probe).color;
  probe.remove();
  const nums = (c.match(/[0-9.]+/g) || []).map(Number);
  if (nums.length < 3) return 'light';
  const scale = c.startsWith('color(') ? 1 : 255;
  const lum = 0.2126 * nums[0] / scale + 0.7152 * nums[1] / scale + 0.0722 * nums[2] / scale;
  return lum < 0.5 ? 'dark' : 'light';
}
function syncTheme() {
  const override = getThemeOverride();
  const root = document.documentElement;
  if (override) { root.dataset.themeOverride = override; root.dataset.theme = override; }
  else { delete root.dataset.themeOverride; root.dataset.theme = detectHostTheme(); }
  const btn = $('#btn-theme');
  btn.classList.toggle('active', !!override);
  btn.title = override ? ('Theme override: ' + override + ' (click to follow host)') : ('Theme: following host (' + root.dataset.theme + ')');
}
function toggleThemeOverride() {
  try {
    if (getThemeOverride()) localStorage.removeItem(THEME_KEY);
    else localStorage.setItem(THEME_KEY, detectHostTheme() === 'dark' ? 'light' : 'dark');
  } catch { /* ignore */ }
  syncTheme();
}

/* ---------- Helpers ---------- */
function toast(msg, kind = 'ok') {
  const el = document.createElement('div');
  el.className = 'toast ' + kind;
  el.setAttribute('role', kind === 'err' ? 'alert' : 'status');
  el.textContent = msg;
  $('#toasts').appendChild(el);
  setTimeout(() => el.remove(), 4200);
}
async function api(path, method = 'GET', body) {
  const opts = { method, headers: { 'Content-Type': 'application/json' }, body: body !== undefined ? JSON.stringify(body) : undefined };
  let res;
  if (window.sidecar && typeof window.sidecar.fetch === 'function') {
    res = await window.sidecar.fetch(path, opts);
  } else {
    const tok = new URLSearchParams(location.search).get('token');
    const sep = path.includes('?') ? '&' : '?';
    res = await fetch(path + (tok ? sep + 'token=' + encodeURIComponent(tok) : ''), opts);
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok || data.offline) {
    const err = new Error(data.error || ('HTTP ' + res.status));
    err.offline = !!(data.offline || res.status === 503);
    throw err;
  }
  return data;
}
function provider() { return (state.config?.providers || []).find((p) => p.id === PROVIDER_ID) || null; }
function settingsChanged(res) { return Boolean(res && (res.settingsChanged === true || res.antigravity?.settingsChanged === true)); }
function withBusy(btn, label, fn) {
  return async () => {
    if (state.busy) return;
    state.busy = true;
    const old = btn ? btn.textContent : '';
    if (btn) { btn.disabled = true; btn.textContent = label; }
    try { await fn(); } catch (e) { toast(e.message || String(e), 'err'); }
    finally { state.busy = false; if (btn) { btn.disabled = false; btn.textContent = old; } }
  };
}
function setDirty(v) { state.dirty = v; renderAlerts(); }

/* ---------- Data ---------- */
async function loadAll(background = false) {
  try {
    const skipConfig = background && state.dirty && state.config;
    const [ov, cfgRes] = await Promise.all([api('/api/overview'), skipConfig ? null : api('/api/config')]);
    state.offline = false;
    state.offlineError = '';
    state.overview = ov;
    if (cfgRes) state.config = cfgRes.config;
  } catch (e) {
    state.offline = true;
    state.offlineError = e.message || '';
  }
  renderAll(background);
}

async function saveConfig(sync = true) {
  const res = await api('/api/config', 'PUT', state.config);
  state.config = res.config;
  state.dirty = false;
  if (res.syncError) toast('Saved, but Antigravity sync failed: ' + res.syncError, 'err');
  if (settingsChanged(res)) state.restartHint = true;
  await loadAll(false);
  return res;
}

/* ---------- Render ---------- */
function renderAll(background) {
  renderAlerts();
  if (!state.overview || !state.config) return;
  const ov = state.overview;
  $('#meta-endpoint').textContent = (ov.endpoint || '').replace(/^https?:[/][/]/, '');
  $('#meta-inflight').textContent = ov.inFlight ?? 0;
  $('#meta-uptime').textContent = fmtUp(ov.uptimeSec);
  const p = provider();
  const models = p?.models || [];
  $('#cnt-models').textContent = models.length ? String(models.filter((m) => m.enabled).length) : '';
  $('#cnt-reqs').textContent = (ov.summary?.recentRequests || []).length || '';
  renderCatalog();
  renderAccount(background);
  renderUsage();
  renderActivity();
  if (!state.dirty) renderSettings();
  renderSyncBox();
  renderUpdate();
}

function renderAlerts() {
  const pill = $('#status-pill');
  const label = $('#status-label');
  const ov = state.overview;
  const p = provider();
  const sync = ov?.antigravity;
  const pendingSync = !!(sync && p?.enabled && !sync.inSync);
  if (state.offline) { pill.className = 'live is-off'; label.textContent = 'Offline'; pill.title = state.offlineError; }
  else if (!ov) { pill.className = 'live'; label.textContent = 'Connecting'; }
  else if (state.dirty || pendingSync) { pill.className = 'live is-warn'; label.textContent = 'Needs apply'; }
  else { pill.className = 'live is-live'; label.textContent = ov.inFlight > 0 ? ('Live · ' + ov.inFlight + ' active') : 'Live'; }

  $('#btn-save').classList.toggle('hidden', !state.dirty || state.offline);
  $('#alert-offline').classList.toggle('hidden', !state.offline);
  if (state.offline) {
    $('#alert-offline-msg').innerHTML = 'Cannot reach the local agy-dc-ai gateway' + (state.offlineError ? ' (' + esc(state.offlineError) + ')' : '') + '. Start it with <code>agy-dc-ai serve</code> or <code>agy-dc-ai install</code>.';
  }
  const needsKey = !state.offline && state.config && !(p && p.apiKey);
  $('#alert-welcome').classList.toggle('hidden', !needsKey || state.tab === 'account');
  const showPending = !state.offline && state.config && (state.dirty || pendingSync);
  $('#alert-pending').classList.toggle('hidden', !showPending);
  if (showPending) {
    $('#alert-pending-title').textContent = state.dirty ? 'Unsaved changes' : 'Antigravity sync pending';
    $('#alert-pending-text').textContent = state.dirty ? 'Save and apply to update Antigravity.' : 'DC AI models changed since the last sync.';
    $('#btn-pending-apply').textContent = state.dirty ? 'Save & Apply' : 'Apply now';
  }
  $('#alert-restart').classList.toggle('hidden', !state.restartHint);
  const showUpdate = !state.offline && !!(state.update?.updateAvailable) && !state.updateDismissed;
  $('#alert-update').classList.toggle('hidden', !showUpdate);
  if (showUpdate) {
    $('#alert-update-title').textContent = 'Update available: ' + (state.update.currentVersion || '') + ' → ' + (state.update.latestVersion || '');
    const safeUrl = safeHTTPSUrl(state.update.releaseUrl);
    const link = $('#alert-update-link');
    if (safeUrl) { link.href = safeUrl; link.classList.remove('hidden'); }
    else { link.removeAttribute('href'); link.classList.add('hidden'); }
  }
  const any = ['#alert-offline', '#alert-welcome', '#alert-pending', '#alert-restart', '#alert-update'].some((s) => !$(s).classList.contains('hidden'));
  $('#alerts').classList.toggle('hidden', !any);
}

function effortBadges(m) {
  if (!m.reasoning) return '';
  const t = m.thinking || {};
  const effs = (t.canDisable ? ['none'] : []).concat(t.efforts || []).map((e) => '<span class="badge ' + (e === t.defaultLevel ? 'b-primary' : 'b-gray') + '">' + esc(e) + '</span>').join('');
  return '<span class="dc-efforts" title="Reasoning efforts (' + esc(t.format || 'thinking') + ')">' + effs + '</span>';
}

function renderCatalog() {
  const host = $('#models-catalog');
  const p = provider();
  const q = state.modelSearch.trim().toLowerCase();
  const prefix = state.config?.antigravity?.modelPrefix || '';
  const models = (p?.models || []).filter((m) => (m.id + ' ' + (m.name || '') + ' ' + (m.alias || '')).toLowerCase().includes(q));
  $('#catalog-count').textContent = models.length + ' model' + (models.length === 1 ? '' : 's');
  if (!p || !(p.models || []).length) {
    host.innerHTML = '<div class="empty-state"><strong>No DC AI models yet</strong>Add your API key in Account, then models load automatically.<div style="margin-top:8px;"><button type="button" class="btn btn-sm" id="catalog-open-account">Open Account</button></div></div>';
    $('#catalog-open-account').onclick = () => setTab('account');
    return;
  }
  if (!models.length) { host.innerHTML = '<div class="empty-state">No models match this search.</div>'; return; }
  const synced = state.overview?.antigravity?.syncedKeys || [];
  host.innerHTML = '<div class="catalog-group">' + models.map((m) => {
    const key = m.id;
    const test = state.modelTest[key];
    const label = prefix + (m.name || m.id);
    const pending = p.enabled && m.enabled && !synced.includes(label);
    const testBadge = test ? (test.ok ? '<span class="m-test-res ok">✓ ' + (Number(test.ms) || 0) + 'ms</span>' : '<span class="badge b-err" title="' + esc(test.err) + '">Test failed</span>') : '';
    return '<div class="catalog-row' + ((!p.enabled || !m.enabled) ? ' is-dim' : '') + '">' +
      '<label class="switch"><input type="checkbox" class="cat-en" data-m="' + esc(m.id) + '" ' + (m.enabled ? 'checked' : '') + ' aria-label="Enable ' + esc(m.name || m.id) + '" /><span class="switch-track" aria-hidden="true"></span></label>' +
      '<span class="cat-name">' + esc(m.name || m.id) + '</span>' +
      (m.name && m.name !== m.id ? '<code>' + esc(m.id) + '</code>' : '') +
      ((m.inputs || []).includes('image') ? '<span class="badge b-gray" title="Accepts images">vision</span>' : '') +
      effortBadges(m) +
      (pending ? '<span class="badge b-warn">Pending</span>' : '') + testBadge +
      '<span class="spacer"></span>' +
      '<button type="button" class="ghost-btn sm cat-test" data-m="' + esc(m.id) + '">Test</button>' +
    '</div>';
  }).join('') + '</div>';
  host.querySelectorAll('.cat-en').forEach((el) => { el.onchange = () => toggleModel(el.dataset.m, el.checked, el); });
  host.querySelectorAll('.cat-test').forEach((b) => { b.onclick = () => runProbe(b.dataset.m, b); });
}

const API_LABELS = {
  'openai-responses': 'OpenAI Responses',
  'openai-completions': 'OpenAI Chat Completions',
  'anthropic-messages': 'Anthropic Messages',
  'google-generative-ai': 'Google Gemini',
};
function normalizeUiApi(api) {
  if (!api) return 'openai-responses';
  if (api === 'openai-compatible') return 'openai-completions';
  return API_LABELS[api] ? api : 'openai-responses';
}
async function setProviderAPI(api) {
  const p = provider();
  const norm = normalizeUiApi(api);
  if (!p || normalizeUiApi(p.api) === norm) { state.acctApiDirty = false; return; }
  const prev = p.api;
  p.api = norm;
  try { await saveConfig(); state.acctApiDirty = false; toast('Protocol: ' + (API_LABELS[norm] || norm)); }
  catch (e) { p.api = prev; $('#acct-api').value = normalizeUiApi(prev); toast(e.message, 'err'); }
}

async function toggleModel(mid, enabled, el) {
  const p = provider();
  const m = p?.models.find((x) => x.id === mid);
  if (!m) return;
  m.enabled = enabled;
  el.disabled = true;
  try { await saveConfig(); toast((enabled ? 'Enabled ' : 'Disabled ') + (m.name || m.id)); }
  catch (e) { m.enabled = !enabled; toast(e.message, 'err'); renderCatalog(); }
}

async function setAllModels(enabled) {
  const p = provider();
  if (!p) return;
  (p.models || []).forEach((m) => { m.enabled = enabled; });
  await saveConfig();
  toast((enabled ? 'Enabled' : 'Disabled') + ' all DC AI models');
}

async function runProbe(mid, btn) {
  const old = btn.textContent;
  btn.disabled = true; btn.textContent = 'Testing…';
  try {
    const r = await api('/api/test', 'POST', { providerId: PROVIDER_ID, modelId: mid });
    state.modelTest[mid] = { ok: !!r.ok, ms: r.latencyMs, err: r.error || '' };
    toast(r.ok ? (mid + ' OK via ' + (r.endpoint || 'chat') + ' (' + r.latencyMs + 'ms)') : (mid + ' [' + (r.endpoint || 'chat') + ']: ' + r.error), r.ok ? 'ok' : 'err');
  } catch (e) { state.modelTest[mid] = { ok: false, err: e.message }; toast(e.message, 'err'); }
  finally { btn.disabled = false; btn.textContent = old; renderCatalog(); }
}

function renderAccount(background) {
  const p = provider();
  const urlEl = $('#acct-url');
  if (!background || document.activeElement !== urlEl) urlEl.value = p?.baseUrl || DEFAULT_BASE;
  $('#acct-key').placeholder = p?.apiKey ? ('Saved: ' + p.apiKey + ' (leave blank to keep)') : 'sk-…';
  if (!state.acctApiDirty && document.activeElement !== $('#acct-api')) $('#acct-api').value = normalizeUiApi(p?.api);
  const hdr = $('#acct-headers');
  if (document.activeElement !== hdr && !background) {
    hdr.value = Object.entries(p?.customHeaders || {}).map(([k, v]) => k + ': ' + v).join('\\n');
  }
  const n = (p?.models || []).length;
  $('#acct-badge').innerHTML = p?.enabled
    ? '<span class="badge b-ok">Connected · ' + n + ' models</span>'
    : (p?.apiKey ? '<span class="badge b-gray">Disabled</span>' : '<span class="badge b-warn">No API key</span>');
}

function parseHeaders() {
  const out = {};
  $('#acct-headers').value.split('\\n').forEach((line) => {
    const i = line.indexOf(':');
    if (i > 0) { const k = line.slice(0, i).trim(); const v = line.slice(i + 1).trim(); if (k) out[k] = v; }
  });
  return out;
}

function accountPayload() {
  return {
    providerId: PROVIDER_ID,
    baseUrl: $('#acct-url').value.trim() || DEFAULT_BASE,
    api: normalizeUiApi($('#acct-api').value),
    auth: 'bearer',
    apiKey: $('#acct-key').value.trim(),
    customHeaders: parseHeaders(),
  };
}

async function connectAccount() {
  const body = accountPayload();
  if (!body.apiKey && !provider()?.apiKey) throw new Error('Paste your DC AI API key first.');
  const r = await api('/api/dcai/refresh', 'POST', Object.assign(body, { enableNew: $('#acct-enable-new').checked, sync: true }));
  if (!r.ok) throw new Error(r.error || 'Refresh failed');
  $('#acct-key').value = '';
  state.acctApiDirty = false;
  $('#acct-result').textContent = 'Loaded ' + r.models + ' DC AI models.' + (r.syncError ? ' Sync error: ' + r.syncError : '');
  if (settingsChanged(r)) state.restartHint = true;
  toast('DC AI connected: ' + r.models + ' models');
  state.billingAt = 0;
  await loadAll(false);
  setTab('models');
}

async function refreshModels() {
  if (!provider()?.apiKey) { setTab('account'); throw new Error('Add your DC AI API key first.'); }
  const r = await api('/api/dcai/refresh', 'POST', { providerId: PROVIDER_ID, enableNew: $('#acct-enable-new').checked, sync: true });
  if (!r.ok) throw new Error(r.error || 'Refresh failed');
  if (settingsChanged(r)) state.restartHint = true;
  toast('Refreshed ' + r.models + ' DC AI models');
  await loadAll(false);
}

async function testAccount(path, label) {
  const body = accountPayload();
  const p = provider();
  body.modelId = (p?.models || []).find((m) => m.enabled)?.id || (p?.models || [])[0]?.id || '';
  if (!body.modelId) {
    const d = await api('/api/models', 'POST', body);
    if (!d.ok) throw new Error(d.error);
    body.modelId = (d.models || [])[0]?.id || '';
  }
  const r = await api(path, 'POST', body);
  $('#acct-result').textContent = r.ok ? (label + ' OK with ' + r.modelId + ' via ' + (r.endpoint || 'chat') + ' (' + r.latencyMs + 'ms)') : (label + ' failed [' + (r.endpoint || 'chat') + ']: ' + r.error);
  toast($('#acct-result').textContent, r.ok ? 'ok' : 'err');
}

async function disableAccount() {
  const p = provider();
  if (!p) return;
  p.enabled = false;
  await saveConfig();
  toast('DC AI disabled; models removed from Antigravity on next sync');
}

function renderUsage() {
  const sum = state.overview.summary || {};
  const tot = sum.totalRequests || 0;
  const errs = sum.totalErrors || 0;
  $('#k-req').textContent = fmt(tot);
  $('#k-err').textContent = errs + ' errors (' + (tot ? ((errs * 100) / tot).toFixed(1) : '0.0') + '%)';
  $('#k-cache').textContent = Number(sum.overallCacheHitPct || 0).toFixed(1) + '%';
  $('#k-ctok').textContent = fmt(sum.totalCacheReadTokens) + ' tokens cached';
  $('#k-lat').textContent = (sum.avgLatencyMs || 0) + ' ms';
  const models = sum.byModel || [];
  let ttft = 0, ttftN = 0, inTok = 0, outTok = 0;
  models.forEach((m) => { if (m.avgTtftMs > 0) { ttft += m.avgTtftMs; ttftN++; } inTok += m.inputTokens || 0; outTok += m.outputTokens || 0; });
  $('#k-ttft').textContent = 'TTFT: ' + (ttftN ? Math.round(ttft / ttftN) + ' ms' : '—');
  $('#k-tok').textContent = fmt(inTok + outTok);
  $('#k-tok2').textContent = 'In ' + fmt(inTok) + ' · Out ' + fmt(outTok);
  const ctx = sum.latestContext;
  if (ctx) {
    const pct = Math.min(100, Number(ctx.fillPct || 0));
    $('#ctx-mod').textContent = ctx.modelRef; $('#ctx-mod').className = 'badge b-primary';
    $('#ctx-txt').textContent = fmt(ctx.promptTokens) + ' / ' + fmt(ctx.contextWindow) + ' (' + pct.toFixed(1) + '%)';
    $('#ctx-bar').style.width = Math.max(1.5, pct) + '%';
    $('#ctx-bar').className = 'fill' + (ctx.advice === 'compact' ? ' danger' : ctx.advice === 'watch' ? ' warn' : '');
  }
  $('#usage-models').innerHTML = models.map((m) =>
    '<div class="list-row" style="justify-content:space-between;gap:8px;flex-wrap:wrap;">' +
      '<strong>' + esc(m.modelId || m.modelRef) + '</strong>' +
      '<span class="mut mono">' + m.requests + ' req · ' + m.errors + ' err · ' + (m.avgLatencyMs || 0) + 'ms · cache ' + Number(m.cacheHitRatePct || 0).toFixed(0) + '% · ' + fmt(m.inputTokens) + '/' + fmt(m.outputTokens) + ' tok</span>' +
    '</div>').join('') || '<div class="empty-state">No requests yet.</div>';
  renderChart(state.chartRange === 'hourly' ? (sum.hourly || []) : (sum.daily || []));
}

function renderChart(buckets) {
  const wrap = $('#chart-wrap');
  if (!buckets.length) { wrap.innerHTML = '<div class="empty-state" style="padding:36px 8px;">No traffic recorded yet.</div>'; return; }
  const w = 480, h = 148, padL = 28, padR = 8, padT = 10, padB = 22;
  const maxReq = Math.max(1, ...buckets.map((b) => Number(b.requests || 0)));
  const step = (w - padL - padR) / buckets.length;
  const bw = Math.max(6, Math.min(26, step - 4));
  let bars = '', labels = '';
  buckets.forEach((b, i) => {
    const req = Number(b.requests || 0);
    const errCount = Number(b.errors || 0);
    const x = padL + i * step + (step - bw) / 2;
    const bh = (req / maxReq) * (h - padT - padB);
    const y = h - padB - bh;
    const totTok = Number(b.inputTokens || 0) + Number(b.cacheReadTokens || 0);
    const share = totTok > 0 ? Number(b.cacheReadTokens || 0) / totTok : 0;
    const ch = bh * share;
    const key = String(b.key || '');
    const shortKey = key.length > 10 ? key.slice(11) + 'h' : key.slice(5);
    bars += '<g><title>' + esc(key) + ': ' + req + ' reqs, ' + errCount + ' errs, cache ' + Math.round(share * 100) + '%</title>' +
      '<rect x="' + x.toFixed(1) + '" y="' + y.toFixed(1) + '" width="' + bw.toFixed(1) + '" height="' + Math.max(2, bh).toFixed(1) + '" rx="2.5" fill="' + (errCount > 0 ? 'var(--by-error)' : 'var(--by-primary)') + '" />' +
      (ch > 2 ? '<rect x="' + x.toFixed(1) + '" y="' + (h - padB - ch).toFixed(1) + '" width="' + bw.toFixed(1) + '" height="' + ch.toFixed(1) + '" rx="2" fill="var(--by-success)" opacity="0.9" />' : '') + '</g>';
    if (buckets.length <= 10 || i % Math.ceil(buckets.length / 6) === 0) {
      labels += '<text x="' + (x + bw / 2).toFixed(1) + '" y="' + (h - 5) + '" text-anchor="middle" fill="var(--by-fg-muted)" font-size="9.5">' + esc(shortKey) + '</text>';
    }
  });
  const grid = [0, 0.5, 1].map((r) => {
    const y = h - padB - r * (h - padT - padB);
    return '<line x1="' + padL + '" y1="' + y + '" x2="' + (w - padR) + '" y2="' + y + '" stroke="var(--by-line)" stroke-dasharray="2,2" />' +
      '<text x="' + (padL - 5) + '" y="' + (y + 3) + '" text-anchor="end" fill="var(--by-fg-muted)" font-size="9.5">' + Math.round(maxReq * r) + '</text>';
  }).join('');
  wrap.innerHTML = '<svg class="chart-svg" viewBox="0 0 ' + w + ' ' + h + '" preserveAspectRatio="none">' + grid + bars + labels + '</svg>';
}

function renderActivity() {
  const list = (state.overview.summary?.recentRequests || []).filter((r) => {
    if (state.feedQF === 'err' && !(r.statusCode >= 400 || r.error)) return false;
    if (state.feedQF === 'cached' && !(r.cacheReadTokens > 0)) return false;
    if (!state.feedSearch) return true;
    return (r.requestedModel + ' ' + r.modelRef + ' ' + r.routeReason + ' ' + r.statusCode + ' ' + (r.error || '')).toLowerCase().includes(state.feedSearch.toLowerCase());
  });
  $('#feed-list').innerHTML = list.map((r) => {
    const t = new Date(r.timestamp).toLocaleTimeString([], { hour12: false });
    const sc = r.statusCode < 300 ? 'b-ok' : r.statusCode < 500 ? 'b-warn' : 'b-err';
    return '<div class="list-row" style="flex-direction:column;align-items:stretch;gap:4px;">' +
      '<div style="display:flex;justify-content:space-between;align-items:center;gap:6px;flex-wrap:wrap;">' +
        '<div style="min-width:0;"><code>' + esc(r.requestedModel) + '</code> › <strong>' + esc(r.modelId || r.modelRef) + '</strong></div>' +
        '<div style="display:flex;gap:4px;flex-wrap:wrap;">' +
          (r.routeReason === 'vision-reroute' ? '<span class="badge b-primary" title="Image sent to the vision model">vision</span>' : '') +
          (r.effort ? '<span class="badge b-gray">' + esc(r.effort) + '</span>' : '') +
          '<span class="badge ' + sc + '">' + (Number(r.statusCode) || 0) + '</span></div>' +
      '</div>' +
      '<div style="display:flex;justify-content:space-between;gap:8px;flex-wrap:wrap;" class="mut mono">' +
        '<span>' + esc(t) + (r.stream ? ' · SSE' : '') + ' · ' + (Number(r.latencyMs) || 0) + 'ms' + (r.ttftMs ? ' (TTFT ' + r.ttftMs + 'ms)' : '') + '</span>' +
        '<span>In ' + fmt(r.inputTokens) + ' · Cache ' + fmt(r.cacheReadTokens) + ' · Out ' + fmt(r.outputTokens) + '</span>' +
      '</div>' +
      (r.error ? '<div class="mut" style="color:var(--by-error);">' + esc(r.error) + '</div>' : '') +
    '</div>';
  }).join('') || '<div class="empty-state">No matching requests yet.</div>';
}

function visionModelRefs() {
  const out = [];
  for (const p of state.config.providers || []) {
    if (!p.enabled) continue;
    for (const m of p.models || []) {
      if (m.enabled && (m.inputs || []).includes('image')) out.push({ ref: p.id + '/' + m.id, label: m.name || m.alias || m.id });
    }
  }
  return out;
}
function renderSettings() {
  const c = state.config;
  const sig = JSON.stringify([c.guardrails, c.vision, c.antigravity, c.server, visionModelRefs()]);
  if (sig === state.lastFormSig) return;
  state.lastFormSig = sig;
  $('#srv-lan').checked = !!c.server?.allowInsecureLan;
  const g = c.guardrails || {};
  $('#gd-rpm').value = g.maxRequestsPerMinute ?? '';
  $('#gd-concurrent').value = g.maxConcurrent ?? '';
  $('#gd-retries').value = g.maxRetries ?? '';
  $('#srv-port').value = c.server?.port ?? '';
  const v = c.vision || {};
  $('#vs-route').checked = !!v.autoRoute;
  const sel = $('#vs-model');
  const refs = visionModelRefs();
  sel.innerHTML = '<option value="">Auto (first enabled vision model)</option>' +
    refs.map((r) => '<option value="' + esc(r.ref) + '">' + esc(r.label) + '</option>').join('');
  if (v.model && !refs.some((r) => r.ref === v.model)) sel.insertAdjacentHTML('beforeend', '<option value="' + esc(v.model) + '">' + esc(v.model) + ' (unavailable)</option>');
  sel.value = v.model || '';
  const a = c.antigravity || {};
  $('#agy-prefix').value = a.modelPrefix || '';
  $('#agy-settings-path').value = a.settingsPath || '';
  $('#agy-ide-settings-path').value = a.ideSettingsPath || '';
  $('#agy-unlock-orch').checked = !!a.unlockOrchestrator;
}
function collectSettings() {
  const c = state.config;
  const num = (sel) => { const v = parseInt($(sel).value, 10); return Number.isFinite(v) ? v : 0; };
  c.guardrails = Object.assign({}, c.guardrails, {
    maxRequestsPerMinute: num('#gd-rpm'), maxConcurrent: num('#gd-concurrent'),
    maxRetries: num('#gd-retries'),
  });
  c.server = Object.assign({}, c.server, { port: num('#srv-port') || c.server.port, allowInsecureLan: $('#srv-lan').checked });
  c.vision = { autoRoute: $('#vs-route').checked, model: $('#vs-model').value };
  c.antigravity = Object.assign({}, c.antigravity, {
    modelPrefix: $('#agy-prefix').value, settingsPath: $('#agy-settings-path').value.trim(),
    ideSettingsPath: $('#agy-ide-settings-path').value.trim(), unlockOrchestrator: $('#agy-unlock-orch').checked,
  });
  const p = provider();
  if (p && $('#acct-headers').value.trim() !== Object.entries(p.customHeaders || {}).map(([k, v]) => k + ': ' + v).join('\\n')) {
    p.customHeaders = parseHeaders();
  }
}
function renderSyncBox() {
  const s = state.overview.antigravity || {};
  const rows = [
    ['App 2.0 / CLI', s.settingsPath, s.inSync],
    ['IDE', s.ide?.installed ? s.ide.settingsPath : 'not detected', s.ide?.installed ? s.ide.inSync : null],
    ['Desktop hook', s.desktopHook?.installed ? 'installed' : 'not installed', s.desktopHook?.installed ?? null],
  ];
  $('#sync-status-box').innerHTML = rows.map(([k, v, ok]) =>
    '<div class="toggle-row"><div><div class="toggle-label">' + esc(k) + '</div><div class="mut mono">' + esc(v || '—') + '</div></div>' +
    (ok === null ? '<span class="badge b-gray">n/a</span>' : ok ? '<span class="badge b-ok">In sync</span>' : '<span class="badge b-warn">Pending</span>') + '</div>'
  ).join('') + '<div class="mut" style="margin-top:6px;">' + (s.syncedKeys || []).length + ' DC AI models in the Antigravity picker.</div>';
}

async function applySync(action) {
  const r = await api('/api/antigravity/sync', 'POST', { action });
  if (settingsChanged(r)) state.restartHint = true;
  toast(action === 'remove' ? 'Removed DC AI from Antigravity' : 'Antigravity integration applied');
  await loadAll(false);
}

/* ---------- Updates ---------- */
function safeHTTPSUrl(u) { return (typeof u === 'string' && /^https:\\/\\/\\S+$/i.test(u.trim())) ? u.trim() : ''; }

async function checkUpdate(force = false) {
  if (state.updateLoading) return;
  state.updateLoading = true;
  const btn = $('#btn-check-update');
  const oldLabel = btn ? btn.textContent : '';
  if (force && btn) { btn.disabled = true; btn.textContent = 'Checking…'; }
  try {
    const r = await api('/api/update', force ? 'POST' : 'GET', force ? {} : undefined);
    state.updateCheckedAt = r.checkedAt || '';
    if (r.ok) {
      state.update = r;
      state.updateErr = '';
      if (force) {
        if (r.updateAvailable) {
          state.updateDismissed = false;
          toast('Update available: ' + (r.currentVersion || '') + ' → ' + (r.latestVersion || ''));
        } else {
          toast('Already up to date (' + (r.currentVersion || 'latest') + ')');
        }
      }
    } else {
      state.updateErr = r.error || 'Update check failed';
      if (force) toast(state.updateErr, 'err');
    }
  } catch (e) {
    state.updateErr = e.message || String(e);
    if (force) toast(state.updateErr, 'err');
  } finally {
    state.updateLoading = false;
    if (force && btn) { btn.disabled = false; btn.textContent = oldLabel; }
  }
  renderAlerts();
  renderUpdate();
}

function renderUpdate() {
  const curRaw = state.update?.currentVersion || state.overview?.version || '';
  const curLabel = curRaw ? (curRaw.startsWith('v') ? curRaw : 'v' + curRaw) : 'v—';
  const curBadge = $('#upd-current');
  if (curBadge) curBadge.textContent = curLabel;
  const box = $('#upd-status');
  if (!box) return;
  const checkedSuffix = state.updateCheckedAt ? ' · Checked ' + when(state.updateCheckedAt) : '';
  if (state.updateErr) {
    box.innerHTML = '<span class="badge b-warn">Check failed</span> ' + esc(state.updateErr) + esc(checkedSuffix);
    return;
  }
  const u = state.update;
  if (!u || !u.ok) {
    box.textContent = state.offline ? 'Gateway offline.' : 'Not checked yet.';
    return;
  }
  const safeUrl = safeHTTPSUrl(u.releaseUrl);
  const link = safeUrl ? ' · <a href="' + esc(safeUrl) + '" target="_blank" rel="noopener">Release notes</a>' : '';
  if (u.updateAvailable) {
    box.innerHTML = '<span class="badge b-primary">Update available</span> <strong>' + esc(u.latestVersion || '') + '</strong>' + link + esc(checkedSuffix);
  } else {
    box.innerHTML = '<span class="badge b-ok">Up to date</span> Latest: <strong>' + esc(u.latestVersion || curLabel) + '</strong>' + link + esc(checkedSuffix);
  }
}

/* ---------- Quota & billing (DC AI gateway) ---------- */
const BILLING_POLL_MS = 60000;
function usd(v) { return (typeof v === 'number' && isFinite(v)) ? '$' + v.toFixed(4).replace(/0+$/, '').replace(/[.]$/, '') : '—'; }
function cnt(v) { return (typeof v === 'number' && isFinite(v)) ? fmt(v) : '—'; }
function pctOf(used, limit) { return (typeof used === 'number' && typeof limit === 'number' && limit > 0) ? (used / limit) * 100 : undefined; }
function countdown(sec) { if (typeof sec !== 'number' || !isFinite(sec) || sec < 0) return ''; const h = Math.floor(sec / 3600); const m = Math.floor((sec % 3600) / 60); return (h ? h + 'h ' : '') + m + 'm'; }
function when(iso) { if (!iso) return '—'; const d = new Date(iso); return isNaN(d.getTime()) ? esc(iso) : d.toLocaleString([], { hour12: false }); }
function billMetric(label, value, sub, wide) {
  return '<div class="bill-metric' + (wide ? ' wide' : '') + '"><span class="bill-label">' + esc(label) + '</span><span class="bill-value">' + esc(value) + '</span>' + (sub ? '<span class="bill-sub">' + sub + '</span>' : '') + '</div>';
}
function billBar(pct) {
  if (typeof pct !== 'number') return '';
  const p = Math.max(0, Math.min(100, pct));
  return '<div class="track" style="margin-top:4px;"><div class="fill' + (p >= 90 ? ' danger' : p >= 70 ? ' warn' : '') + '" style="width:' + Math.max(1.5, p) + '%"></div></div>';
}
async function loadBilling(force = false) {
  if (state.billingLoading) return;
  if (!force && state.billingAt && Date.now() - state.billingAt < BILLING_POLL_MS) return;
  state.billingLoading = true;
  if (force) $('#bill-body').innerHTML = '<span class="mut">Loading quota…</span>';
  try {
    const r = force ? await api('/api/dcai/billing', 'POST', { force: true }) : await api('/api/dcai/billing');
    state.billingHasKey = r.hasKey !== false;
    state.billing = r.ok ? r.billing : null;
    state.billingErr = r.ok ? '' : (r.error || 'Quota data unavailable');
  } catch (e) {
    state.billing = null;
    state.billingErr = e.message || String(e);
  } finally {
    state.billingLoading = false;
    state.billingAt = Date.now();
    renderBilling();
  }
}
function renderBilling() {
  const body = $('#bill-body');
  const planEl = $('#bill-plan');
  const b = state.billing;
  planEl.hidden = !(b && b.plan);
  if (b && b.plan) planEl.textContent = b.plan + (b.quotaPeriod ? ' · ' + b.quotaPeriod : '');
  $('#bill-updated').textContent = b ? ('Updated ' + new Date(b.fetchedAt).toLocaleTimeString([], { hour12: false })) : '';
  if (!state.billingHasKey) {
    body.innerHTML = '<span class="mut">Add your DC AI API key in Account to see quota and billing.</span>';
    return;
  }
  if (!b) {
    body.innerHTML = state.billingAt ? '<span class="mut">Quota data unavailable' + (state.billingErr ? ': ' + esc(state.billingErr) : '') + '</span>' : '<span class="mut">Loading quota…</span>';
    return;
  }
  const w = b.window || {};
  const wPct = pctOf(w.usedUsd, w.limitUsd);
  const dPct = pctOf(b.dailyUsedUsd, b.dailyLimitUsd);
  const reset = countdown(w.resetInSeconds);
  let html = '<div class="bill-section" style="margin-top:0;">Current window</div><div class="bill-grid" style="margin-top:6px;">' +
    billMetric('Used', usd(w.usedUsd), typeof wPct === 'number' ? wPct.toFixed(0) + '% of limit' : '') +
    billMetric('Limit', usd(w.limitUsd)) +
    billMetric('Remaining', usd(w.remainingUsd)) +
    billMetric('Requests', cnt(w.totalRequests)) +
    billMetric('Tokens', cnt(w.tokens)) +
    billMetric(reset ? 'Resets in ' + reset : 'Resets at', when(w.resetsAt)) +
    (typeof wPct === 'number' ? '<div class="bill-metric wide">' + billBar(wPct) + '</div>' : '') +
  '</div>';
  html += '<div class="bill-section">Daily &amp; balance</div><div class="bill-grid" style="margin-top:6px;">' +
    billMetric('Spendable balance', usd(b.remainingSpendableUsd), (typeof b.hardLimitUsd === 'number' ? 'Hard limit ' + esc(usd(b.hardLimitUsd)) : '') + (typeof b.softLimitUsd === 'number' ? ' · Soft ' + esc(usd(b.softLimitUsd)) : '')) +
    billMetric('Daily quota', usd(b.dailyUsedUsd) + ' / ' + usd(b.dailyLimitUsd), typeof b.dailyRemainingUsd === 'number' ? esc(usd(b.dailyRemainingUsd)) + ' left' : '') +
    billMetric('Usage rate', typeof dPct === 'number' ? dPct.toFixed(0) + '%' : '—', b.dailyResetsAt ? 'Resets ' + when(b.dailyResetsAt) : '') +
    (typeof b.dailyUsedTokens === 'number' ? billMetric('Tokens today', cnt(b.dailyUsedTokens)) : '') +
    (typeof dPct === 'number' ? '<div class="bill-metric wide">' + billBar(dPct) + '</div>' : '') +
  '</div>';
  const costs = Array.isArray(b.windowCosts) ? b.windowCosts.slice(-8) : [];
  if (costs.length) {
    html += '<div class="bill-section">Recent window activity</div><table class="bill-table"><thead><tr><th>Window</th><th>Requests</th><th>Tokens</th><th>Cost (USD)</th></tr></thead><tbody>' +
      costs.map((c, i) => '<tr><td>' + esc(c.id || ('#' + (i + 1))) + (i === costs.length - 1 ? ' <span class="badge b-primary">Current</span>' : '') + '</td><td>' + cnt(c.requests) + '</td><td>' + cnt(c.tokens) + '</td><td>' + usd(c.costUsd) + '</td></tr>').join('') +
      '</tbody></table>';
  }
  if (Array.isArray(b.warnings) && b.warnings.length) {
    html += '<div class="mut" style="margin-top:8px;">Partial data: ' + esc(b.warnings.join('; ')) + '</div>';
  }
  body.innerHTML = html;
}

function setTab(tab) {
  state.tab = tab;
  $$('#tabs .tab').forEach((b) => {
    const on = b.dataset.tab === tab;
    b.classList.toggle('active', on);
    b.setAttribute('aria-selected', on ? 'true' : 'false');
    b.tabIndex = on ? 0 : -1;
  });
  $$('.panel').forEach((p) => p.classList.toggle('active', p.id === 'panel-' + tab));
  if (tab === 'usage') loadBilling(false);
  renderAlerts();
}

function initMaintenance() {
  const dialog = $('#uninstall-dialog');
  const reveal = $('#reveal-uninstall');
  const command = $('#uninstall-command');
  function reset() {
    command.textContent = '';
    $('#uninstall-status').textContent = '';
    $('#uninstall-details').hidden = true;
    $('#dismiss-uninstall').textContent = 'Cancel';
    reveal.classList.remove('hidden');
  }
  $('#review-uninstall').addEventListener('click', () => {
    reset();
    dialog.showModal();
  });
  dialog.addEventListener('close', reset);
  reveal.addEventListener('click', () => {
    if (!dialog.open) return;
    command.textContent = 'agy-dc-ai uninstall --purge --yes';
    $('#uninstall-details').hidden = false;
    $('#dismiss-uninstall').textContent = 'Close';
    reveal.classList.add('hidden');
    command.focus();
  });
  for (const action of ['repair', 'uninstall']) {
    const code = $('#' + action + '-command');
    const status = $('#' + action + '-status');
    $('#copy-' + action).addEventListener('click', async () => {
      if (!code.textContent) return;
      try {
        await navigator.clipboard.writeText(code.textContent);
        status.textContent = 'Command copied.';
      } catch {
        if (!code.textContent) return;
        code.focus();
        window.getSelection()?.selectAllChildren(code);
        status.textContent = 'Clipboard unavailable. Copy the selected command manually.';
      }
    });
  }
}

function init() {
  initMaintenance();
  syncTheme();
  if (window.matchMedia) window.matchMedia('(prefers-color-scheme: dark)').addEventListener?.('change', syncTheme);
  new MutationObserver(syncTheme).observe(document.documentElement, { attributes: true, attributeFilter: ['style', 'class'] });
  $('#btn-theme').onclick = toggleThemeOverride;
  $('#btn-refresh').onclick = () => loadAll(false);
  $('#btn-retry-offline').onclick = () => loadAll(false);
  $('#btn-welcome-connect').onclick = () => { setTab('account'); $('#acct-key').focus(); };
  $('#btn-dismiss-restart').onclick = () => { state.restartHint = false; renderAlerts(); };
  $('#btn-dismiss-update').onclick = () => { state.updateDismissed = true; renderAlerts(); };
  $$('#tabs .tab').forEach((b) => { b.onclick = () => setTab(b.dataset.tab); });
  $('#model-search').oninput = (e) => { state.modelSearch = e.target.value; renderCatalog(); };
  $('#btn-refresh-models').onclick = withBusy($('#btn-refresh-models'), 'Refreshing…', refreshModels);
  $('#btn-enable-all').onclick = withBusy($('#btn-enable-all'), 'Saving…', () => setAllModels(true));
  $('#btn-disable-all').onclick = withBusy($('#btn-disable-all'), 'Saving…', () => setAllModels(false));
  $('#btn-acct-connect').onclick = withBusy($('#btn-acct-connect'), 'Loading…', connectAccount);
  $('#btn-acct-test').onclick = withBusy($('#btn-acct-test'), 'Testing…', () => testAccount('/api/test', 'Connection'));
  $('#btn-acct-tools').onclick = withBusy($('#btn-acct-tools'), 'Testing…', () => testAccount('/api/test-tools', 'Tool calling'));
  $('#btn-acct-disable').onclick = withBusy($('#btn-acct-disable'), 'Saving…', disableAccount);
  $('#acct-headers').oninput = () => setDirty(true);
  $('#acct-api').onchange = () => {
    state.acctApiDirty = true;
    if (provider()?.apiKey) withBusy(null, '', () => setProviderAPI($('#acct-api').value))();
  };
  $$('#panel-settings .cfg').forEach((el) => { el.addEventListener('change', () => setDirty(true)); el.addEventListener('input', () => setDirty(true)); });
  const doSave = withBusy($('#btn-save'), 'Saving…', async () => { collectSettings(); await saveConfig(); toast('Saved & applied'); });
  $('#btn-save').onclick = doSave;
  $('#btn-pending-apply').onclick = () => (state.dirty ? doSave() : withBusy(null, '', () => applySync('apply'))());
  $('#btn-agy-apply').onclick = withBusy($('#btn-agy-apply'), 'Applying…', async () => { if (state.dirty) { collectSettings(); await saveConfig(); } await applySync('apply'); });
  $('#btn-agy-remove').onclick = withBusy($('#btn-agy-remove'), 'Removing…', () => applySync('remove'));
  $('#btn-reset-metrics').onclick = withBusy($('#btn-reset-metrics'), 'Clearing…', async () => { await api('/api/metrics/reset', 'POST', {}); await loadAll(false); });
  $$('#chart-range .seg-btn').forEach((b) => { b.onclick = () => { state.chartRange = b.dataset.range; $$('#chart-range .seg-btn').forEach((x) => x.classList.toggle('active', x === b)); renderUsage(); }; });
  $$('#feed-qf .seg-btn').forEach((b) => { b.onclick = () => { state.feedQF = b.dataset.q; $$('#feed-qf .seg-btn').forEach((x) => x.classList.toggle('active', x === b)); renderActivity(); }; });
  $('#feed-search').oninput = (e) => { state.feedSearch = e.target.value; renderActivity(); };
  $('#btn-bill-refresh').onclick = () => loadBilling(true);
  $('#btn-check-update').onclick = () => checkUpdate(true);
  loadAll(false);
  checkUpdate(false);
  setInterval(() => { loadAll(true); if (state.tab === 'usage') loadBilling(false); }, 3500);
}
init();
</script>
</body>
</html>`;

const app = new SidecarApp();

app.page('/', () => new Response(HTML, { contentType: 'text/html; charset=utf-8' }));

const post = (path, timeout) => (data) => proxyGateway(path, { method: 'POST', body: JSON.stringify(data || {}) }, timeout);

app.api('/api/overview', () => proxyGateway('/api/v1/overview'), 'GET');
app.api('/api/config', () => proxyGateway('/api/v1/config'), 'GET');
app.api('/api/config', (data) => proxyGateway('/api/v1/config?sync=1', { method: 'PUT', body: JSON.stringify(data || {}) }), 'PUT');
app.api('/api/test', post('/api/v1/providers/test', 35000), 'POST');
app.api('/api/test-tools', post('/api/v1/providers/test-tools', 45000), 'POST');
app.api('/api/models', post('/api/v1/providers/models', 25000), 'POST');
app.api('/api/dcai/refresh', post('/api/v1/dcai/refresh', 30000), 'POST');
app.api('/api/dcai/billing', () => proxyGateway('/api/v1/dcai/billing', {}, 15000), 'GET');
app.api('/api/dcai/billing', () => proxyGateway('/api/v1/dcai/billing?force=1', { method: 'POST', body: '{}' }, 15000), 'POST');
app.api('/api/update', () => proxyGateway('/api/v1/update', {}, 15000), 'GET');
app.api('/api/update', () => proxyGateway('/api/v1/update?force=1', { method: 'POST', body: '{}' }, 15000), 'POST');
app.api('/api/antigravity/sync', post('/api/v1/antigravity/sync'), 'POST');
app.api('/api/metrics/reset', post('/api/v1/metrics/reset'), 'POST');

app.run();
