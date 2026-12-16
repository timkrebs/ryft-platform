import { AtlasLogo } from '@/components/chrome';
import { ButtonLink } from '@/components/ui';
import { messages } from '@/lib/i18n';
import { BETA_OPEN, TESTFLIGHT_URL } from '@/lib/site';
import styles from './Open.module.css';

/**
 * What a universal link (/day/…, /sleep/…, /insights/…, /train/…, /auth/…) shows on a
 * device without the app: Hosting serves this one file for all of them. No header links into
 * the site's flow, and nothing on the page reads the URL: an auth callback's query and
 * fragment carry tokens.
 */
export function OpenPage() {
  const t = messages('en').open;
  // Like the beta pages: the TestFlight button only once the beta is open (the switch AND the link).
  const testflight = BETA_OPEN ? TESTFLIGHT_URL : null;
  return (
    <main id="main" className={styles.main}>
      <div role="img" aria-label="ryft">
        <AtlasLogo />
      </div>
      <section className={styles.block} aria-labelledby="open-en">
        <h1 id="open-en">{t.title}</h1>
        <p>{t.body}</p>
        <p>{t.beta}</p>
      </section>
      <div className={styles.actions}>
        {testflight && <ButtonLink href={testflight}>{t.testflight}</ButtonLink>}
        <ButtonLink href="/" variant={testflight ? 'secondary' : 'primary'}>
          {t.about}
        </ButtonLink>
      </div>
    </main>
  );
}
