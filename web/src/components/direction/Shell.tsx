import { format, localePath, messages, ownPath, type Locale } from '@/lib/i18n';
import { homes, howHref } from '@/lib/direction-home';
import { absoluteUrl, BETA_OPEN, BUILD_YEAR, PUBLISHER_ID } from '@/lib/site';
import { brand } from './copy';
import { betaCopy } from './landing-copy';
import { Button } from './Parts';
import { Wordmark } from './Wordmark';

// D463: documents link straight to Framer. Keep local navigation in the static marketing previews.
const marketingLink = (publicPage: boolean) => (path: string) =>
  publicPage && path.startsWith('/') ? 'https://www.ryftlab.de' + path : path;

export function SkipLink({ locale = 'en' }: { locale?: Locale }) {
  return (
    <a className="dx-skip" href="#main">
      {messages(locale).a11y.skip}
    </a>
  );
}

export function DirectionNav({
  home,
  how,
  faq,
  publicPage = false,
  locale = 'en',
  alternate,
  open = BETA_OPEN,
}: {
  home: string;
  how?: string;
  faq?: string;
  publicPage?: boolean;
  locale?: Locale;
  alternate?: string;
  open?: boolean;
}) {
  const t = messages(locale);
  const marketing = marketingLink(publicPage);
  const other = locale === 'en' ? 'de' : 'en';
  const cta =
    publicPage && !open
      ? { href: ownPath(locale, '/beta'), hero: locale === 'de' ? 'Zur Warteliste' : 'Join waitlist' }
      : betaCopy(open, locale);
  const faqLink = faq ?? (publicPage ? ownPath(locale, '/faq') : undefined);
  // A native popover stays open across fragment navigation. On the homes,
  // #menu, #how and #faq instead compete for the same document target.
  const local = how?.startsWith('#');
  const menuName = locale === 'de' ? 'Menü' : 'Menu';
  const menuIcon = (
    <svg
      aria-hidden="true"
      width="24"
      height="24"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
    >
      <path className="dx-menu-lines" d="M3 8h18M3 16h18" />
      <path className="dx-menu-cross" d="M5 5l14 14M19 5L5 19" />
    </svg>
  );
  return (
    <header className="dx-nav-wrap dx-container">
      <nav className="dx-nav" data-beta-open={open || undefined} aria-label={t.a11y.mainNav}>
        <a className="dx-nav-home" href={marketing(home)} aria-label={brand(t.direction.home)}>
          <Wordmark publicPage={publicPage} className="dx-nav-mark" />
        </a>
        <div className="dx-nav-panel" id="menu" popover={local ? undefined : 'auto'}>
          <ul className="dx-nav-links">
            <li>
              <a href={marketing(how ?? howHref(locale))}>{t.nav.how}</a>
            </li>
            <li>
              <a href={marketing(publicPage ? ownPath(locale, '/science') : '/science')}>{t.nav.science}</a>
            </li>
            {faqLink && (
              <li>
                <a href={marketing(faqLink)}>{t.direction.faq}</a>
              </li>
            )}
            <li>
              <a href={marketing(localePath(locale, '/about'))}>{t.nav.about}</a>
            </li>
          </ul>
          {alternate && (
            <a
              className="dx-language"
              href={alternate}
              data-language={other === 'de' ? 'Deutsch' : 'English'}
              lang={other}
              hrefLang={other}
              aria-label={other === 'de' ? 'DE – Deutsch' : 'EN – English'}
            >
              {other === 'de' ? 'DE' : 'EN'}
            </a>
          )}
        </div>
        <Button href={marketing(cta.href)} small>
          {cta.hero}
        </Button>
        <a className="dx-menu-toggle" id="navigation" href="#menu" aria-label={menuName}>
          {menuIcon}
        </a>
        <a
          className="dx-menu-toggle dx-menu-close"
          href="#navigation"
          aria-label={locale === 'de' ? 'Menü schließen' : 'Close menu'}
        >
          {menuIcon}
        </a>
        {!local && (
          <button type="button" className="dx-menu-toggle" popoverTarget="menu" aria-label={menuName}>
            {menuIcon}
          </button>
        )}
      </nav>
    </header>
  );
}

