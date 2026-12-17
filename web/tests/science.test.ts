import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import matter from 'gray-matter';
import { describe, expect, it } from 'vitest';

// /science describes one scoring model, by hand. When the platform moves to a new model
// version (SCORING.md → "ModelVersion = …"), this fails until the page is updated.
// The platform is this repository's root (web/..), so SCORING.md is always there.
const SCORING = resolve('../docs/SCORING.md');

const front = () =>
  matter(readFileSync('content/science/en.mdx', 'utf8')).data as { model: string; checked: string };

describe('science page', () => {
  it('names its model version in the text', () => {
    const text = readFileSync('content/science/en.mdx', 'utf8');
    expect(text).toContain(`**${front().model}**`);
  });

  it("matches the platform's model version (SCORING.md)", () => {
    const line = readFileSync(SCORING, 'utf8').match(/ModelVersion = "([^"]+)"/);
    expect(line, 'SCORING.md has no ModelVersion line').not.toBeNull();
    expect(front().model, 'update content/science/en.mdx for the new model').toBe(line![1]);
  });

  it('explains the usual range after the baseline list', () => {
    const text = readFileSync('content/science/en.mdx', 'utf8');
    const baselines = text.split('<h2 id="baselines">')[1]?.split('<h2 id="recovery">')[0];
    expect(baselines?.trim()).toMatch(/^- .+\n\n\*\*Usual range\.\*\* [\s\S]+$/m);
  });
});
