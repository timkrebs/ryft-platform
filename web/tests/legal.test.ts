import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import matter from 'gray-matter';
import { describe, expect, it } from 'vitest';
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
  status: 'draft' | 'published';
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

  // English 2026-12-23 (the beta scope with the training import and drinks by NFC tag) is in force from
  // 23 December 2026 (D458: it takes the place of 2026-12-22, withdrawn before publication); German stays a draft.
  it('serves the published English 2026-12-23 policy and keeps the German one a draft', async () => {
    const published = { version: '2026-12-23', status: 'published', effective: '2026-12-23' };
    expect((await loadLegal('en', 'privacy')).data).toMatchObject(published);
    expect((await loadLegal('en', 'privacy', published.version)).data).toMatchObject(published);
    expect((await loadLegal('en', 'privacy', '2026-12-17')).data).toMatchObject({
      version: '2026-12-17',
      status: 'published',
      effective: '2026-12-16',
    });
    const draft = { status: 'draft', effective: null };
    expect((await loadLegal('de', 'privacy', published.version)).data).toMatchObject({
      version: published.version,
      ...draft,
    });
    // The German alias shows the newest German file; while that is a draft, Hosting answers it with a 301.
    expect((await loadLegal('de', 'privacy')).data).toMatchObject(draft);
  });

  describe('privacy 2026-12-23, the training import, drinks by NFC tag and the Garmin connection', () => {
    const text = 'privacy/2026-12-23.mdx';

    // D458: 2026-12-22 was withdrawn before it was published; no text of it remains.
    it.each(locales)('leaves no 2026-12-22 text in %s', (locale) => {
      expect(existsSync(join(LEGAL, locale, 'privacy/2026-12-22.mdx'))).toBe(false);
    });

    it.each(locales)('keeps the Garmin connection in the %s text', (locale) => {
      const { content } = read(locale, text);
      const direct = content.split('## 4. ')[1].split('## 4b.')[0];
      expect(direct).toMatch(/Garmin \(not yet available\)|Garmin \(noch nicht verfügbar\)/);
      expect(direct).toMatch(
        /train, test, evaluate, benchmark or improve|trainieren, zu testen, zu bewerten, zu vergleichen \(Benchmarking\) oder zu verbessern/,
      );
      expect(content).not.toContain('Suunto');
      expect(content.split('## 6.')[1].split('## 7.')[0]).toContain('**Garmin**');
    });

    // One change entry against 2026-12-17, approved by the owner on 22 December (D458; #430's table, row 3).
    it.each(locales)('keeps one change entry against 2026-12-17 in %s', (locale) => {
      const changed = locale === 'en' ? 'Changed in the version of' : 'Geändert in der Fassung vom';
      const notes = read(locale, text)
        .content.split('\n\n')
        .filter((p) => p.startsWith(`${changed} 2026-12-23`));
      expect(notes).toHaveLength(1);
      expect(notes[0]).toMatch(/training history|Trainingsverlauf/);
      expect(notes[0]).toMatch(/The direct connection to Garmin|Die direkte Verbindung zu Garmin/);
    });

    // The draft banner the owner approved on 22 December: the Garmin connection named, no date. English is
    // published here, so only the German text still carries it.
    it('names the Garmin connection in the de draft banner, without a date', () => {
      const note = read('de', text).data.draftNote as string;
      expect(note).toMatch(/direct connection to Garmin|direkte Verbindung zu Garmin/);
      expect(note).not.toMatch(/December|Dezember|2026/);
    });

    it.each(locales)('describes both features as current ones in %s', (locale) => {
      const body = read(locale, text).content.split(/^(?:Changed|Geändert) /m)[0];
      expect(body).toMatch(/\*\*(?:Training import|Trainingsimport)\.\*\*/);
      expect(body).toMatch(/\*\*(?:Drinks and NFC tags|Getränke und NFC-Tags)\.\*\*/);
      // The owner's answers of 2026-12-17: the source app stays unnamed, and the erasure covers imports.
      expect(body).not.toMatch(/Alpha Progression/);
      expect(body).toMatch(/imported training and the body weight|Trainingsdaten und das Körpergewicht/);
      expect(body).not.toMatch(/you imported training data earlier|früher Trainingsdaten importiert/);
      expect(body).not.toMatch(/meals or drinks in an earlier|Mahlzeiten oder Getränke eingetragen/);
    });

    it('names the same erasure scope in the German support page', () => {
      const scope =
        'deine Getränke und NFC-Tags, deine importierten Trainingsdaten und das Körpergewicht darin, dein Geschlecht und dein Gewicht (Art. 17 Abs. 1 lit. b DSGVO)';
      expect(read('de', text).content).toContain(scope);
      expect(read('de', 'support.mdx').content).toContain(scope);
    });

    // RYFT Lab is in the commercial register (owner, 2026-12-20: HRB 36005): section 1 names the company
    // without "i. G." and the change note says so. The note on 2026-12-17 keeps the name it recorded.
    it.each(locales)('names the registered company as the controller in %s', (locale) => {
      const en = locale === 'en';
      const { content } = read(locale, text);
      const controller = content.split('\n## 1. ')[1].split('\n## ')[0];
      expect(controller).toContain('RYFT Lab UG (haftungsbeschränkt), Feldwieser Straße 52');
      expect(controller).not.toContain('i. G.');
      const changed = en ? 'Changed in the version of' : 'Geändert in der Fassung vom';
      const note = (version: string) =>
        content.split('\n\n').find((p) => p.startsWith(`${changed} ${version}`));
      expect(note('2026-12-23')).toContain(
        en
          ? "Section 1 now gives the company's name after its registration: RYFT Lab UG (haftungsbeschränkt)."
          : 'Abschnitt 1 nennt jetzt den Namen der Gesellschaft nach ihrer Eintragung: RYFT Lab UG (haftungsbeschränkt).',
      );
      expect(note('2026-12-17')).toContain('RYFT Lab UG (haftungsbeschränkt) i. G.');
    });

    // A text with an open question must not go live.
    it.each(locales)('has no open question to the owner in %s', (locale) => {
      expect(read(locale, text).content.match(/\[OWNER: [^\]]*\]/g) ?? []).toEqual([]);
    });

    // The owner's answer of 2026-12-17: the app's export carries the drinks and the tags.
    it('says in both languages that drinks and NFC tags are in the export file', () => {
      expect(read('en', text).content).toContain(
        'Your drinks and the settings of your NFC tags (a sticker or, later, a bottle with a tag) are in the JSON file too.',
      );
      expect(read('de', text).content).toContain(
        'Deine Getränke und die Einstellungen deiner NFC-Tags (ein Sticker oder später eine Flasche mit NFC-Tag) sind ebenfalls in der JSON-Datei.',
      );
    });
  });

  it.each(locales)('keeps the core beta scope in the %s text of 2026-12-17', (locale) => {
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

  it.each(locales)('describes earlier imports, sync and deletion in the %s text of 2026-12-17', (locale) => {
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
    // withdrawal deletes at once, and the erasure after it (privacy-copy.test.ts pins its sentences).
    it('de/support agrees with privacy §8 on deletion and withdrawal', () => {
      const support = mdxText(read('de', 'support.mdx').content);
      const privacy = files('de')
        .filter((f) => f.startsWith('privacy/'))
        .sort()
        .at(-1);
      expect(privacy).toBeDefined();
      const section8 = mdxText(read('de', privacy!).content.split('## 8.')[1].split('## 9.')[0]);
      expect(support).not.toContain('entfernt sofort alles');
      expect(support).not.toMatch(/die Daten bleiben, bis du das Konto löschst/);
      expect(support).toContain('RYFT-Age-Wochenwerte');
      for (const phrase of [
        'Wochenwerte',
        'Herzfrequenzzonen-Minuten',
        'werden sofort gelöscht',
        'ohne dass du darum bitten musst',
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
          expect(['draft', 'published']).toContain(front.status);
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

describe.each(locales)('%s imprint and privacy disclosures', (locale) => {
  const en = locale === 'en';
  // The company is in the commercial register since December 2026 (HRB 36005): the imprint, privacy 2026-12-17
  // and privacy 2026-12-23 name it without "i. G."; the copy of the 2026-12-17 change note in 2026-12-23 keeps
  // the name it was written with.
  const company = 'RYFT Lab UG (haftungsbeschränkt)';
  const register = en
    ? 'Register court: Amtsgericht Traunstein, register number: HRB 36005'
    : 'Registergericht: Amtsgericht Traunstein, Registernummer: HRB 36005';
  const { content: draft } = read(locale, 'privacy/2026-12-23.mdx');
  const { content: previous, orig: previousFile } = read(locale, 'privacy/2026-12-17.mdx');
  const section = (body: string, number: number) => body.split(`\n## ${number}. `)[1].split('\n## ')[0];

  it('identifies the registered provider and credits the photographs in the December 20 imprint', () => {
    const { content, data } = read(locale, 'impressum.mdx');
    expect(data.version).toBe('2026-12-20');
    const provider = content.split(`\n## ${en ? 'Provider' : 'Anbieter'}\n`)[1].split('\n## ')[0];
    expect(provider).toContain(`${company}<br />`);
    expect(provider).not.toContain('i. G.');
    // The register line follows the representative, in the provider section.
    expect(provider.indexOf(register)).toBeGreaterThan(
      provider.indexOf(en ? 'Represented by' : 'Vertreten durch'),
    );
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
    expect(content.match(/TODO\(user\)/g) ?? []).toHaveLength(en ? 0 : 1);
    if (!en) expect(content).toContain('<Todo>TODO(user): Welche Sprachfassung verbindlich ist');
    expect(content).not.toContain(en ? 'on request' : 'auf Anfrage');
  });

  it('names the controller and discloses the absence of a data protection officer', () => {
    const controller = section(draft, 1);
    expect(controller).toContain(`${company}, `);
    expect(controller).not.toContain('i. G.');
    expect(section(previous, 1)).toContain(`${company}, `);
    expect(previousFile.toString()).not.toContain('i. G');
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
    const note = (body: string) =>
      section(body, 13)
        .split('\n\n')
        .find((p) => p.startsWith(prefix));
    expect(note(previous)).toContain(`${company}. `);
    expect(note(draft)).toContain(`${company} i. G. `);
    for (const text of [previous, draft]) {
      expect(note(text)).toContain('Art. 19');
      expect(note(text)).toContain('Art. 21');
    }
  });
});
