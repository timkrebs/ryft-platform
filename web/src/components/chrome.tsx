// The frame around every page: skip link, header and footer. No theme switch: the site is
// dark-only, like the app (web D20). The header is the app's: the lock-up leading, the dot tab bar
// as the navigation; the footer is the app's grouped list (web/docs/NOCTURNE.md).
import type { ReactNode } from 'react';
import { Logo, Lockup } from './Brand';
import { Container, Group, GroupLink } from './ui';
import { format, localePath, messages, pairedLocale, type Locale } from '@/lib/i18n';
import { BUILD_YEAR } from '@/lib/site';
import styles from './chrome.module.css';

type ShellProps = {
  locale: Locale;
  /** This page's path (`/privacy`), for `aria-current` in the navigation. */
  path: string;
  children: ReactNode;
  landing?: boolean;
};

export function PageShell({ locale, path, children, landing = false }: ShellProps) {
  const t = messages(locale);
  return (
    <>
      <a className="skip-link" href="#main">
        {t.a11y.skip}
      </a>
      {landing ? <LandingHeader /> : <Header locale={locale} path={path} />}
      <main id="main" tabIndex={-1} className={styles.main}>
        {children}
      </main>
      <Footer locale={locale} path={path} landing={landing} />
    </>
  );
}

function Header({ locale, path }: Omit<ShellProps, 'children'>) {
  const t = messages(locale);
  const home = localePath(locale, '/');
  return (
    <header className={styles.header}>
      <Container className={styles.headerRow}>
        <a href={home} className={styles.home} aria-label={t.a11y.home}>
          <Logo />
        </a>
        {/* The app's tab bar as a nav: a dot above each label, the current page's dot is Volt. */}
        <nav aria-label={t.a11y.mainNav} className={styles.nav}>
          <ul>
            <li>
              <a href={home === '/' ? '/#how' : `${home}#how`}>
                <span className={styles.dot} aria-hidden="true" />
                {t.nav.how}
              </a>
            </li>
            <li>
              <a
                href={localePath(locale, '/science')}
                aria-current={path === '/science' ? 'page' : undefined}
              >
                <span className={styles.dot} aria-hidden="true" />
                {t.nav.science}
              </a>
            </li>
            <li>
              <a href={localePath(locale, '/beta')} aria-current={path === '/beta' ? 'page' : undefined}>
                <span className={styles.dot} aria-hidden="true" />
                {t.nav.beta}
              </a>
            </li>
          </ul>
        </nav>
      </Container>
    </header>
  );
}

function LandingHeader() {
  const t = messages('en');
  const links = [
    ['#scores', t.home.scores.label],
    ['#features', t.home.redesign.featuresLabel],
    ['#how', t.nav.how],
    ['#science', t.nav.science],
  ];
  const beta = '/beta';
  const nav = (
    <nav aria-label={t.a11y.mainNav}>
      <ul>
        {links.map(([href, label]) => (
          <li key={href}>
            <a href={href}>{label}</a>
          </li>
        ))}
      </ul>
    </nav>
  );

  return (
    <header className={styles.landingHeader}>
      <a href="/" className={styles.home} aria-label={t.a11y.home}>
        <Logo size={29} />
      </a>
      <div className={styles.landingNav}>{nav}</div>
      <a className={styles.landingBeta} href={beta}>
        {t.home.hero.primary}
      </a>
      <details className={styles.landingMenu}>
        <summary>{t.nav.menu}</summary>
        <div className={styles.landingMenuPanel}>
          {nav}
          <a href={beta}>{t.home.hero.primary}</a>
        </div>
      </details>
    </header>
  );
}

function Footer({ locale, path, landing }: Omit<ShellProps, 'children'>) {
  const t = messages(locale);
  const other = pairedLocale(locale, path);
  const link = (p: string) => localePath(locale, p);
  const items: [string, string][] = [
    [link('/privacy'), t.footer.privacy],
    [link('/terms'), t.footer.terms],
    [link('/support'), t.footer.support],
    [link('/licenses'), t.footer.licenses],
    [link('/impressum'), t.footer.impressum],
  ];
  if (landing) {
    return (
      <footer className={styles.landingFooter}>
        <a href={link('/')} className={styles.home} aria-label={t.a11y.home}>
          <Logo size={29} />
        </a>
        <nav aria-label={t.a11y.footerNav}>
          <ul>
            {items.map(([href, label]) => (
              <li key={href}>
                <a href={href}>{label}</a>
              </li>
            ))}
          </ul>
        </nav>
        <p>{format(t.footer.copyright, { year: BUILD_YEAR })}</p>
      </footer>
    );
  }
  return (
    <footer className={styles.footer}>
      <Container className={styles.footerGrid}>
        <div className={styles.footerBrand}>
          <Lockup tagline={t.site.tagline} />
          <p className={styles.wellness}>{t.footer.wellness}</p>
        </div>
        {/* Profile's grouped list: a surface card of rows, a hairline between them, a chevron each. */}
        <nav aria-label={t.a11y.footerNav} className={styles.footerNav}>
          <Group>
            {items.map(([href, label]) => (
              <GroupLink key={href} href={href} current={href === (locale === 'de' ? `/de${path}` : path)}>
                {label}
              </GroupLink>
            ))}
          </Group>
        </nav>
        <div className={styles.footerMeta}>
          <p>{format(t.footer.copyright, { year: BUILD_YEAR })}</p>
          <p>{t.footer.noTracking}</p>
          {other && (
            <a href={localePath(other, path)} hrefLang={other} lang={other}>
              {other === 'de' ? 'Deutsch' : 'English'}
            </a>
          )}
        </div>
      </Container>
    </footer>
  );
}
