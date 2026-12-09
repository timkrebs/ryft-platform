import { readFileSync } from 'node:fs';
import { expect, it } from 'vitest';
import versions from '../content/legal/privacy-versions.json';
import de from '../messages/de.json';
import en from '../messages/en.json';

function section8(locale: 'en' | 'de') {
  const policy = readFileSync(`content/legal/${locale}/privacy/${versions.at(-1)}.mdx`, 'utf8');
  return capture(policy, /^## 8\.[^\n]*\n([\s\S]+?)^## /m);
}

function capture(text: string, pattern: RegExp) {
  const match = pattern.exec(text);
  expect(match, String(pattern)).not.toBeNull();
  return match![1];
}

const faq = (q: string) => en.home.faq.items.find((item) => item.q === q)!;
const deletion = faq('How do I delete my data?');
const withdrawal = faq('What happens if I withdraw my consent?');

it.each([
  ['FAQ', deletion.a],
  ['principles', en.home.principles.items.find((item) => item.title === 'Your data is yours')!.body],
  ['privacy summary', en.home.privacy.items.find((item) => item.title === 'Export and delete')!.body],
  ['support steps', en.legal.steps.delete.items.join(' ')],
])('%s gives the deletion periods in privacy §8', (_, copy) => {
  const policy = section8('en');
  const backups = capture(policy, /Database backups at Supabase are kept for (\d+) days/);
  const tokens = capture(
    policy,
    /the encrypted Apple token[^.]+providers' encrypted tokens[^.]+for at most (\d+) days/,
  );
  expect(capture(copy, /backups at Supabase[^.]+?(\d+) days/i)).toBe(backups);
  expect(
    capture(copy, /encrypted Apple token[^.]+providers' encrypted tokens[^.]+for at most (\d+) days/i),
  ).toBe(tokens);
  expect(copy).toContain('kept until Apple confirms the revocation');
  expect(copy).toContain('from the database at once');
  expect(copy).toMatch(/deleted data leaves them within that time/i);
  expect(copy).toMatch(/export[^.]+before delet/i);
});

it('German support gives the deletion periods in the matching German §8', () => {
  const policy = section8('de');
  const copy = de.legal.steps.delete.items.join(' ');
  const backups = capture(policy, /Datenbank-Sicherungen bei Supabase werden (\d+) Tage aufbewahrt/);
  const tokens = capture(
    policy,
    /Das verschlüsselte Apple-Token[^.]+Token der Anbieter[^.]+höchstens (\d+) Tage/,
  );
  expect(capture(copy, /Sicherungen bei Supabase[^.]+?(\d+) Tage/)).toBe(backups);
  expect(capture(copy, /verschlüsselte Apple-Token[^.]+Token der Anbieter[^.]+höchstens (\d+) Tage/)).toBe(
    tokens,
  );
  expect(copy).toContain('sofort aus der Datenbank');
  expect(copy).toContain('Gelöschte Daten verschwinden in dieser Zeit auch aus ihnen');
  expect(copy).toMatch(/exportier[^.]+bevor du dein Konto löschst/i);
});

it('the withdrawal answer names the immediate losses in privacy §8 and advises exporting first', () => {
  const exceptions = capture(
    section8('en'),
    /except (RYFT Age's weekly values and the heart-zone minutes per day, which are deleted at once)/,
  );
  expect(withdrawal.a).toContain(exceptions);
  expect(withdrawal.a).toMatch(/uploads and the computation of scores stop at once/i);
  expect(withdrawal.a).toMatch(/what is stored stays until you delete the account/i);
  expect(withdrawal.a).toMatch(/export[^.]+before withdraw/i);
});

it('both FAQ answers point to the policy in force for retention periods', () => {
  for (const answer of [deletion, withdrawal]) expect(answer.link?.href).toBe('/privacy');
});
