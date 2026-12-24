#!/usr/bin/env node
// The site as Firebase Hosting serves it, locally (web D19): the Hosting emulator of the pinned
// firebase-tools (.firebase-tools-version, the one place the version lives) on out/ with the
// generated firebase.json, at http://localhost:8080. No login: the project is a demo- one.
//
// The CLI lives in its own prefix, node_modules/.cache/firebase-tools-<version> (so `npm ci` clears
// it), installed with npm's install scripts off, as the deploy runs it. One package then gets its
// install script: re2, the native RE2 that the emulator's static server (superstatic) loads for
// firebase.json's `regex` rules. Without it superstatic falls back to JavaScript's RegExp, which
// cannot parse RE2's (?P<name>…), and the emulator dies on the first request (C1's first CI run).
// With it the emulator matches with RE2, as Hosting does.
//
//   node scripts/hosting.mjs exec     check deployed routes, then exercise the local export
//   node scripts/hosting.mjs serve    the deployment configuration until Ctrl-C
//   node scripts/hosting.mjs checks   Playwright, links and Lighthouse against the local export
//   node scripts/hosting.mjs version  the pinned firebase-tools version
import { spawnSync } from 'node:child_process';
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { dirname, join, matchesGlob, relative, resolve } from 'node:path';
import { marketingPaths } from './lib/hosting.mjs';

const ROOT = resolve(import.meta.dirname, '..');
const BASE = 'http://localhost:8080';
const PROJECT = 'demo-ryft';
const NEEDS = [
  'out/index.html',
  'out/sticker.html',
  'out/.well-known/apple-app-site-association',
  'firebase.json',
];

const cmd = process.argv[2];
if (cmd === 'version') {
  console.log(version());
} else if (cmd === 'exec' || cmd === 'serve') {
  for (const f of NEEDS) {
    if (!existsSync(join(ROOT, f))) fail(`hosting: ${f} is missing; run \`npm run build\` first.`);
  }
  const firebase = cli();
  const only = ['--only', 'hosting', '--project', PROJECT];
  const checks = 'node scripts/hosting.mjs checks';
  const env = { ...process.env, NO_UPDATE_NOTIFIER: '1' };
  const stage = mkdtempSync(join(tmpdir(), 'ryft-hosting-'));
  // Ctrl-C reaches the emulator, which stops; this process outlives it so `finally` removes the copy.
  process.on('SIGINT', () => {});
  let code;
  try {
    const main = [...only, '--config', stageMainSite(stage)];
    if (cmd === 'exec') {
      // Check the unmodified deployment first. Never follow www or send fixture data to Framer.
      code = run(
        firebase,
        ['emulators:exec', ...main, `node scripts/check-hosting.mjs --base ${BASE} --emulator`],
        env,
      );
      if (code === 0) {
        // The separate offline suite still exercises the underlying static export, including
        // accessibility and Lighthouse. Keep its browser requests inside the local emulator.
        const preview = join(stage, 'export.json');
        const config = JSON.parse(readFileSync(join(stage, 'firebase.json'), 'utf8'));
        config.hosting.redirects = config.hosting.redirects.filter((r) => !marketingPaths.includes(r.source));
        writeFileSync(preview, JSON.stringify(config));
        code = run(firebase, ['emulators:exec', ...only, '--config', preview, checks], {
          ...env,
          DOCS_BASE_URL: '',
        });
      }
    } else {
      code = run(firebase, ['emulators:start', ...main], env);
    }
  } finally {
    rmSync(stage, { recursive: true, force: true });
  }
  if (code !== 0) debugLog();
  if (cmd === 'exec') {
    // The guide's own Hosting site (web D32) on 8091: not 5000 (macOS AirPlay), not 8081/8082
    // (the local stack's ingest and api, docker-compose.yml).
    const config = JSON.parse(readFileSync(join(ROOT, 'science-docs/firebase.docs.json'), 'utf8'));
    // Superstatic merges missing keys from firebase.json in the working directory.
    // The separate docs site must never inherit the main site's redirects or app fallbacks.
    config.hosting.redirects ??= [];
    config.hosting.rewrites ??= [];
    config.emulators = { hosting: { host: 'localhost', port: 8091 }, ui: { enabled: false } };
    const copy = join(ROOT, 'firebase.docs.json');
    writeFileSync(copy, JSON.stringify(config, null, 2) + '\n');
    const docs = run(
      firebase,
      [
        'emulators:exec',
        ...only,
        '--config',
        copy,
        'npx --no playwright test science-docs.spec.ts --output=test-results/science-docs',
      ],
      {
        ...env,
        DOCS_BASE_URL: 'http://localhost:8091',
        PLAYWRIGHT_HTML_OUTPUT_DIR: 'playwright-report/science-docs',
      },
    );
    if (docs !== 0) debugLog();
    code ||= docs;
  }
  process.exit(code);
} else if (cmd === 'checks') {
  const steps = [
    ['Playwright', 'npx', ['--no', 'playwright', 'test']],
    ['links', 'npm', ['run', 'links']],
    ['Lighthouse', 'npm', ['run', 'lighthouse']],
  ];
  const failed = [];
  for (const [name, bin, args] of steps) {
    console.log(`\nhosting: ${name}`);
    if (run(bin, args, process.env) !== 0) failed.push(name);
  }
  if (failed.length) fail(`\nhosting: failed: ${failed.join(', ')}.`);
  console.log('\nhosting: Playwright, links and Lighthouse passed.');
} else {
  fail('usage: node scripts/hosting.mjs exec|serve|checks|version');
}

