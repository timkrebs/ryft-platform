import { AtlasLogo } from '@/components/chrome';
import { ButtonLink } from '@/components/ui';
import { messages } from '@/lib/i18n';
import { BETA_OPEN, TESTFLIGHT_URL } from '@/lib/site';
import styles from './Open.module.css';

export function StickerPage() {
  const { sticker: en, open } = messages('en');
  const de = messages('de').sticker;
  const testflight = BETA_OPEN ? TESTFLIGHT_URL : null;

  return (
    <main id="main" className={styles.main}>
      <div role="img" aria-label="Ryft">
        <AtlasLogo />
      </div>
      <section className={styles.block} aria-labelledby="sticker-title">
        <h1 id="sticker-title">{en.title}</h1>
        <p>{en.body}</p>
      </section>
      <section className={styles.block} lang="de" aria-labelledby="sticker-de">
        <h2 id="sticker-de">{de.title}</h2>
        <p>{de.body}</p>
      </section>
      <div className={styles.actions}>
        {testflight && <ButtonLink href={testflight}>{open.testflight}</ButtonLink>}
        <ButtonLink href="/" variant={testflight ? 'secondary' : 'primary'}>
          {open.about}
        </ButtonLink>
      </div>
    </main>
  );
}
