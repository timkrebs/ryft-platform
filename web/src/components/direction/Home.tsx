import type { Locale } from '@/lib/i18n';
import { previewHomes } from '@/lib/direction-home';
import { Landing } from './Landing';
import { DirectionFooter, DirectionNav } from './Shell';
import '@/styles/direction-landing.css';
import '@/styles/direction-motion.css';

export function DirectionHome({ locale }: { locale: Locale }) {
  return (
    <div className="dl-page">
      <DirectionNav
        home={previewHomes[locale]}
        locale={locale}
        how="#how"
        faq="#faq"
        alternate={previewHomes[locale === 'en' ? 'de' : 'en']}
      />
      <main id="main" className="dx-container dl-main" tabIndex={-1}>
        <Landing locale={locale} />
      </main>
      <DirectionFooter how="#how" locale={locale} showApp />
    </div>
  );
}
