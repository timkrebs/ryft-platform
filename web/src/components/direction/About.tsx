import { homes, howHref } from '@/lib/direction-home';
import { localePath, messages, ownPath, type Locale } from '@/lib/i18n';
import { absoluteUrl, PUBLISHER_ID } from '@/lib/site';
import { Icon } from './Icon';
import { brand } from './copy';
import { DirectionFooter, DirectionNav } from './Shell';

const copy = {
  en: {
    about: 'About RYFT',
    yesterday: 'Yesterday’s lift.',
    today: 'Today’s run.',
    mission:
      'We build RYFT for people who mix strength and endurance training. Our iPhone app brings training, sleep and recovery together to help you decide how hard to go today.',
    runners: 'Two runners cast long shadows across a sunlit street.',
    barbell: 'A lifter grips a loaded barbell.',
    question: 'Intervals or an easy run?',
    story:
      'You slept well, but you still feel yesterday’s squats on the stairs. Before you lace up, you can review that session alongside your sleep and compare your resting heart rate with your usual range.',
    limits:
      'RYFT skips missing readings. Without overnight data from your watch or ring, it can’t estimate recovery from your device. A manual check-in gives a separate estimate.',
    privacy:
      'You choose what to share through Apple Health. In RYFT you can export your data or delete your account.',
    science: 'How we calculate recovery',
    partnerships: 'For technology partners',
    current:
      'Today, RYFT reads data through Apple Health. Optional direct connections to Garmin and Suunto are planned, but neither is available yet.',
    example:
      'With your permission, a direct connection could supply overnight readings missing from Apple Health, such as heart rate variability (HRV), where supported.',
    subject: 'Technology partnership with RYFT',
    beta: 'Devices in the beta',
    company: 'Who makes RYFT',
    region: 'Bavaria',
    country: 'Germany',
    role: 'Managing director',
  },
  de: {
    about: 'Über RYFT',
    yesterday: 'Gestern Hanteln.',
    today: 'Heute Laufschuhe.',
    mission:
      'Wir entwickeln RYFT für alle, die Kraft und Ausdauer trainieren. Unsere iPhone-App zeigt dir, wie Training, Schlaf und Erholung zusammenhängen. So kannst du entscheiden, wie intensiv du heute trainierst.',
    runners: 'Zwei Menschen laufen die Straße entlang und werfen lange Schatten.',
    barbell: 'Ein Sportler greift nach einer Langhantel mit Gewichten.',
    question: 'Intervalle oder locker laufen?',
    story:
      'Du hast gut geschlafen, doch auf der Treppe spürst du die Kniebeugen von gestern. Vor dem Lauf kannst du dir die Einheit und deinen Schlaf ansehen und deinen Ruhepuls mit deinem üblichen Bereich vergleichen.',
    limits:
      'RYFT lässt fehlende Messwerte aus. Ohne Daten aus der Nacht kann RYFT deine Erholung nicht anhand deiner Uhr oder deines Rings einschätzen. Ein manueller Check-in liefert eine eigene Schätzung.',
    privacy:
      'Du entscheidest, was du über Apple Health teilst. In der App kannst du deine Daten exportieren oder dein Konto löschen.',
    science: 'So berechnen wir deine Erholung',
    partnerships: 'Für Technologiepartner',
    current:
      'Derzeit liest RYFT Daten über Apple Health. Optionale Direktverbindungen zu Garmin und Suunto sind geplant, aber noch nicht verfügbar.',
    example:
      'Mit deiner Zustimmung könnte RYFT so Messwerte aus der Nacht erhalten, die in Apple Health fehlen. Ein Beispiel ist die Herzfrequenzvariabilität (HRV), sofern die Quelle sie bereitstellt.',
    subject: 'Technologiepartnerschaft mit RYFT',
    beta: 'Geräte in der Beta',
    company: 'Wer hinter RYFT steht',
    region: 'Bayern',
    country: 'Deutschland',
    role: 'Geschäftsführer',
  },
};

