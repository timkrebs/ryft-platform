import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { evaluate } from '@mdx-js/mdx';
import matter from 'gray-matter';
import type { Blockquote, PhrasingContent, Root, RootContent } from 'mdast';
import { cache } from 'react';
import * as runtime from 'react/jsx-runtime';
import remarkGfm from 'remark-gfm';
import { CONTENT_DIR, type MdxDocument } from './content';
import { germanHref, type Locale } from './i18n';
import {
  currentVersionOf,
  isVersioned,
  SINGLE,
  VERSIONED,
  versionParams,
  type LegalDoc,
  type LegalFrontMatter,
} from './legal';

export type DocumentHeading = { id: string; text: string };

export const SUPPORT_STEPS_ID = 'support-steps';
export const SUPPORT_CONTACT_ID = 'support-contact';

function headingText(node: PhrasingContent): string {
  if (node.type === 'image' || node.type === 'imageReference') return node.alt ?? '';
  if (node.type === 'text' || node.type === 'inlineCode') return node.value;
  return 'children' in node ? node.children.map(headingText).join('') : '';
}

function remarkDocument(headings: DocumentHeading[], part: 'body' | 'intro' | 'topics') {
  return () => (root: Root) => {
    const used = new Set(['main', SUPPORT_STEPS_ID, SUPPORT_CONTACT_ID]);
    const intro: RootContent[] = [];
    const topics: Blockquote[] = [];

    for (const node of root.children) {
      if (node.type === 'heading' && node.depth === 2) {
        const text = node.children.map(headingText).join('');
        const slug =
          text
            .normalize('NFKD')
            .toLowerCase()
            .replace(/\p{M}/gu, '')
            .replace(/[^\p{L}\p{N}]+/gu, '-')
            .replace(/^-|-$/g, '') || 'section';
        let id = slug;
        for (let suffix = 2; used.has(id); suffix++) id = `${slug}-${suffix}`;
        used.add(id);
        headings.push({ id, text });
        node.data = { ...node.data, hProperties: { id } };
        if (part === 'topics') {
          // Use a flow container so MDX preserves the usual whitespace between Markdown blocks.
          topics.push({ type: 'blockquote', data: { hName: 'section' }, children: [] });
        }
      }
      if (part === 'body' || node.type === 'definition') continue;
      const topic = topics.at(-1);
      // The parser emits block nodes at the root, while the root type also allows phrasing nodes.
      if (topic) topic.children.push(node as Blockquote['children'][number]);
      else if (headings.length === 0) intro.push(node);
    }

    // Markdown definitions can be referenced from either half of the document.
    if (part !== 'body') {
      const definitions = root.children.filter((node) => node.type === 'definition');
      root.children = [...(part === 'intro' ? intro : topics), ...definitions];
    }
  };
}

export const loadDirectionDocument = cache(async (locale: Locale, doc: LegalDoc, version?: string) => {
  const relativePath = isVersioned(doc)
    ? `${doc}/${version ?? (await currentVersionOf(locale, doc))}.mdx`
    : `${doc}.mdx`;
  const raw = await readFile(join(CONTENT_DIR, 'legal', locale, relativePath), 'utf8');
  const { data, content } = matter(raw);
  const front = data as LegalFrontMatter;
  const headings: DocumentHeading[] = [];

  async function compile(part: 'body' | 'intro' | 'topics', collect: DocumentHeading[]) {
    const { default: Content } = await evaluate(content, {
      ...runtime,
      remarkPlugins: [remarkGfm, remarkDocument(collect, part)],
      development: false,
    });
    return Content as MdxDocument<LegalFrontMatter>['Content'];
  }

  const Content = await compile(doc === 'support' ? 'topics' : 'body', headings);
  const Intro = doc === 'support' ? await compile('intro', []) : undefined;
  return { data: front, Content, Intro, headings };
});

/** The static routes available to an in-text link, after the live German fallback. */
const previewPaths = cache(async () => {
  const paths = new Set<string>(['/licenses', ...[...VERSIONED, ...SINGLE].map((doc) => `/${doc}`)]);
  for (const locale of ['en', 'de'] as const) {
    for (const doc of locale === 'en' ? VERSIONED : [...VERSIONED, ...SINGLE]) {
      for (const { version } of await versionParams(doc, locale)) {
        paths.add(`${locale === 'de' ? '/de' : ''}/${doc}/${version}`);
      }
    }
  }
  return paths;
});

export async function documentLinker() {
  const paths = await previewPaths();
  return (href: string) => {
    const target = germanHref(href);
    const path = target.split(/[?#]/, 1)[0].replace(/\/$/, '');
    return paths.has(path) ? `/preview${target}` : target;
  };
}
