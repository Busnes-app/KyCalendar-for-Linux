// Writes app/themes.json from ky-ui's theme catalogue, resolving every CSS colour to #rrggbb.
//   node scripts/themes.mjs <ky-ui checkout> [ref]          write
//   node scripts/themes.mjs <ky-ui checkout> <ref> --check  fail when the file is out of date
import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';

const [repo, ref = 'origin/main', flag] = process.argv.slice(2);
if (!repo) throw new Error('usage: themes.mjs <ky-ui checkout> [ref] [--check]');
const git = (...args) => execFileSync('git', ['-C', repo, ...args], { encoding: 'utf8' });
const commit = git('rev-parse', ref).trim();
const source = git('show', `${commit}:src/themes.js`);
const css = git('show', `${commit}:src/tokens.css`);
const { THEME_CATALOG, THEME_PAIRS, THEME_PALETTES } =
  await import('data:text/javascript,' + encodeURIComponent(source));

const hex = c => '#' + c.map(v => Math.round(v).toString(16).padStart(2, '0')).join('');
const channels = h => [1, 3, 5].map(i => parseInt(h.slice(i, i + 2), 16));
const blend = (top, under, share) => top.map((v, i) => v * share + under[i] * (1 - share));
// under is the surface a translucent colour is drawn on.
function resolve(value, under) {
  if (/^#[0-9a-f]{6}$/i.test(value)) return value.toLowerCase();
  let m = /^rgba\((\d+), (\d+), (\d+), ([\d.]+)\)$/.exec(value);
  if (m) return hex(blend([+m[1], +m[2], +m[3]], channels(under), +m[4]));
  m = /^color-mix\(in srgb, (\S+) (\d+)%, (\S+)\)$/.exec(value);
  if (m) return hex(blend(channels(resolve(m[1], under)), channels(resolve(m[3], under)), m[2] / 100));
  throw new Error(`cannot resolve ${value}`);
}
const root = name => {
  const m = new RegExp(`--ky-${name}: (#[0-9a-f]{6});`).exec(css);
  if (!m) throw new Error(`no --ky-${name}`);
  return m[1];
};
// Busnes lives only in tokens.css: read its block.
function busnes(id) {
  const at = css.indexOf(`:root[data-ky-theme="${id}"] {`);
  const block = css.slice(at, css.indexOf('}', at));
  return key => new RegExp(`--ky-${key}: ([^;]+);`).exec(block)[1];
}

const themes = {};
for (const { id, name, scheme } of THEME_CATALOG) {
  let p = THEME_PALETTES[id];
  if (!p) {
    const get = busnes(id);
    p = { bg: get('bg'), panel: get('panel'), panelHover: get('panel-hover'), ink: get('ink'), inkStrong: get('ink-strong'),
      inkMuted: get('ink-muted'), accent: get('accent'), accentSoft: get('accent-soft'), line: get('line'),
      lineStrong: get('line-strong'), sidebarStart: get('sidebar-start'), buttonText: get('button-text') };
  }
  const c = v => resolve(v, p.panel);
  themes[id] = { name, dark: scheme === 'dark', bg: c(p.bg), panel: c(p.panel), panelHover: c(p.panelHover), ink: c(p.ink),
    inkStrong: c(p.inkStrong), inkMuted: c(p.inkMuted), accent: c(p.accent), accentSoft: c(p.accentSoft), line: c(p.line),
    lineStrong: c(p.lineStrong), sidebar: c(p.sidebarStart), buttonText: c(p.buttonText),
    danger: c(p.danger ?? root(`danger-${scheme}`)), success: c(p.success ?? root(`success-${scheme}`)),
    warning: c(p.warning ?? root(`warning-${scheme}`)) };
}
const pairs = THEME_PAIRS.map(({ id, name, light, dark, brand }) => ({ id, name, light, dark, brand: brand ?? '' }));
const text = JSON.stringify({ source: `ky-ui ${commit}`, pairs, themes }, null, 1) + '\n';
const file = new URL('../app/themes.json', import.meta.url);
if (flag === '--check') {
  const strip = t => t.replace(/"source": "[^"]*"/, '');
  if (strip(readFileSync(file, 'utf8')) !== strip(text)) { console.error('app/themes.json is out of date'); process.exit(1); }
} else writeFileSync(file, text);
