import { format, localePath, messages, type Locale } from '@/lib/i18n';
import { BUILD_YEAR } from '@/lib/site';
import { brand } from './copy';
import { Button } from './Parts';
import { Wordmark } from './Wordmark';

// The shell of the Direction pages (web D33 step 3, D36): skip link, glass navigation, footer. Server
// components, no script. German links follow the live site's publication rules (web D27).

/** The public pages the navigation and footer point to. They are live pages; the preview links out, never in. */
const PATHS = {
  how: '/#how',
  science: '/science',
  beta: '/beta',
  support: '/support',
  faq: '/faq',
  privacy: '/privacy',
  terms: '/terms',
  licenses: '/licenses',
  impressum: '/impressum',
} as const;

export function SkipLink({ locale = 'en' }: { locale?: Locale }) {
  return (
    <a className="dx-skip" href="#main">
      {messages(locale).a11y.skip}
    </a>
  );
}

/**
 * Glass, sticky. Wordmark (a link home), three links on desktop and "Join the beta"; on mobile only the
 * wordmark and the button (handover, open point 4). `home` is where the wordmark leads: inside the preview
 * it is a preview page, so the preview never links to a page that is not there yet.
 */
export function DirectionNav({
  home,
  how = PATHS.how,
  locale = 'en',
}: {
  home: string;
  how?: string;
  locale?: Locale;
}) {
  const t = messages(locale);
  const beta = localePath(locale, PATHS.beta);
  return (
    <header className="dx-nav-wrap dx-container">
      <nav className="dx-nav" aria-label={t.a11y.mainNav}>
        <a className="dx-nav-home" href={home} aria-label={brand(t.direction.home)}>
          <Wordmark className="dx-nav-mark" />
        </a>
        <ul className="dx-nav-links">
          <li>
            <a href={how}>{t.nav.how}</a>
          </li>
          <li>
            <a href={PATHS.science}>{t.nav.science}</a>
          </li>
          <li>
            <a href={beta}>{t.nav.beta}</a>
          </li>
        </ul>
        <Button href={beta} small>
          {t.direction.join}
        </Button>
      </nav>
    </header>
  );
}

const groups = (locale: Locale, how: string) => {
  const t = messages(locale);
  const to = (path: string) => localePath(locale, path);
  const sections: { title: string; links: [label: string, href: string][] }[] = [
    {
      title: t.direction.product,
      links: [
        [t.nav.how, how],
        [t.nav.science, PATHS.science],
        [t.nav.beta, to(PATHS.beta)],
      ],
    },
    {
      title: t.direction.help,
      links: [
        [t.footer.support, to(PATHS.support)],
        [t.direction.faq, PATHS.faq],
      ],
    },
    {
      title: t.direction.legal,
      links: [
        [t.footer.privacy, to(PATHS.privacy)],
        [t.footer.terms, to(PATHS.terms)],
        [t.footer.licenses, PATHS.licenses],
        [t.footer.impressum, to(PATHS.impressum)],
      ],
    },
  ];
  return sections;
};

/**
 * Three link groups and three legal lines: the copyright, the wellness line, the no-tracking line. `how` is where
 * "How it works" leads: the home page's section by default, the page's own section on the landing page.
 */
export function DirectionFooter({ how = PATHS.how, locale = 'en' }: { how?: string; locale?: Locale }) {
  const t = messages(locale);
  return (
    <footer className="dx-footer dx-container">
      <div className="dx-footer-top">
        <div>
          <Wordmark className="dx-footer-mark" />
          <p className="dx-footer-tagline">{brand(t.site.tagline)}</p>
        </div>
        <nav className="dx-footer-groups" aria-label={t.a11y.footerNav}>
          {groups(locale, how).map((group) => (
            <div className="dx-footer-group" key={group.title}>
              <h2 className="dx-footer-heading">{group.title}</h2>
              <ul className="dx-footer-list">
                {group.links.map(([label, href]) => (
                  <li key={href}>
                    <a href={href}>{label}</a>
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
        <p>{t.footer.noTracking}</p>
      </div>
    </footer>
  );
}
