import type { ReactNode } from 'react';
import { localePath, messages, type Locale } from '@/lib/i18n';

const glyphs = {
  support: ['1111111', '1000001', '1011101', '1000001', '1111111', '0110000', '0100000'],
  faq: ['0111110', '1100011', '0000011', '0001100', '0001000', '0000000', '0001000'],
  privacy: ['0011100', '0100010', '0100010', '1111111', '1110111', '1110111', '1111111'],
  terms: ['1111100', '1000110', '1011111', '1000001', '1011101', '1000001', '1111111'],
  impressum: ['0011100', '0111110', '1101011', '1110111', '0111110', '0011100', '0001000'],
  licenses: ['0001000', '0101010', '1001001', '1001001', '1001001', '0101010', '0001000'],
} as const;
type Guide = keyof typeof glyphs;

export function guideLinks(locale: Locale) {
  const t = messages(locale).footer;
  return {
    support: t.support,
    faq: 'FAQ',
    privacy: t.privacy,
    terms: t.terms,
    impressum: t.impressum,
    licenses: t.licenses,
  };
}

function GuideArt({ kind }: { kind: Guide }) {
  // Put the pixel glyph on the top face using the same two axes as the card edges.
  const path = glyphs[kind]
    .flatMap((row, y) => Array.from(row, (cell, x) => (cell === '1' ? `M${x} ${y}h1v1h-1z` : '')))
    .join('');
  return (
    <div className={'guide-art art-' + kind} aria-hidden="true">
      <svg viewBox="0 0 360 170" preserveAspectRatio="xMidYMid meet">
        <g transform="translate(180 88)">
          {[30, 15, 0].map((offset) => (
            <g key={offset} transform={`translate(0 ${offset})`}>
              <path className="card-left" d="M-89 -4 0 40V48L-89 4Z" />
              <path className="card-right" d="M0 40 89 -4V4L0 48Z" />
              <path className="card-top" d="M-89 -4 0 -48 89 -4 0 40Z" />
            </g>
          ))}
          <path className="card-glyph" d={path} transform="matrix(9 -4.45 9 4.45 -63 -4)" />
        </g>
      </svg>
    </div>
  );
}

export function ResourceGuide({
  locale,
  kind,
  header,
  children,
  notice,
}: {
  locale: Locale;
  kind: Guide;
  header: ReactNode;
  children: ReactNode;
  notice?: ReactNode;
}) {
  const links = guideLinks(locale);
  const title = locale === 'de' ? 'Hilfe & Rechtliches' : 'Help & policies';
  return (
    <div className="guide">
      <div className="guide-hero">
        <div className="guide-intro">
          {notice}
          {header}
        </div>
        <GuideArt kind={kind} />
      </div>
      <div className="guide-columns">
        <nav className="guide-index" aria-label={title}>
          <p>{title}</p>
          {Object.entries(links).map(([id, label]) => (
            <a
              key={id}
              href={localePath(locale, '/' + id)}
              aria-current={id === kind ? 'location' : undefined}
            >
              {label}
            </a>
          ))}
        </nav>
        <div className="guide-content">{children}</div>
      </div>
    </div>
  );
}
