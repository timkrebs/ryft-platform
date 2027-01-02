import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { basename, join, resolve } from 'node:path';
import matter from 'gray-matter';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { frontOf } from '../scripts/lib/german-paths.mjs';
import { SINGLE, isVersioned, loadLegal, versionParams, versionsOf } from '../src/lib/legal';

// Legal content is ported from the platform's drafts, not written here. While a file
// still names its source (`portedFrom`), its text must equal the draft's, word for word;
// the user removes `portedFrom` when editing a text for publication.
const LEGAL = 'content/legal';
// portedFrom paths are relative to the repository root (web/..); RYFT_ROOT overrides it.
const RYFT = resolve(process.env.RYFT_ROOT ?? '..');
const locales = ['en', 'de'] as const;

type Front = {
  title: string;
  version: string;
  effective: string | null;
  status: 'draft' | 'published' | 'review';
  versionNote?: string;
  draftNote?: string;
  portedFrom?: string;
};

function files(locale: string): string[] {
  const dir = join(LEGAL, locale);
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory()
      ? readdirSync(join(dir, e.name))
          .filter((f) => !f.startsWith('.'))
          .map((f) => `${e.name}/${f}`)
      : e.name.endsWith('.mdx') && !e.name.startsWith('.')
        ? [e.name]
        : [],
  );
}

const read = (locale: string, rel: string) => matter(readFileSync(join(LEGAL, locale, rel), 'utf8'));

