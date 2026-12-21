import { messages, type Locale } from '@/lib/i18n';
import { Icon } from './Icon';
import { Pill } from './Parts';

function Daybreak() {
  return (
    <svg className="db-daybreak" viewBox="0 0 40 40" width="40" height="40" aria-hidden="true">
      <circle cx="20" cy="20" r="20" />
      <path d="M12 23a8 8 0 0 1 16 0Z" />
      <path d="M7 25h26M13 28h14M20 8v4M10 12l3 3M30 12l-3 3M7 19l2 1M33 19l-2 1" />
    </svg>
  );
}

// Review draft wl-2026-12-21. Keep the two links on the published English policy.
export function Waitlist({ locale }: { locale: Locale }) {
  const t = messages(locale).beta.waitlist;
  const [before, after] = t.heading.split(t.accent);
  const withPolicy = (text: string) => {
    const [before, after] = text.split('{policy}');
    return (
      <p>
        {before}
        <a href="/privacy">{t.policy}</a>
        {after}
      </p>
    );
  };

  return (
    <div className="dx-page-header">
      <Pill>
        <Daybreak />
        <span>
          {t.context} <span>{t.timing}</span>
        </span>
      </Pill>
      <h1 className="dx-page-title">
        {before}
        <em>{t.accent}</em>
        {after}
      </h1>
      <form
        className="db-waitlist"
        method="post"
        action="https://api.ryftlab.de/waitlist/subscribe"
        aria-label={t.action}
      >
        <input type="hidden" name="locale" value={locale} />
        <input type="hidden" name="notice" value="wl-2026-12-21" />
        <input hidden name="website" type="text" autoComplete="off" tabIndex={-1} />
        <p id="waitlist-consent">{t.consent}</p>
        <label htmlFor="waitlist-email">{t.label}</label>
        <div className="db-entry">
          <input
            id="waitlist-email"
            type="email"
            name="email"
            autoComplete="email"
            autoCapitalize="none"
            spellCheck={false}
            required
            maxLength={254}
            aria-describedby="waitlist-consent waitlist-note"
          />
          <button type="submit" className="dx-button dx-button-primary">
            {t.submit}
          </button>
        </div>
        <p id="waitlist-note">{t.note}</p>
        <details>
          <summary>
            {t.summary}
            <Icon name="plus" />
          </summary>
          <p>
            {t.controller} <a href="mailto:support@ryftlab.de">support@ryftlab.de</a>.
          </p>
          <p>{t.purpose}</p>
          {withPolicy(t.providers)}
          <p>{t.retention}</p>
          {withPolicy(t.rights)}
        </details>
      </form>
    </div>
  );
}
