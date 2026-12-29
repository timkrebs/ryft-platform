import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import { DirectionFooter, DirectionNav } from '../src/components/direction/Shell';

it.each(['de', 'en'] as const)('uses the public wordmark and localized routes on %s documents', (locale) => {
  const prefix = locale === 'de' ? '/de' : '';
  const props = { locale, publicPage: true };
  const nav = renderToStaticMarkup(createElement(DirectionNav, { ...props, home: prefix || '/' }));
  const footer = renderToStaticMarkup(createElement(DirectionFooter, props));
  for (const html of [nav, footer]) {
    expect(html).toContain('viewBox="13 20 263 60"');
    for (const path of ['/science', '/faq', '/beta', '/about'])
      expect(html).toContain('href="https://www.ryftlab.de' + prefix + path + '"');
    expect(html).toContain('href="https://www.ryftlab.de' + (prefix || '/') + '#how"');
  }
  expect(nav).toContain('href="https://www.ryftlab.de' + (prefix || '/') + '"');
  expect(footer).toContain(`href="${prefix}/website-privacy"`);
  if (locale === 'de') expect(footer).toContain('(EN)');
});
