import { describe, expect, it } from 'vitest';
import config from '../config/admin.json';
import { cspKind } from '../scripts/check-hosting.mjs';
import { adminPolicy, policy } from '../scripts/lib/csp.mjs';
import { firebaseJson, jsRegExp } from '../scripts/lib/hosting.mjs';
import { checkForms } from '../scripts/lib/forms.mjs';

const endpoint = 'https://api.ryftlab.de/waitlist/subscribe';
const native = `<form action="${endpoint}" method="post"><input type="email" name="email">
<input type="hidden" name="locale" value="en"><input type="hidden" name="notice" value="wl-2026-12-21">
<input name="website"><button type="submit">Join</button></form>`;

describe('launch notification export', () => {
  it('only accepts the exact localized native POST when enabled', () => {
    expect(() => checkForms('beta.html', native, true)).not.toThrow();
    expect(() => checkForms('de/beta.html', native.replace('"en"', '"de"'), true)).not.toThrow();
    expect(() => checkForms('beta.html', native.replace('<input name="website">', ''), true)).not.toThrow();
    expect(() => checkForms('beta.html', '', false)).not.toThrow();
    expect(() => checkForms('science.html', '<math><mo form="prefix">+</mo></math>', true)).not.toThrow();
    expect(() => checkForms('beta.html', native, false)).toThrow();
    expect(() => checkForms('index.html', native, true)).toThrow();
    expect(() => checkForms('de/beta.html', native, true)).toThrow();
    for (const page of [
      '',
      native + native,
      native.replace('post', 'get'),
      native.replace(endpoint, endpoint + '?extra'),
      native.replace('submit', 'submit" formmethod="get'),
      native.replace('website', 'extra'),
      native.replace('website', 'email'),
      native.replace('wl-', 'x-'),
      native.replace('type="email"', 'type="hidden"'),
      native.replace('</form>', '</form><button formaction="/other">'),
    ])
      expect(() => checkForms('beta.html', page, true)).toThrow();
  });

  it.each([false, true])('isolates CSP and Referrer-Policy for waitlist=%s', (waitlist) => {
    const adminHashes = ["'sha256-YWRtaW4='"];
    const { hosting } = firebaseJson({ hashes: [], adminHashes, config, waitlist });
    const marketing = policy([]);
    const special = marketing.replace("form-action 'none'", 'form-action ' + endpoint);
    expect(cspKind(special)).toBe('waitlist');
    expect(cspKind(special.replace(endpoint, 'https://api.ryftlab.de'))).toBe('other');
    expect(cspKind(special + "; form-action 'none'")).toBe('other');
    for (const path of [
      '/',
      '/a',
      '/admin',
      '/admin/',
      '/beta',
      '/de/beta',
      '/de',
      '/de/bet',
      '/b',
      '/de/',
      '/beta/',
      '/de/beta.html',
      '/de/beta\n',
      '/Beta',
      '//beta',
      '/beta/x',
      '/preview/de/beta',
      '/auth/callback',
    ]) {
      const match = waitlist && ['/beta', '/de/beta'].includes(path);
      const headers = hosting.headers.filter((r) => jsRegExp(r.regex).test(path)).flatMap((r) => r.headers);
      const values = (key: string) => headers.filter((h) => h.key === key).map((h) => h.value);
      expect(values('Content-Security-Policy'), path).toEqual([
        path === '/admin' ? adminPolicy(adminHashes, config) : match ? special : marketing,
      ]);
      expect(values('Referrer-Policy'), path).toEqual([match ? 'strict-origin' : 'no-referrer']);
    }
  });
});
