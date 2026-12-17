import type { MDXComponents } from 'mdx/types';
import type { Metadata } from 'next';
import { cache, Children, isValidElement, type ReactNode } from 'react';
import { Formula } from '@/components/prose';
import { loadMdx } from '@/lib/content';
import { format, intlLocale, messages } from '@/lib/i18n';
import { pageMetadata } from '@/lib/metadata';
import { SCIENCE_GUIDE } from '@/lib/science-docs';
import { SITE_NAME } from '@/lib/site';
import type { ScienceFrontMatter } from '@/views/Science';
import { brand } from './copy';
import { Card, OnThisPage, PageHeader } from './Parts';
import { DirectionFooter, DirectionNav } from './Shell';

const SECTIONS = [
  'sources',
  'baselines',
  'recovery',
  'readiness',
  'strain',
  'sleep',
  'journal',
  'versions',
  'limitations',
] as const;

// The model is unchanged. Direction no longer leads Today with Readiness.
export function directionScienceText(text: string) {
  return brand(text).replace(
    'The number at the top of Today. It blends Recovery',
    'Readiness blends Recovery',
  );
}

const loadScience = cache(() =>
  loadMdx<ScienceFrontMatter>('science/en.mdx', { text: directionScienceText, splitBeforeH2: true }),
);

export async function directionScienceMetadata(): Promise<Metadata> {
  const { data } = await loadScience();
  return {
    ...pageMetadata({ locale: 'en', path: '/preview/science', noindex: true }),
    title: { absolute: brand(data.title) },
    applicationName: brand(SITE_NAME),
    description: brand(data.description),
    alternates: undefined,
    openGraph: undefined,
    twitter: undefined,
  };
}

// The GFM table has a thead and a tbody. Ignore the newline nodes between elements.
function contents(children: ReactNode) {
  return Children.toArray(children)
    .filter(isValidElement<{ children?: ReactNode }>)
    .map((element) => element.props.children);
}

function ScienceTable({ children }: { children?: ReactNode }) {
  const [thead, tbody] = contents(children);
  const [header] = contents(thead);
  const columns = contents(header);
  const rows = contents(tbody).map(contents);
  const weights = columns.join('|') === 'Input|Weight|Direction';
  const max = weights ? Math.max(...rows.map((row) => Number(row[1]))) : 0;

  return (
    <Card size="md" className={`ds-rise ds-table-card${weights ? ' ds-weights' : ''}`}>
      {/* Keep explicit table roles when CSS stacks the cells on small screens. */}
      <table className="dx-table" role="table">
        <thead role="rowgroup">
          <tr role="row">
            {columns.map((column, index) => (
              <th key={index} scope="col" role="columnheader">
                {column}
              </th>
            ))}
          </tr>
        </thead>
        <tbody role="rowgroup">
          {rows.map(([name, ...values], index) => (
            <tr key={index} role="row">
              <th scope="row" role="rowheader">
                {name}
              </th>
              {values.map((value, i) => (
                <td key={i} role="cell">
                  <span className="ds-cell-label" aria-hidden="true">
                    {columns[i + 1]}
                  </span>
                  {weights && i === 0 ? (
                    <span className="ds-weight">
                      <span className="ds-weight-track" aria-hidden="true">
                        {/* The native value sizes the fill under the marketing CSP. Its wrapper does the scaling. */}
                        <span className="ds-weight-fill">
                          <progress value={Number(value)} max={max} />
                        </span>
                      </span>
                      <span className="ds-weight-value">{value}</span>
                    </span>
                  ) : (
                    value
                  )}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  );
}

const components: MDXComponents = {
  table: ScienceTable,
  Formula: ({ tex }: { tex: string }) => (
    <Card size="md" className="ds-rise ds-formula-card">
      <Formula tex={tex} className="ds-formula-scroll" />
    </Card>
  ),
};

export async function DirectionScience() {
  const t = messages('en');
  const { data, Intro, Content } = await loadScience();
  const checked = new Intl.DateTimeFormat(intlLocale('en'), { dateStyle: 'long', timeZone: 'UTC' }).format(
    new Date(`${data.checked}T00:00:00Z`),
  );
  return (
    <div className="ds-page">
      <DirectionNav home="/preview" />
      <main className="dx-container" id="main" tabIndex={-1}>
        <header className="ds-hero">
          <PageHeader pill={brand(t.science.label)} title={brand(data.title)}>
            <p className="ds-meta">{brand(format(t.science.model, { model: data.model, date: checked }))}</p>
            {Intro && (
              <div className="ds-intro">
                <Intro components={components} />
              </div>
            )}
            {SCIENCE_GUIDE && (
              <a href={SCIENCE_GUIDE}>
                Explore the science documentation <span aria-hidden="true">↗</span>
              </a>
            )}
          </PageHeader>
        </header>
        <div className="dx-doc ds-doc">
          <div className="ds-toc">
            <OnThisPage
              label={brand(t.science.onThisPage)}
              items={SECTIONS.map((id, index) => ({
                href: `#${id}`,
                label: brand(t.science.toc[id]),
                current: index === 0,
              }))}
            />
          </div>
          <article className="ds-article">
            <Content components={components} />
            <p className="ds-wellness">{brand(t.home.scores.disclaimer)}</p>
          </article>
        </div>
      </main>
      <DirectionFooter />
    </div>
  );
}
