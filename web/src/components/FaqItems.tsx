import { messages } from '@/lib/i18n';

const items = messages('en').home.faq.items;

export function FaqGroups() {
  return [...new Set(items.map((item) => item.topic))].map((topic) => (
    <div className="faq-group" key={topic}>
      <h3>{topic}</h3>
      <div>
        <FaqItems questions={items.filter((item) => item.topic === topic)} />
      </div>
    </div>
  ));
}

export function FaqItems({ questions = items }: { questions?: typeof items }) {
  return questions.map(({ q, a, link }) => (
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
