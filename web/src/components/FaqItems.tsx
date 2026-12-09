import { messages } from '@/lib/i18n';

export function FaqItems() {
  return messages('en').home.faq.items.map(({ q, a, link }) => (
    <details key={q}>
      <summary>{q}</summary>
      <p>{a}</p>
      {link && (
        <a className="text-link" href={link.href}>
          {link.label}
        </a>
      )}
    </details>
  ));
}
