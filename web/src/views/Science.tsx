import { SCIENCE_GUIDE } from '@/lib/science-docs';
import { PageShell } from '@/components/chrome';
import { Mark } from '@/components/Mark';
import { Prose, mdxComponents } from '@/components/prose';
import { Container, Group, GroupLink, Label } from '@/components/ui';
import { loadMdx } from '@/lib/content';
import { format, intlLocale, messages } from '@/lib/i18n';
import { pageMetadata } from '@/lib/metadata';
import styles from './Science.module.css';

export type ScienceFrontMatter = { title: string; description: string; model: string; checked: string };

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

export async function scienceMetadata(locale: 'en') {
  const { data } = await loadMdx<ScienceFrontMatter>(`science/${locale}.mdx`);
  return pageMetadata({ locale, path: '/science', title: data.title, description: data.description });
}

export async function SciencePage({ locale }: { locale: 'en' }) {
  const t = messages(locale);
  const { data, Content } = await loadMdx<ScienceFrontMatter>(`science/${locale}.mdx`);
  const checked = new Intl.DateTimeFormat(intlLocale(locale), { dateStyle: 'long', timeZone: 'UTC' }).format(
    new Date(`${data.checked}T00:00:00Z`),
  );
  return (
    <PageShell locale={locale} path="/science">
      <Container className={styles.layout}>
        <header className={styles.header}>
          <Label>{t.science.label}</Label>
          <h1>{data.title}</h1>
          <p className={styles.meta}>
            <Mark size={16} />
            {format(t.science.model, { model: data.model, date: checked })}
          </p>
          {SCIENCE_GUIDE && (
            <a className={styles.guideLink} href={SCIENCE_GUIDE}>
              Explore the science documentation <span aria-hidden="true">↗</span>
            </a>
          )}
        </header>
        <nav aria-labelledby="toc-title" className={styles.toc}>
          <Label as="h2" id="toc-title" tone="tertiary">
            {t.science.onThisPage}
          </Label>
          <Group as="ol">
            {SECTIONS.map((id) => (
              <GroupLink key={id} href={`#${id}`}>
                {t.science.toc[id]}
              </GroupLink>
            ))}
          </Group>
        </nav>
        <article className={styles.article}>
          <Prose>
            <Content components={mdxComponents} />
          </Prose>
          <p className={styles.wellness}>{t.home.scores.disclaimer}</p>
        </article>
      </Container>
    </PageShell>
  );
}
