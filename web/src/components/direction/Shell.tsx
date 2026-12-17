import { format, localePath, messages, type Locale } from '@/lib/i18n';
import { previewHomes } from '@/lib/direction-home';
import { BETA_OPEN, BUILD_YEAR } from '@/lib/site';
import { brand } from './copy';
import { betaCopy } from './landing-copy';
import { Button } from './Parts';
import { Wordmark } from './Wordmark';

// Preview documents have English aliases only. Once a German alias is published,
// point to that published page until the preview has its own German alias.
export function previewDocument(locale: Locale, path: string) {
  const published = localePath(locale, path);
  return published === path ? '/preview' + path : published;
}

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
  locale = 'en',
  alternate,
  open = BETA_OPEN,
}: {
  home: string;
  how?: string;
  faq?: string;
  locale?: Locale;
  alternate?: string;
  open?: boolean;
}) {
  const t = messages(locale);
  const other = locale === 'en' ? 'de' : 'en';
  const cta = betaCopy(open, locale).hero;
  return (
    <header className="dx-nav-wrap dx-container">
      <nav className="dx-nav" aria-label={t.a11y.mainNav}>
        <a className="dx-nav-home" href={home} aria-label={brand(t.direction.home)}>
          <Wordmark className="dx-nav-mark" />
        </a>
        <ul className="dx-nav-links">
          <li>
            <a href={how ?? previewHomes[locale] + '#how'}>{t.nav.how}</a>
          </li>
          <li>
            <a href="/preview/science">{t.nav.science}</a>
          </li>
          {faq && (
            <li>
              <a href={faq}>{t.direction.faq}</a>
            </li>
          )}
        </ul>
        <div className="dx-nav-actions">
          {alternate && (
            <a
              className="dx-language"
              href={alternate}
              lang={other}
              hrefLang={other}
              aria-label={other === 'de' ? 'DE – Deutsch' : 'EN – English'}
            >
              {other === 'de' ? 'DE' : 'EN'}
            </a>
          )}
          <Button href={previewHomes[locale] + '/beta'} small>
            {cta}
          </Button>
        </div>
      </nav>
    </header>
  );
}

const groups = (locale: Locale, how: string) => {
  const t = messages(locale);
  const to = (path: string) => previewDocument(locale, path);
  const sections: { title: string; links: [label: string, href: string][] }[] = [
    {
      title: t.direction.product,
      links: [
        [t.nav.how, how],
        [t.nav.science, '/preview/science'],
        [t.nav.beta, previewHomes[locale] + '/beta'],
      ],
    },
    {
      title: t.direction.help,
      links: [
        [t.footer.support, to('/support')],
        [t.direction.faq, '/preview/faq'],
      ],
    },
    {
      title: t.direction.legal,
      links: [
        [t.footer.privacy, to('/privacy')],
        [t.footer.terms, to('/terms')],
        [t.footer.licenses, '/preview/licenses'],
        [t.footer.impressum, to('/impressum')],
      ],
    },
  ];
  return sections;
};

function AppSummary({ locale }: { locale: Locale }) {
  const german = locale === 'de';
  return (
    <p className="dx-footer-tagline" itemScope itemType="https://schema.org/MobileApplication">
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
  locale = 'en',
  showApp = false,
}: {
  how?: string;
  locale?: Locale;
  showApp?: boolean;
}) {
  const t = messages(locale);
  return (
    <footer className="dx-footer dx-container">
      <div className="dx-footer-top">
        <div>
          <Wordmark className="dx-footer-mark" />
          {showApp ? (
            <AppSummary locale={locale} />
          ) : (
            <p className="dx-footer-tagline">{brand(t.site.tagline)}</p>
          )}
        </div>
        <nav className="dx-footer-groups" aria-label={t.a11y.footerNav}>
          {groups(locale, how ?? previewHomes[locale] + '#how').map((group) => (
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
