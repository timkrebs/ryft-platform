import { createHash } from 'node:crypto';
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { renderFormula } from '../src/lib/mathml.mjs';

// renderFormula's output goes into the page unescaped (dangerouslySetInnerHTML). Its input is
// the TeX of the science content, written in the repository and rendered at build time. These
// tests pin both halves: whatever TeX it gets yields MathML only, and only the content files
// feed it.

const literal = /<Formula\s+tex=\{String\.raw`([^`]*)`\}\s*\/>/g;
const sciences = readdirSync('content/science').filter((file) => file.endsWith('.mdx'));
const formulas = sciences.flatMap((file) =>
  [...readFileSync(join('content/science', file), 'utf8').matchAll(literal)].map(([, tex]) => tex),
);

function tryRender(tex: string): string | null {
  try {
    return renderFormula(tex);
  } catch {
    return null;
  }
}

// Every element is MathML, and no attribute can run code or load anything. The TeX source is
// echoed as text in the annotation, where it is escaped: the checks read tags, not text.
function expectInertMathML(html: string) {
  expect(html).not.toMatch(/<script/i);
  for (const [tag, name, attrs] of html.matchAll(/<\/?([\w:-]+)([^>]*)>/g)) {
    expect(name, tag).toMatch(/^(?:m[a-z]+|semantics|annotation(?:-xml)?)$/);
    expect(attrs, tag).not.toMatch(/javascript:/i);
    expect(attrs, tag).not.toMatch(/(?:^|\s)(?:on[\w-]*|href|xlink:href|src|style)\s*=/i);
  }
}

describe('renderFormula with hostile TeX', () => {
  const hostile = [
    String.raw`\href{javascript:alert(1)}{x}`,
    String.raw`\url{javascript:alert(1)}`,
    String.raw`\htmlClass{x}{y}`,
    String.raw`\htmlData{onclick=alert(1)}{y}`,
    String.raw`\class{x" onmouseover="alert(1)}{y}`,
    String.raw`\id{x}{y}`,
    String.raw`\data{onclick=alert(1)}{y}`,
    String.raw`\style{background:url(javascript:alert(1))}{y}`,
    String.raw`\includegraphics{javascript:alert(1)}`,
    String.raw`\text{<script>alert(1)</script>}`,
    String.raw`\text{<img src=x onerror=alert(1)>}`,
    String.raw`\text{" onerror="alert(1)}`,
    String.raw`\mathrm{</math><script>alert(1)</script>}`,
  ];

  it.each(hostile)('throws or renders inert MathML for %s', (tex) => {
    const html = tryRender(tex);
    if (html !== null) expectInertMathML(html);
  });

  it.each([
    String.raw`\class{x}{y}`,
    String.raw`\id{x}{y}`,
    String.raw`\data{k=v}{y}`,
    String.raw`\style{color:red}{y}`,
  ])('refuses the HTML extension %s', (tex) => {
    expect(() => renderFormula(tex)).toThrow();
  });

  it('refuses anything but a string', () => {
    for (const value of [undefined, null, 1, ['x'], { toString: () => 'x' }])
      expect(() => renderFormula(value as unknown as string)).toThrow(TypeError);
  });
});

describe('the science formulas', () => {
  // The digest of the eleven formulas as rendered before the options were pinned. The MathML
  // itself carries invisible characters (function application, no-break space) that the
  // repository's file checks refuse, so the test keeps its hash instead of a snapshot.
  it('render the eleven formulas of the content files unchanged', () => {
    expect(formulas).toHaveLength(11);
    const html = formulas.map((tex) => renderFormula(tex));
    for (const formula of html) expectInertMathML(formula);
    expect(
      createHash('sha256')
        .update(html.join('\n') + '\n')
        .digest('hex'),
    ).toBe('749429dc9660def309ec69a2e9137dce12927720196d8804056f786603740763');
  });

  it('come from string literals in the content files only', () => {
    for (const file of sciences) {
      const mdx = readFileSync(join('content/science', file), 'utf8');
      expect(mdx.match(/<Formula\b/g)?.length ?? 0, file).toBe([...mdx.matchAll(literal)].length);
    }
  });

  it('has no callers beyond the two content renderers', () => {
    const callers = (dir: string): string[] =>
      readdirSync(dir, { withFileTypes: true, recursive: true })
        .filter((entry) => entry.isFile() && /\.(?:[cm]?[jt]sx?|mdx)$/.test(entry.name))
        .map((entry) => join(entry.parentPath, entry.name))
        .filter((file) => /renderFormula|mathml\.mjs/.test(readFileSync(file, 'utf8')));
    expect([...callers('src'), ...callers('scripts')].sort()).toEqual([
      'scripts/science-docs.mjs',
      'src/components/prose.tsx',
      'src/lib/mathml.mjs',
    ]);
  });
});
