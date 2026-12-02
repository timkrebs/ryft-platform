#!/usr/bin/env node
// Project the pinned app's tracker data into the fields used on the beta pages.
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { parseArgs } from 'node:util';
import { format, resolveConfig } from 'prettier';

const ROOT = resolve(import.meta.dirname, '..');
const { values } = parseArgs({ options: { app: { type: 'string' }, check: { type: 'boolean' } } });
const app = resolve(ROOT, values.app ?? process.env.RYFT_APP_DIR ?? '../../app');
const source = join(app, 'Content/trackers.json');
const output = join(ROOT, 'src/content/trackers.json');

if (!existsSync(source)) {
  const message = `trackers: ${source} not found (set RYFT_APP_DIR or pass --app).`;
  if (values.check && !process.env.CI) {
    console.warn(`${message} Skipping the drift check outside CI.`);
    process.exit(0);
  }
  console.error(message);
  process.exit(1);
}

const { health_access, trackers } = JSON.parse(readFileSync(source, 'utf8'));
const snapshot = {
  health_access: { steps: health_access.steps },
  trackers: trackers
    .filter(({ id }) => id !== 'other')
    .map(({ id, name, form, capabilities, capability_notes, limits }) => ({
      id,
      name,
      form,
      capabilities,
      capability_notes,
      limits,
    })),
};

const json = await format(JSON.stringify(snapshot), {
  ...(await resolveConfig(output)),
  filepath: output,
});
if (values.check) {
  if (!existsSync(output) || readFileSync(output, 'utf8') !== json) {
    console.error('trackers: src/content/trackers.json is out of date. Run `npm run trackers`.');
    process.exit(1);
  }
  console.log(`trackers: up to date (${snapshot.trackers.length} data sources).`);
} else {
  mkdirSync(dirname(output), { recursive: true });
  writeFileSync(output, json);
  console.log(`trackers: wrote ${snapshot.trackers.length} data sources to src/content/trackers.json.`);
}