/** The readable text of a ported MDX body. */
function mdxText(body: string): string {
  return squash(
    body
      .replace(/<\/?Todo>/g, '')
      .replace(/<br \/>/g, ' ')
      .replace(/\*\*/g, '')
      .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
      .replace(/^#{1,6} /gm, '')
      .replace(/^- /gm, '')
      .replace(/\\([{}])/g, '$1'),
  );
}

/** The readable text of a platform draft: <main> without header, banner, meta, title, footer. */
function htmlText(html: string): string {
  const main = html.slice(html.indexOf('<main>'), html.indexOf('</main>'));
  return squash(
    main
      .replace(/<header>[\s\S]*?<\/header>/, '')
      .replace(/<footer>[\s\S]*?<\/footer>/, '')
      .replace(/<p class="(draft|meta)">[\s\S]*?<\/p>/g, '')
      .replace(/<h1>[\s\S]*?<\/h1>/, '')
      .replace(/<[^>]+>/g, ' ')
      .replace(/&amp;/g, '&')
      .replace(/&lt;/g, '<')
      .replace(/&gt;/g, '>'),
  );
}

const squash = (s: string) =>
  s
    .replace(/\s+/g, ' ')
    .replace(/ ([.,;:)])/g, '$1')
    .replace(/\( /g, '(')
    .trim();

describe('legal content', () => {
  it('exists for every document', () => {
    expect(files('en').sort()).toEqual(
      expect.arrayContaining([
        'impressum.mdx',
        'support.mdx',
        'website-privacy.mdx',
        expect.stringMatching(/^privacy\//),
        expect.stringMatching(/^terms\//),
      ]),
    );
  });

  it('keeps the website notice separate from the app privacy versions', async () => {
    const doc = 'website-privacy';
    expect(SINGLE).toContain(doc);
    expect(isVersioned(doc)).toBe(false);
    expect(await versionsOf('en', 'privacy')).not.toContain(doc);
    expect((await loadLegal('en', doc)).data).toMatchObject({
      title: 'Website privacy notice',
      status: 'published',
      version: '2026-12-23',
      effective: '2026-12-23',
    });
    const { status, version } = frontOf(join(LEGAL, 'de', `${doc}.mdx`));
    expect(await versionParams(doc, 'de')).toEqual([{ version }]);
    const { data } = await loadLegal('de', doc);
    expect(data).toMatchObject({
      status,
      version,
      effective: status === 'published' ? version : null,
    });
    if (status === 'draft') expect(data.draftNote).toContain('/website-privacy');
  });

  // D440: English 2026-12-17 (the beta-scope text) is in force from 16 December 2026 (the owner moved the
  // effective day forward; the version ID stays). The approved translation covers that same policy.
  it('serves the same published 2026-12-17 policy in English and German', async () => {
    const published = { version: '2026-12-17', status: 'published', effective: '2026-12-16' };
    expect((await loadLegal('en', 'privacy')).data).toMatchObject(published);
    expect((await loadLegal('en', 'privacy', published.version)).data).toMatchObject(published);
    expect((await loadLegal('en', 'privacy', '2026-12-08')).data).toMatchObject({
      version: '2026-12-08',
      status: 'published',
    });
    expect((await loadLegal('de', 'privacy', published.version)).data).toMatchObject(published);
    expect((await loadLegal('de', 'privacy')).data).toMatchObject(published);
  });

  it.each(['support', 'impressum', 'terms'] as const)(
    'publishes the approved German %s translation',
    async (doc) => {
      const { data } = await loadLegal('en', doc);
      expect((await loadLegal('de', doc)).data).toMatchObject({
        version: data.version,
        effective: data.effective,
        status: 'published',
      });
    },
  );

  it.each(locales)('prepares %s re-consent without serving the review text', async (locale) => {
    const id = '2027-01-02';
    const { data, content } = read(locale, `privacy/${id}.mdx`);
    expect(data).toMatchObject({ version: id, status: 'review', effective: null });
    expect(content).toContain('www.ryftlab.de');
    expect(content).toContain(locale === 'de' ? 'ohne dass du darum bitten musst' : 'without a request');
    expect(content).toContain(
      locale === 'de'
        ? 'App- und Gesundheitsdaten nicht für Direktwerbung'
        : 'app or health data for direct marketing',
    );
    expect(await versionsOf(locale, 'privacy')).not.toContain(id);
    await expect(loadLegal(locale, 'privacy', id)).rejects.toThrow(/review/);
  });

  // D478: the 2026-12-31 texts are held for counsel and the owner: no version, no params, no page.
  it.each(locales)('holds the %s 2026-12-31 privacy text in review out of the build', async (locale) => {
    const held = '2026-12-31';
    expect(frontOf(join(LEGAL, locale, 'privacy', `${held}.mdx`)).status).toBe('review');
    expect(await versionsOf(locale, 'privacy')).not.toContain(held);
    expect(await versionParams('privacy', locale)).not.toContainEqual({ version: held });
    await expect(loadLegal(locale, 'privacy', held)).rejects.toThrow(/review/);
    expect((await loadLegal(locale, 'privacy')).data.version).not.toBe(held);
  });

  it.each(locales)('keeps the core beta scope in the %s draft', (locale) => {
    const { content } = read(locale, 'privacy/2026-12-17.mdx');
    expect(content).toMatch(/morning check-in|Morgen-Check-in/i);
    expect(content).toMatch(/athlete status|Athletenstatus/i);
    expect(content).toMatch(/400 days back|400 Tage rückwirkend/);
    // The change notes record what earlier versions changed, verbatim; only the text before them is checked.
    const body = content.split(/^(?:Changed|Geändert) /m)[0];
    expect(body).not.toMatch(
      /Anthropic|Garmin|Suunto|GPS|Sticker|Nutrition-to-Recovery|food diary|Ernährungstagebuch/i,
    );
  });

  it.each(locales)('describes earlier imports, sync analytics and deletion in the %s draft', (locale) => {
    const { content } = read(locale, 'privacy/2026-12-17.mdx');
    expect(content).not.toMatch(/you can import training history|Trainingsverlauf und Pläne kannst du/i);
    expect(content).not.toMatch(/an import that has not been sent|ein Import, der noch nicht gesendet/i);
    const analytics = content.split('## 7.')[1].split('## 7a.')[0];
    expect(analytics).toMatch(
      /services you connected directly \(none, one, or two or more|Dienste du direkt verbunden hast \(keinen, einen oder zwei oder mehr/,
    );
    const retention = content.split('## 8.')[1].split('## 9.')[0];
    expect(retention).toMatch(/provider account ID|Kontokennung beim Anbieter/);
    expect(retention).toMatch(/encrypted tokens in a queue|verschlüsselten Token in einer Warteschlange/);
    expect(retention).toMatch(/retried for up to 30 days|bis zu 30 Tage lang erneut/);
  });

  // A German page is the same version as its English page in a second language (web D27):
  // no new policy version and no new consent, and it never outlives the English version.
  describe('German translations', () => {
    for (const rel of files('de')) {
      it(`de/${rel} has an English page of the same version`, () => {
        expect(existsSync(join(LEGAL, 'en', rel)), `en/${rel}`).toBe(true);
        expect((read('de', rel).data as Front).version).toBe((read('en', rel).data as Front).version);
      });
    }

    it('translates the newest English terms', () => {
      const newest = files('en')
        .filter((f) => f.startsWith('terms/'))
        .sort()
        .at(-1);
      expect(files('de').filter((f) => f.startsWith('terms/'))).toEqual([newest]);
    });

    // Terms: only the newest English version. Privacy: the version in force (the newest published
    // English page) and any newer English draft (web D29). A translation of an older privacy version
    // stays only as the unpublished draft it was (D440: existing version pages remain).
    it('translate privacy at the version in force or a newer draft; an older one stays an unpublished draft', () => {
      const published = (f: string) =>
        matter(readFileSync(join(LEGAL, 'en', f), 'utf8')).data.status === 'published';
      for (const doc of ['privacy', 'terms']) {
        const versions = files('en').filter((f) => f.startsWith(`${doc}/`));
        versions.sort();
        const current = doc === 'privacy' ? versions.filter(published).at(-1) : versions.at(-1);
        for (const f of files('de').filter((g) => g.startsWith(`${doc}/`))) {
          expect(versions, `de/${f} has no English page`).toContain(f);
          if (f < `${current}`) {
            expect(doc, `de/${f} is older than ${current}`).toBe('privacy');
            expect(read('de', f).data, `de/${f} is older than ${current}`).toMatchObject({
              status: 'draft',
              effective: null,
            });
          }
          if (f > `${current}`) expect(published(f), `de/${f} is newer: English must be a draft`).toBe(false);
        }
      }
    });

    // #312 r1: support's deletion and withdrawal paragraphs say what privacy §8 says (the German
    // privacy text is the reviewed port of the English one): the exceptions after deletion, what
    // withdrawal deletes at once, and erasure on request.
    it('de/support agrees with privacy §8 on deletion and withdrawal', () => {
      const support = mdxText(read('de', 'support.mdx').content);
      const privacy = files('de').find((f) => f.startsWith('privacy/'));
      expect(privacy).toBeDefined();
      const section8 = mdxText(read('de', privacy!).content.split('## 8.')[1].split('## 9.')[0]);
      expect(support).not.toContain('entfernt sofort alles');
      expect(support).not.toMatch(/die Daten bleiben, bis du das Konto löschst/);
      for (const phrase of [
        'RYFT-Age-Wochenwerte',
        'Herzfrequenzzonen-Minuten',
        'werden sofort gelöscht',
        'ohne dein Konto zu löschen',
        'innerhalb eines Monats',
        'Art. 17 Abs. 1 lit. b DSGVO',
        'höchstens 30 Tage',
        'zufällige Kontokennung',
        '7 Tage',
        '14 Tage',
        '12 Monate',
      ]) {
        expect(support, `support: ${phrase}`).toContain(phrase);
        expect(section8, `privacy §8: ${phrase}`).toContain(phrase);
      }
    });

    it('stay drafts with no effective date until the owner publishes them', () => {
      for (const rel of files('de')) {
        const front = read('de', rel).data as Front;
        if (front.status === 'draft') expect(front.effective, `de/${rel}`).toBeNull();
      }
    });
  });

  for (const locale of locales) {
    for (const rel of files(locale)) {
      describe(`${locale}/${rel}`, () => {
        const { data, content } = read(locale, rel);
        const front = data as Front;

        it('has valid front matter', () => {
          expect(typeof front.title).toBe('string');
          expect(front.version).toMatch(/^\d{4}-\d{2}-\d{2}$/);
          expect(['draft', 'published', 'review']).toContain(front.status);
          // review holds a versioned text out of the build; a single document has no such state.
          if (front.status === 'review') expect(rel).toContain('/');
          if (front.status === 'published') expect(front.effective).toMatch(/^\d{4}-\d{2}-\d{2}$/);
          // a draft may carry the planned date
          else if (front.effective !== null) expect(front.effective).toMatch(/^\d{4}-\d{2}-\d{2}$/);
          if (rel.includes('/')) expect(rel).toBe(`${rel.split('/')[0]}/${front.version}.mdx`);
        });

        it('keeps the draft banner text while a draft still has TODO(user)s', () => {
          const open = /TODO\(user\)/.test(content);
          if (front.status === 'draft' && open) expect(front.draftNote).toMatch(/TODO\(user\)/);
        });

        it('shows no internal note once published', () => {
          if (front.status !== 'published') return;
          expect(content).not.toMatch(/<Todo>|TODO\(user\)/);
          expect(front.draftNote).toBeUndefined();
        });

        const source = front.portedFrom ? join(RYFT, front.portedFrom) : null;
        it.skipIf(!source)('says exactly what the platform draft says', () => {
          expect(existsSync(source!), `${source} (portedFrom) does not exist`).toBe(true);
          const html = readFileSync(source!, 'utf8');
          expect(mdxText(content)).toBe(htmlText(html));
          const todos = (s: string) => (s.match(/TODO\(user\)/g) ?? []).length;
          expect(todos(content)).toBe(todos(html.replace(/<p class="draft">[\s\S]*?<\/p>/, '')));
        });
      });
    }
  }
});

// The loader on its own content tree (CONTENT_DIR is read from the cwd when the module loads).
describe('the legal loader on a fixture tree (D478)', () => {
  const write = (root: string, rel: string, status: string) => {
    const file = join(root, 'content/legal', rel);
    mkdirSync(join(file, '..'), { recursive: true });
    const version = basename(rel, '.mdx');
    const front = `title: "T"\nversion: '${version}'\neffective: null\nstatus: ${status}`;
    writeFileSync(file, `---\n${front}\n---\n\nText.\n`);
  };
  const loader = async (root: string) => {
    vi.resetModules();
    vi.spyOn(process, 'cwd').mockReturnValue(root);
    return import('../src/lib/legal');
  };
  afterEach(() => {
    vi.restoreAllMocks();
    vi.resetModules();
  });

  it('leaves a document in review out of the versions, the params and the alias', async () => {
    const root = mkdtempSync(join(tmpdir(), 'legal-review-'));
    write(root, 'en/terms/2026-01-01.mdx', 'published');
    write(root, 'en/terms/2026-02-01.mdx', 'draft');
    write(root, 'en/terms/2026-03-01.mdx', 'review');
    const legal = await loader(root);
    expect(await legal.versionsOf('en', 'terms')).toEqual(['2026-02-01', '2026-01-01']);
    const params = await legal.versionParams('terms');
    expect(params).toEqual([{ version: '2026-02-01' }, { version: '2026-01-01' }]);
    expect((await legal.loadLegal('en', 'terms')).data.version).toBe('2026-02-01');
    await expect(legal.loadLegal('en', 'terms', '2026-03-01')).rejects.toThrow(/review/);
  });

  it.each(['', 'reviewed', 'Review', 'public'])('refuses the status %j', async (status) => {
    const root = mkdtempSync(join(tmpdir(), 'legal-status-'));
    write(root, 'en/terms/2026-01-01.mdx', 'published');
    write(root, 'en/terms/2026-02-01.mdx', status);
    const legal = await loader(root);
    await expect(legal.versionsOf('en', 'terms')).rejects.toThrow(/status/);
    await expect(legal.versionParams('terms')).rejects.toThrow(/status/);
  });

  it('refuses review on a single document', async () => {
    const root = mkdtempSync(join(tmpdir(), 'legal-single-'));
    write(root, 'en/impressum.mdx', 'review');
    const legal = await loader(root);
    await expect(legal.loadLegal('en', 'impressum')).rejects.toThrow(/versioned texts only/);
  });
});

describe.each(locales)('%s imprint and privacy disclosures', (locale) => {
  const en = locale === 'en';
  // The imprint and the December 17 privacy policy use the registered company name.
  const company = 'RYFT Lab UG (haftungsbeschränkt)';
  const register = en
    ? 'Registered with Amtsgericht Traunstein under HRB 36005'
    : 'Eingetragen beim Amtsgericht Traunstein unter HRB 36005';
  const { content: draft, orig } = read(locale, 'privacy/2026-12-17.mdx');
  const section = (body: string, number: number) => body.split(`\n## ${number}. `)[1].split('\n## ')[0];

  it('identifies the registered provider and credits the photographs in the December 20 imprint', () => {
    const { content, data } = read(locale, 'impressum.mdx');
    expect(data.version).toBe('2026-12-20');
    const provider = content.split(`\n## ${en ? 'Provider' : 'Anbieter'}\n`)[1].split('\n## ')[0];
    expect(provider).toContain(`${company}<br />`);
    expect(provider).not.toContain('i. G.');
    // The register line follows the representative, in the provider section.
    const representative = en ? 'Managing director and legal representative' : 'Vertreten durch';
    expect(provider).toContain(representative);
    expect(provider.indexOf(register)).toBeGreaterThan(provider.indexOf(representative));
    expect(content.match(/HRB 36005/g)).toHaveLength(1);
    for (const detail of [
      company,
      register,
      'Feldwieser Straße 52',
      '83236 Übersee',
      'Tim Krebs',
      '+49 151 45053771',
      en
        ? 'We use photographs from Pexels, among other sources.'
        : 'Wir verwenden unter anderem Fotos von Pexels.',
    ]) {
      expect(content).toContain(detail);
    }
    expect(content).not.toContain('TODO(user)');
    expect(content).toContain(en ? 'economic identification number' : 'Wirtschafts-Identifikationsnummer');
    expect(content).toContain(en ? 'chosen not to participate' : 'weder verpflichtet noch bereit');
    expect(content).not.toContain(en ? 'on request' : 'auf Anfrage');
  });

  it('names the controller and discloses the absence of a data protection officer', () => {
    const controller = section(draft, 1);
    expect(controller).toContain(`${company}, `);
    expect(orig.toString()).not.toContain('i. G');
    expect(controller).toContain(
      en ? 'Data protection officer: none is designated.' : 'Ein Datenschutzbeauftragter ist nicht benannt.',
    );
  });

  // The owner's wording of 2026-12-16 (option 1): §2 names the beta without a date.
  it('describes the TestFlight beta in section 2 without a launch date', () => {
    const intro = section(draft, 2);
    expect(intro).toContain(
      en
        ? 'RYFT is available as a beta through TestFlight: first to a small group of testers, then as a public beta.'
        : 'RYFT ist als Beta über TestFlight verfügbar: zuerst für eine kleine Gruppe von Testerinnen und Testern, danach als öffentliche Beta.',
    );
    expect(intro).not.toMatch(en ? /January 2027|planned for/ : /Januar 2027|geplant/);
  });

  it('keeps the December 8 controller reference pointing to the imprint', () => {
    const { content } = read(locale, 'privacy/2026-12-08.mdx');
    expect(section(content, 1)).toContain('impressum');
    expect(content).not.toContain('RYFT Lab UG');
  });

  const bullets = section(draft, 6)
    .split('\n')
    .filter((line) => line.startsWith('- '));
  const signIn = en ? 'Google, for Sign in with Google:' : 'Google für „Mit Google anmelden“:';
  it.each(['Google Cloud', 'Firebase Hosting', signIn, 'Microsoft', 'Apple:'])(
    'describes the US transfer and adequacy decision for %s',
    (provider) => {
      const bullet = bullets.find((line) => line.includes(`**${provider}**`));
      expect(bullet).toContain('USA');
      expect(bullet).toContain('Data Privacy Framework');
      expect(bullet).toContain('Art. 45');
      if (provider === 'Firebase Hosting' || provider === 'Microsoft') {
        expect(bullet).toContain(en ? "on RYFT's behalf" : 'in RYFTs Auftrag');
      }
      if (provider === signIn || provider === 'Apple:') {
        const recipient = provider === signIn ? 'Google' : 'Apple';
        expect(bullet).toContain(en ? `transfer to ${recipient}` : `Übermittlung an ${recipient}`);
        const positiveClaim = en
          ? /(?<!not )(?<!not processing )on RYFT's behalf/i
          : /(?<!nicht )(?<!keine Verarbeitung )im Auftrag von RYFT|in RYFTs Auftrag/i;
        expect(bullet).not.toMatch(positiveClaim);
      }
    },
  );

  it('highlights the right to object and identifies the supervisory authority', () => {
    const rights = section(draft, 9);
    const objection = rights.split('\n\n').find((p) => p.startsWith('**') && p.includes('Art. 21'));
    expect(objection).toMatch(/\*\*$/);
    expect(objection).toContain('Art. 6');
    expect(objection).toContain(en ? 'direct marketing' : 'Direktwerbung');
    for (const phrase of [
      'BayLDA',
      'Promenade 18, 91522 Ansbach',
      'Art. 19',
      en ? 'where you live or work' : 'in dem du lebst oder arbeitest',
    ]) {
      expect(rights).toContain(phrase);
    }
  });

  it('records the controller and both rights in the December 17 change note', () => {
    const prefix = en ? 'Changed in the version of 2026-12-17' : 'Geändert in der Fassung vom 2026-12-17';
    const note = section(draft, 13)
      .split('\n\n')
      .find((p) => p.startsWith(prefix));
    expect(note).toContain(`${company}. `);
    expect(note).toContain('Art. 19');
    expect(note).toContain('Art. 21');
  });
});