const groups = (locale: Locale, how: string, publicPage: boolean) => {
  const t = messages(locale);
  // A German page is linked only once its file is published; until then the English page.
  const marketing = marketingLink(publicPage);
  const to = (path: string) => localePath(locale, path);
  const sections: { title: string; links: [label: string, href: string][] }[] = [
    {
      title: t.direction.product,
      links: [
        [t.nav.how, marketing(how)],
        [t.nav.science, marketing(publicPage ? ownPath(locale, '/science') : '/science')],
        [t.nav.beta, marketing(ownPath(locale, '/beta'))],
        [t.nav.about, marketing(to('/about'))],
      ],
    },
    {
      title: t.direction.help,
      links: [
        [t.footer.support, to('/support')],
        [t.direction.faq, marketing(publicPage ? ownPath(locale, '/faq') : '/faq')],
      ],
    },
    {
      title: t.direction.legal,
      links: [
        [t.footer.privacy, to('/privacy')],
        [t.footer.terms, to('/terms')],
        [t.footer.licenses, '/licenses'],
        [t.footer.impressum, to('/impressum')],
      ],
    },
  ];
  if (publicPage) {
    sections[1].links.push([
      locale === 'de' ? 'Dokumentation' : 'Guides',
      marketing(ownPath(locale, '/docs')),
    ]);
    sections[2].links[0][0] = locale === 'de' ? 'App-Datenschutz' : 'App privacy';
    sections[2].links.unshift([
      locale === 'de' ? 'Website-Datenschutz' : 'Website privacy',
      to('/website-privacy'),
    ]);
  }
  return sections;
};

function AppSummary({ locale }: { locale: Locale }) {
  const german = locale === 'de';
  return (
    <p
      className="dx-footer-tagline"
      itemScope
      itemType="https://schema.org/MobileApplication"
      itemID={absoluteUrl('/#app')}
    >
      <link itemProp="url" href={absoluteUrl(homes[locale])} />
      <link itemProp="publisher" href={PUBLISHER_ID} />
      <meta itemProp="inLanguage" content={locale} />
      <span itemProp="name">RYFT</span>
      {german ? ' ist eine ' : ' is a '}
      <span itemProp="applicationCategory">{german ? 'Fitness-App' : 'fitness app'}</span>
      {german ? ' für ' : ' for '}
      <span itemProp="operatingSystem">iOS</span>.{' '}
      <span itemProp="description">
        {german
          ? 'Mit Daten aus Apple Health zeigt dir RYFT, wie Schlaf, Erholung und Training zusammenhängen.'
          : 'RYFT uses Apple Health data to show how sleep, recovery and training fit together.'}
      </span>
    </p>
  );
}

export function DirectionFooter({
  how,
  publicPage = false,
  locale = 'en',
  showApp = false,
}: {
  how?: string;
  publicPage?: boolean;
  locale?: Locale;
  showApp?: boolean;
}) {
  const t = messages(locale);
  return (
    <footer className="dx-footer dx-container">
      <div className="dx-footer-top">
        <div>
          <Wordmark publicPage={publicPage} className="dx-footer-mark" />
          {showApp ? (
            <AppSummary locale={locale} />
          ) : (
            <p className="dx-footer-tagline">
              {publicPage
                ? locale === 'de'
                  ? 'Schlaf, Erholung und Training auf deinem iPhone.'
                  : 'Sleep, recovery and training on your iPhone.'
                : brand(t.site.tagline)}
            </p>
          )}
        </div>
        <nav className="dx-footer-groups" aria-label={t.a11y.footerNav}>
          {groups(locale, how ?? howHref(locale), publicPage).map((group) => (
            <div className="dx-footer-group" key={group.title}>
              <h2 className="dx-footer-heading">{group.title}</h2>
              <ul className="dx-footer-list">
                {group.links.map(([label, href]) => (
                  <li key={href}>
                    <a
                      href={href}
                      hrefLang={
                        publicPage && locale === 'de' && href.startsWith('/') && !href.startsWith('/de')
                          ? 'en'
                          : undefined
                      }
                    >
                      {label}
                      {publicPage &&
                        locale === 'de' &&
                        href.startsWith('/') &&
                        !href.startsWith('/de') &&
                        ' (EN)'}
                    </a>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </nav>
      </div>
      <div className="dx-footer-legal">
        <p>{brand(format(t.direction.copyright, { year: BUILD_YEAR }))}</p>
        <p>{t.footer.wellness}</p>
        <p>
          {publicPage
            ? locale === 'de'
              ? 'Diese Seite verwendet keine Cookies und lädt keine Analyse- oder Drittanbieterdienste.'
              : 'This page uses no cookies and loads no analytics or third-party services.'
            : t.footer.noTracking}
        </p>
      </div>
    </footer>
  );
}
