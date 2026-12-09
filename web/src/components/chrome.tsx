import { SCIENCE_GUIDE } from '@/lib/science-docs';
import type { ReactNode } from 'react';
import { format, localePath, messages, pairedLocale, type Locale } from '@/lib/i18n';
import { BUILD_YEAR } from '@/lib/site';
import { Mark, Lettering } from '@/views/atlas/Art';
import { guideLinks } from './ResourceGuide';

export function AtlasLogo() {
  return (
    <span className="brand">
      <Mark />
      <Lettering />
    </span>
  );
}

export function PageShell({ locale, path, children }: { locale: Locale; path: string; children: ReactNode }) {
  const t = messages(locale);
  const to = (route: string) => localePath(locale, route);
  const other = pairedLocale(locale, path);
  const nav = [
    ['/#scores', locale === 'de' ? 'Scores' : 'Daily scores'],
    [SCIENCE_GUIDE, t.nav.science],
    ['/support', t.footer.support],
    ['/faq', 'FAQ'],
  ];
  const links = (items: string[][]) =>
    items.map(([route, label]) => (
      <a key={route} href={to(route)} aria-current={route === path ? 'page' : undefined}>
        {label}
      </a>
    ));
  const beta = (
    <a className="portal-beta" href={to('/beta')}>
      {t.nav.beta} <span aria-hidden="true">↗</span>
    </a>
  );
  const guides = guideLinks(locale);
  return (
    <>
      <a className="skip-link" href="#main">
        {t.a11y.skip}
      </a>
      <header className="portal-header">
        <a className="portal-home" href="/" aria-label={t.a11y.home}>
          <AtlasLogo />
        </a>
        <nav className="portal-nav" aria-label={t.a11y.mainNav}>
          {links(nav)}
        </nav>
        {beta}
        <details className="portal-menu">
          <summary aria-label={locale === 'de' ? 'Navigationsmenü' : 'Navigation menu'}>
            <span aria-hidden="true">☰</span>
          </summary>
          <nav aria-label={t.a11y.mainNav}>
            {links(nav)}
            {beta}
          </nav>
        </details>
      </header>
      <main id="main" className="portal-main" tabIndex={-1}>
        {children}
      </main>
      <footer className="portal-footer">
        <nav aria-label={t.a11y.footerNav}>
          <div>
            <h2>{locale === 'de' ? 'Entdecken' : 'Explore'}</h2>
            {links([nav[0], nav[1], ['/beta', t.nav.beta]])}
          </div>
          <div>
            <h2>{locale === 'de' ? 'Hilfe' : 'Help'}</h2>
            {links([
              ['/support', guides.support],
              ['/faq', 'FAQ'],
            ])}
          </div>
          <div>
            <h2>{locale === 'de' ? 'Rechtliches' : 'Legal'}</h2>
            {links(
              Object.entries(guides)
                .filter(([id]) => id !== 'support' && id !== 'faq')
                .map(([id, label]) => ['/' + id, label]),
            )}
          </div>
        </nav>
        <div className="portal-fine">
          <p>{t.footer.wellness}</p>
          {other && (
            <a href={localePath(other, path)} hrefLang={other} lang={other}>
              {other === 'de' ? 'Deutsch' : 'English'}
            </a>
          )}
        </div>
        <a className="portal-signature signature" href="/" aria-label={t.a11y.home}>
          <Mark />
          <Lettering />
        </a>
        <div className="portal-colophon">
          <p>{format(t.footer.copyright, { year: BUILD_YEAR })}</p>
          <p>{t.footer.noTracking}</p>
        </div>
      </footer>
    </>
  );
}
