import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { join, resolve } from 'node:path';
import { createHash } from 'node:crypto';
import { evaluate } from '@mdx-js/mdx';
import matter from 'gray-matter';
import { createElement as el } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import * as runtime from 'react/jsx-runtime';
import remarkGfm from 'remark-gfm';
import { readRecord } from './lib/app-icon.mjs';
import { browserIcons, favicons, icoIcon, svgIcon, touchIcon } from '../src/lib/icon-links.mjs';
import { renderFormula } from '../src/lib/mathml.mjs';
import en from '../messages/en.json' with { type: 'json' };
import { guides } from '../science-docs/topics.mjs';
import { signalFigure } from '../science-docs/illustration.mjs';

const root = resolve(import.meta.dirname, '..');
const out = join(root, 'out/science/docs');
const { icon, apple } = browserIcons(readRecord().version);
const iconLink = (rel, { url, sizes, type }) =>
  `<link rel="${rel}" href="${url}" sizes="${sizes}" type="${type}">`;
const iconLinks = [
  ...icon.map((png) => iconLink('icon', png)),
  ...apple.map((png) => iconLink('apple-touch-icon', png)),
].join('');
const origin = 'https://docs.ryftlab.de';
const main = 'https://ryftlab.de';
const { data, content } = matter(await readFile(join(root, 'content/science/en.mdx'), 'utf8'));
const palette = await readFile(join(root, 'src/styles/atlas-palette.css'), 'utf8');
const css = palette + (await readFile(join(root, 'science-docs/docs.css'), 'utf8'));
const cssFile = 'docs-' + createHash('sha256').update(css).digest('hex').slice(0, 12) + '.css';
const escape = (text) =>
  String(text)
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
const local = (id) => './' + id;
const sections = content.split(/^<h2 id="([a-z-]+)">.*?<\/h2>\s*$/m);
const methods = new Map();
for (let i = 1; i < sections.length; i += 2) methods.set(sections[i], sections[i + 1]);
if (methods.size !== guides.length || guides.some(({ id }) => !methods.has(id)))
  throw new Error('Science docs navigation and MDX section IDs differ');

const components = {
  Formula: ({ tex }) =>
    el('div', { className: 'formula', tabIndex: 0, dangerouslySetInnerHTML: { __html: renderFormula(tex) } }),
  table: (props) =>
    el(
      'div',
      { className: 'table-wrap', tabIndex: 0, role: 'region', 'aria-label': 'Reference table' },
      el('table', props),
    ),
  a: ({ href, ...props }) => {
    if (href?.startsWith('#') && !methods.has(href.slice(1))) throw new Error('Unknown reference: ' + href);
    return el('a', { ...props, href: href?.startsWith('#') ? local(href.slice(1)) : href });
  },
};
const overview = {
  id: 'overview',
  title: 'Science overview',
  group: 'Get started',
  lead: 'Explore the signals, baselines and formulas behind your daily ryft scores.',
};
const index = {
  id: 'topics',
  title: 'Topic index',
  group: 'Get started',
  lead: 'Find a method by score, input signal or scoring term.',
};
const pages = [overview, index, ...guides];
const groups = [...new Set(pages.map((page) => page.group))];
const logo =
  '<svg viewBox="0 0 4 5" fill="currentColor" aria-hidden="true"><path d="M0 0h3v1H0zM3 1h1v1H3zM1 2h2v1H1zM0 3h1v2H0zM2 3h1v1H2zM3 4h1v1H3z"/></svg>';