// Pexels 5036843 (Ketut Subiyanto), 5760 × 3840. Portrait crop 3072 × 3840 from (2250, 0).
// Pexels 841131 (Victor Freitas), 3090 × 3296 from (1190, 0). Sharp strips original metadata.
function sources(id: string, widths: number[], sizes: string, media?: string) {
  return ['avif', 'webp'].map((ext) => (
    <source
      key={ext}
      media={media}
      type={'image/' + ext}
      srcSet={widths.map((w) => `/studio/about-${id}-${w}.${ext} ${w}w`).join(', ')}
      sizes={sizes}
    />
  ));
}

export function DirectionAbout({ locale }: { locale: Locale }) {
  const t = copy[locale];
  const { beta, footer } = messages(locale);
  const home = homes[locale];
  const how = howHref(locale);
  const email = 'support@ryftlab.de';
  return (
    <div className="da-page">
      <DirectionNav
        home={home}
        locale={locale}
        how={how}
        faq={home + '#faq'}
        alternate={ownPath(locale === 'en' ? 'de' : 'en', '/about')}
      />
      <main className="da-main" id="main" tabIndex={-1}>
        <header className="da-cover">
          <picture>
            {sources('runners-portrait', [480, 800, 1200], '100vw', '(max-width: 759px)')}
            {sources('runners', [960, 1440, 1920, 2560], '100vw')}
            <img
              src="/studio/about-runners-1440.webp"
              width="1440"
              height="960"
              loading="eager"
              fetchPriority="high"
              alt={t.runners}
            />
          </picture>
          <div className="dx-container">
            <p className="da-label">{t.about}</p>
            <h1>
              {t.yesterday} <em>{t.today}</em>
            </h1>
            <p className="da-mission">{t.mission}</p>
          </div>
        </header>
        <section className="dx-container da-story" aria-labelledby="training">
          <picture>
            {sources(
              'barbell',
              [480, 800, 1200],
              '(min-width: 1280px) 550px, (min-width: 760px) 45vw, 100vw',
            )}
            <img
              src="/studio/about-barbell-800.webp"
              width="1200"
              height="1280"
              alt={t.barbell}
              loading="lazy"
              decoding="async"
            />
          </picture>
          <div>
            <h2 id="training">{t.question}</h2>
            <p>{t.story}</p>
            <p>{t.limits}</p>
            <p className="da-note">{brand(beta.wellness)}</p>
            <a href="/science">{t.science}</a>
            <p>{t.privacy}</p>
            <a href={localePath(locale, '/privacy')}>{footer.privacy}</a>
          </div>
        </section>
        <section id="partnerships" className="da-partners" aria-labelledby="technology">
          <div className="dx-container da-columns">
            <h2 id="technology">{t.partnerships}</h2>
            <div>
              <p>{t.current}</p>
              <p>{t.example}</p>
              <a className="da-email" href={`mailto:${email}?subject=${encodeURIComponent(t.subject)}`}>
                {email}
                <Icon name="right" />
              </a>
              <a href={ownPath(locale, '/beta') + '#sources'}>{t.beta}</a>
            </div>
          </div>
        </section>
        <section
          className="da-company da-columns dx-container"
          itemScope
          itemType="https://schema.org/Organization"
          itemID={PUBLISHER_ID}
          aria-labelledby="company"
        >
          <link itemProp="url" href={absoluteUrl(ownPath(locale, '/about'))} />
          <h2 id="company">{t.company}</h2>
          <div>
            <p itemProp="name">RYFT Lab UG (haftungsbeschränkt)</p>
            <p itemProp="address" itemScope itemType="https://schema.org/PostalAddress">
              <span itemProp="addressLocality">Übersee</span>,{' '}
              <span itemProp="addressRegion">{t.region}</span>,{' '}
              <span itemProp="addressCountry">{t.country}</span>
            </p>
            <p>{t.role} · Tim Krebs</p>
            <a href={localePath(locale, '/impressum')}>{footer.impressum}</a>
          </div>
        </section>
      </main>
      <DirectionFooter locale={locale} how={how} />
    </div>
  );
}
