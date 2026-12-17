// MDX content (content/**/*.mdx), compiled at build time in server components.
import { brandText } from './brand';
import { readFile, readdir } from 'node:fs/promises';
import path from 'node:path';
import { evaluate } from '@mdx-js/mdx';
import matter from 'gray-matter';
import type { MDXComponents } from 'mdx/types';
import * as runtime from 'react/jsx-runtime';
import remarkGfm from 'remark-gfm';

export const CONTENT_DIR = path.join(process.cwd(), 'content');

export type MdxDocument<T> = {
  data: T;
  Content: (props: { components?: MDXComponents }) => React.ReactElement;
  Intro?: MdxDocument<T>['Content'];
};

type MdxOptions = {
  text?: (value: string) => string;
  splitBeforeH2?: boolean;
};

/** Reads `content/<rel>`, splits the front matter and compiles the body. */
export async function loadMdx<T>(rel: string, options: MdxOptions = {}): Promise<MdxDocument<T>> {
  const raw = await readFile(path.join(CONTENT_DIR, rel), 'utf8');
  const { data, content } = matter(raw);
  const text = options.text ?? (rel.startsWith('legal/') ? undefined : brandText);
  async function compile(part?: 'intro' | 'body') {
    const { default: Content } = await evaluate(content, {
      ...runtime,
      remarkPlugins: [remarkGfm, ...(text ? [mapText(text)] : []), ...(part ? [selectPart(part)] : [])],
      development: false,
    });
    return Content as MdxDocument<T>['Content'];
  }
  if (!options.splitBeforeH2) return { data: data as T, Content: await compile() };
  const [Intro, Content] = await Promise.all([compile('intro'), compile('body')]);
  return { data: data as T, Intro, Content };
}

/** File names (without .mdx) in a content folder, newest version first for dated names. */
export async function listMdx(dir: string): Promise<string[]> {
  const entries = await readdir(path.join(CONTENT_DIR, dir));
  return entries
    .filter((f) => f.endsWith('.mdx'))
    .map((f) => f.replace(/\.mdx$/, ''))
    .sort()
    .reverse();
}

type Node = { type: string; value?: string; name?: string; depth?: number; children?: Node[] };

/** Change prose only. Link destinations, JSX attributes and code have their own AST fields or node types. */
function mapText(transform: (value: string) => string) {
  function visit(node: Node) {
    if (node.name === 'code' || node.name === 'pre') return;
    if (node.type === 'text' && node.value) node.value = transform(node.value);
    node.children?.forEach(visit);
  }
  return () => visit;
}

function selectPart(part: 'intro' | 'body') {
  return () => (root: { children: Node[] }) => {
    const index = root.children.findIndex(
      (node) =>
        (node.type === 'heading' && node.depth === 2) ||
        (node.type === 'mdxJsxFlowElement' && node.name === 'h2'),
    );
    const split = Math.max(0, index);
    root.children = part === 'intro' ? root.children.slice(0, split) : root.children.slice(split);
  };
}
