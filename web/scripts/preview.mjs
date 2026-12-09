#!/usr/bin/env node
// A quick local preview of out/ without Firebase Hosting: the lookup of cleanUrls ($uri,
// $uri.html, $uri/index.html, then 404.html). For the real thing, with headers, CSP, redirects
// and the app-link routes, use `npm run hosting` (the Hosting emulator, web D19).
//
//   node scripts/preview.mjs [port]
import { createReadStream, existsSync, statSync } from 'node:fs';
import { createServer } from 'node:http';
import { extname, join, normalize, resolve } from 'node:path';

const docs = process.argv.includes('--docs');
const OUT = resolve(import.meta.dirname, docs ? '../out/science/docs' : '../out');
const port = Number(process.argv.slice(2).find((arg) => arg !== '--docs') ?? (docs ? 4398 : 4321));
const types = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css',
  '.js': 'text/javascript',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.webp': 'image/webp',
  '.avif': 'image/avif',
  '.woff2': 'font/woff2',
  '.xml': 'application/xml',
  '.txt': 'text/plain; charset=utf-8',
  '.webmanifest': 'application/manifest+json',
};

createServer((req, res) => {
  const path = normalize(decodeURIComponent(new URL(req.url ?? '/', 'http://x').pathname));
  const appLink = !docs && /^\/(day|sleep|insights|train|auth|invite)(\/|$)/.test(path);
  const stickerLink = !docs && /^\/h(?:\/|$)/.test(path);
  const candidates = stickerLink
    ? ['/sticker.html']
    : appLink
      ? ['/open.html']
      : [path, `${path}.html`, join(path, 'index.html'), path === '/' ? '/index.html' : ''];
  for (const c of candidates.filter(Boolean)) {
    const file = join(OUT, c);
    if (file.startsWith(OUT) && existsSync(file) && statSync(file).isFile()) {
      const type = c.includes('.well-known/apple-app-site-association')
        ? 'application/json'
        : types[extname(file)];
      res.writeHead(200, { 'content-type': type ?? 'application/octet-stream' });
      createReadStream(file).pipe(res);
      return;
    }
  }
  res.writeHead(404, { 'content-type': 'text/html; charset=utf-8' });
  createReadStream(join(OUT, '404.html')).pipe(res);
}).listen(port, () => console.log(`preview: http://localhost:${port}`));
