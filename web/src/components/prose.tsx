// Components for MDX documents (science, legal): typography for long text, formulas as
// MathML rendered at build time (no math JavaScript, readable by screen readers), and
// the TODO(user) marker of the legal drafts.
import type { MDXComponents } from 'mdx/types';
import type { ReactNode } from 'react';
import { renderFormula } from '@/lib/mathml.mjs';
import { germanHref } from '@/lib/i18n';
import { Todo } from './ui';
import styles from './prose.module.css';

/**
 * A display formula. MathML is native in current browsers and read by screen readers.
 * `tex` is a string literal in a content file, rendered at build time (see renderFormula).
 */
export function Formula({ tex, className = styles.formula }: { tex: string; className?: string }) {
  const mathml = renderFormula(tex);
  // Wide formulas scroll sideways inside their box, which must then be reachable by keyboard.
  return <div className={className} tabIndex={0} dangerouslySetInnerHTML={{ __html: mathml }} />;
}

/** The long-text frame: measure, rhythm, tables and links in the app's tokens. */
export function Prose({ children }: { children: ReactNode }) {
  return <div className={styles.prose}>{children}</div>;
}

export const mdxComponents: MDXComponents = {
  Formula,
  Todo,
  // German content links to /de/<page>; a page that is still a draft is not linked (web D27, #312 r1).
  a: ({ href, ...props }) => <a href={href && germanHref(href)} {...props} />,
  table: (props) => (
    <div className={styles.tableWrap}>
      <table {...props} />
    </div>
  ),
};