const wordmark = `<a class="wordmark" href="./overview" aria-label="ryft science documentation home">${logo}<b>ryft</b><span> / </span>Science</a>`;
const glyphs = {
  readiness: 'M2 6h2V4h2V2h2v2h2v2h2v2H8v4H6V8H2z',
  recovery: 'M1 6h3l1-3 2 7 2-6 1 2h3v2H9l-2 5-2-6-1 1H1z',
  strain: 'M1 10h3v3H1zM5 7h3v6H5zM9 2h3v11H9z',
  sleep: 'M9 1H5v2H3v2H1v5h2v2h2v1h6v-2h2V9H9V7H7V4h2z',
};
function badge(item) {
  return `<span aria-hidden="true" class="score-icon ${item.color}"><svg viewBox="0 0 14 14"><path fill="currentColor" d="${glyphs[item.id]}"/></svg></span>`;
}
function nav(current) {
  return groups
    .map(
      (group) =>
        `<div class="nav-group"><p>${group}</p>${pages
          .filter((p) => p.group === group)
          .map(
            (p) => `<a href="${local(p.id)}" ${p.id === current ? 'aria-current="page"' : ''}>${p.title}</a>`,
          )
          .join('')}</div>`,
    )
    .join('');
}
function layout(page, toc, body) {
  const anchors = toc.map(([id, text]) => `<a href="#${id}">${text}</a>`).join('');
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="theme-color" content="white"><title>${escape(page.title)} · ryft Science</title><meta name="description" content="${escape(page.lead)}"><link rel="canonical" href="${origin}/${page.id}">${iconLinks}<link rel="stylesheet" href="./${cssFile}"></head><body>
  <a class="skip" href="#content">Skip to content</a>
  <header class="mast"><div>${wordmark}<nav aria-label="Site links"><a class="index-link" href="./topics">Topic index</a><a href="${main}/">ryft home <span aria-hidden="true">↗</span></a></nav></div></header>
  <details class="mobile-nav"><summary>Browse documentation</summary><nav aria-label="Documentation">${nav(page.id)}</nav></details>
  <div class="layout"><aside class="sidebar"><nav aria-label="Documentation">${nav(page.id)}</nav><a class="help" href="${main}/support">ryft support ↗</a></aside>
  <main id="content"><p class="crumb"><a href="./overview">Science</a><span>/</span>${page.group}</p>
  <h1>${page.title}</h1><p class="lead">${page.lead}</p>${body}
  <footer><span>ryft Science</span><a href="${main}/science">Full scoring reference ↗</a></footer></main>
  <aside class="contents"><nav aria-label="On this page"><p>On this page</p>${anchors}</nav></aside></div></body></html>`;
}
function heading(id, title) {
  return `<h2 id="${id}">${title}</h2>`;
}
function scoreCards() {
  return guides
    .filter((g) => g.group === 'Daily scores')
    .map(
      (g) =>
        `<a class="entry" href="${local(g.id)}">${badge(g)}<strong>${g.title}</strong><p>${g.lead}</p><span class="arrow" aria-hidden="true">↗</span></a>`,
    )
    .join('');
}
const ovSections = [
  ['how-it-works', 'How scoring works'],
  ['scores', 'The four scores'],
  ['interpretation', 'Reading a result'],
];
const ovBody = `<div class="hero-figure">${signalFigure()}<div class="figure-caption"><span>Scoring model</span><a href="./versions">${escape(data.model)} ↗</a></div></div>
${heading(...ovSections[0])}<p>ryft starts with readings your devices write to Apple Health. It resolves overlaps, compares overnight signals with your recent history, and combines the available inputs into scores.</p>
<ol class="path-list"><li><a href="./sources">Choose the source<span>How ryft handles overlapping devices</span></a></li><li><a href="./baselines">Establish a baseline<span>What changes during calibration</span></a></li></ol>
${heading(...ovSections[1])}<div class="cards">${scoreCards()}</div>
${heading(...ovSections[2])}<p>When a number looks unusual, start by checking which signals were available. For a change that coincides with a habit, the journal compares groups of mornings and shows how uncertain the difference is.</p><div class="related"><a href="./limitations">Limits of the scores →</a><a href="./journal">Journal insights →</a></div>`;
const indexGroups = groups
  .filter((g) => g !== 'Get started')
  .map((g) => [g.toLowerCase().replaceAll(' ', '-'), g]);
const indexBody = indexGroups
  .map(
    ([id, name]) =>
      heading(id, name) +
      guides
        .filter((p) => p.group === name)
        .map(
          (p) =>
            `<a class="term" href="${local(p.id)}"><strong>${p.title}</strong><span>${p.terms}</span></a>`,
        )
        .join(''),
  )
  .join('');
await mkdir(out, { recursive: true });
const save = (name, text) => writeFile(join(out, name), text);
const overviewHtml = layout(overview, ovSections, ovBody);
await save('index.html', overviewHtml);
await save('overview.html', overviewHtml);
await save('topics.html', layout(index, indexGroups, indexBody));
for (const [i, page] of guides.entries()) {
  const { default: Content } = await evaluate(methods.get(page.id), {
    ...runtime,
    remarkPlugins: [remarkGfm],
    development: false,
  });
  const reference = renderToStaticMarkup(el(Content, { components }));
  const toc = [
    ['context', 'How to read it'],
    ['method', 'Method details'],
    ['example', page.question],
  ];
  const next = guides[i + 1] ?? index;
  const notice =
    page.group === 'Daily scores' || page.id === 'baselines'
      ? `<p class="wellness" role="note">${escape(en.home.scores.disclaimer)}</p>`
      : '';
  const body = `<div class="model"><span class="status"></span> Model ${escape(data.model)} <span>·</span> Reviewed ${escape(data.checked)}</div>
  ${heading(...toc[0])}<p>${page.context}</p>${heading(...toc[1])}${notice}<article>${reference}</article>
  ${heading(...toc[2])}<p>${page.answer}</p><a class="next" href="${local(next.id)}"><small>Continue reading</small><strong>${next.title} →</strong></a>`;
  await save(page.id + '.html', layout(page, toc, body));
}
await save(cssFile, css);
await save(
  '404.html',
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex"><title>Page not found · ryft Science</title>${iconLinks}<link rel="stylesheet" href="/${cssFile}"></head><body><main class="not-found"><h1>Page not found</h1><p>Browse the <a href="/overview">science overview</a> or the <a href="/topics">topic index</a>.</p></main></body></html>`,
);
for (const { name } of [...favicons, svgIcon, icoIcon, touchIcon]) {
  await save(name, await readFile(join(root, 'public', name)));
}
await save('robots.txt', `User-agent: *\nAllow: /\nSitemap: ${origin}/sitemap.xml\n`);
await save(
  'sitemap.xml',
  `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">${pages.map((p) => `<url><loc>${origin}/${p.id}</loc></url>`).join('')}</urlset>`,
);
console.log(`Science documentation: ${pages.length} pages for ${origin}, model ${data.model}`);