function version() {
  const v = readFileSync(join(ROOT, '.firebase-tools-version'), 'utf8').trim();
  if (!/^\d+\.\d+\.\d+$/.test(v)) {
    fail(`hosting: .firebase-tools-version must hold one exact version, not ${JSON.stringify(v)}.`);
  }
  return v;
}

// Hosting applies ignore when selecting files to upload. The emulator serves its public
// directory directly, so give it the files selected by the generated release config.
function stageMainSite(stage) {
  const config = join(ROOT, 'firebase.json');
  const { hosting } = JSON.parse(readFileSync(config, 'utf8'));
  const source = join(ROOT, hosting.public);
  for (const entry of readdirSync(source, { recursive: true, withFileTypes: true })) {
    if (!entry.isFile()) continue;
    const file = join(entry.parentPath, entry.name);
    const path = relative(source, file);
    if (hosting.ignore.some((pattern) => matchesGlob(path, pattern))) continue;
    const dest = join(stage, hosting.public, path);
    mkdirSync(dirname(dest), { recursive: true });
    copyFileSync(file, dest);
  }
  const stagedConfig = join(stage, 'firebase.json');
  copyFileSync(config, stagedConfig);
  return stagedConfig;
}

// The pinned CLI's bin, installed on first use: the whole tree without install scripts, then re2's
// alone (npm rebuild re2), and re2 must load from where superstatic requires it.
function cli() {
  const v = version();
  const dir = join(ROOT, 'node_modules', '.cache', `firebase-tools-${v}`);
  const bin = join(dir, 'node_modules', '.bin', 'firebase');
  const where = relative(ROOT, dir);
  const npm = (args, scripts) => {
    const env = {
      ...process.env,
      npm_config_ignore_scripts: scripts ? 'false' : 'true',
      npm_config_update_notifier: 'false',
    };
    return run('npm', [...args, '--prefix', dir, '--no-audit', '--no-fund'], env);
  };
  if (!existsSync(bin)) {
    console.log(`hosting: installing firebase-tools ${v} into ${where}, install scripts off`);
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, 'package.json'), '{ "private": true }\n');
    if (npm(['install', '--save-exact', `firebase-tools@${v}`], false) !== 0 || !existsSync(bin)) {
      fail(`hosting: npm could not install firebase-tools ${v} into ${where}.`);
    }
  }
  if (!re2Loads(dir)) {
    console.log("hosting: building re2 (its install script alone), for firebase.json's regex rules");
    npm(['rebuild', 're2'], true);
    if (!re2Loads(dir)) {
      console.error(`hosting: re2 does not load in ${where}, so the emulator would die on (?P<name>...).`);
      fail('hosting: delete that folder and run again (re2 needs its prebuilt binary or node-gyp).');
    }
  }
  return bin;
}

// re2 as superstatic resolves it (its own node_modules, then the prefix's).
function re2Loads(dir) {
  try {
    createRequire(join(dir, 'node_modules', 'superstatic', 'package.json'))('re2');
    return true;
  } catch {
    return false;
  }
}

// The emulator's own log, when it failed: why it stopped is there, not on stdout.
function debugLog() {
  const log = join(ROOT, 'firebase-debug.log');
  if (!existsSync(log)) return;
  const lines = readFileSync(log, 'utf8').trimEnd().split('\n');
  console.error(`\nhosting: the last ${Math.min(lines.length, 80)} lines of firebase-debug.log:`);
  console.error(lines.slice(-80).join('\n'));
}

function run(bin, args, env) {
  const r = spawnSync(bin, args, { cwd: ROOT, stdio: 'inherit', env });
  if (r.error) console.error(`hosting: ${bin}: ${r.error.message}`);
  return r.status ?? 1;
}

function fail(message) {
  console.error(message);
  process.exit(1);
}
