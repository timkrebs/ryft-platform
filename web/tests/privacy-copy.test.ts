import { readFileSync } from 'node:fs';
import { expect, it } from 'vitest';
import versions from '../content/legal/privacy-versions.json';
import de from '../messages/de.json';
import en from '../messages/en.json';

function section8(locale: 'en' | 'de') {
  const policy = readFileSync(`content/legal/${locale}/privacy/${versions.at(-1)}.mdx`, 'utf8');
  return capture(policy, /^## 8\.[^\n]*\n([\s\S]+?)^## /m);
}

function section9(locale: 'en' | 'de') {
  const policy = readFileSync(`content/legal/${locale}/privacy/${versions.at(-1)}.mdx`, 'utf8');
  return capture(policy, /^## 9\.[^\n]*\n([\s\S]+?)^## /m);
}

/** The sentences of a copy, split where a full stop meets a capital (an address like ryftlab.de has no space). */
function sentences(text: string) {
  return text.split(/(?<=\.)\s+(?=[A-ZÄÖÜ])/);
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
  expect(policy).toContain('the encrypted Apple token is kept until Apple confirms the revocation');
  const tokens = capture(
    policy,
    // 2026-12-23 (D458) names the RYFT account identifier first: "RYFT keeps your RYFT account identifier, the provider …".
    /RYFT keeps (?:your RYFT account identifier, )?the provider account ID and the encrypted tokens[^.]+\. Failed attempts are retried for up to (\d+) days/,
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
  expect(policy).toContain(
    'Das verschlüsselte Apple-Token bleibt gespeichert, bis Apple den Widerruf bestätigt',
  );
  const tokens = capture(
    policy,
    /die verschlüsselten Token in einer Warteschlange[^.]+\. Schlägt das fehl, versucht RYFT es bis zu (\d+) Tage lang erneut/,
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
  const policy = section8('en');
  expect(policy).toContain('They are deleted at once when you withdraw your consent');
  expect(policy).toMatch(
    /heart-rate minutes outside sleep of each day are kept[^.]+deleted at once when you withdraw your consent/,
  );
  expect(withdrawal.a).toContain(
    "ryft Age's weekly values and the heart-zone minutes per day are deleted at once",
  );
  expect(withdrawal.a).toMatch(/uploads and the computation of scores stop at once/i);
  expect(withdrawal.a).toMatch(/export[^.]+before withdraw/i);
});

it('both FAQ answers point to the policy in force for retention periods', () => {
  for (const answer of [deletion, withdrawal]) expect(answer.link?.href).toBe('/privacy');
});

const principles = en.home.principles.items.find((item) => item.title === 'Your data is yours')!.body;
const summary = en.home.privacy.items.find((item) => item.title === 'Export and delete')!.body;
const supportDelete = en.legal.steps.delete.items.join(' ');
const supportExport = en.legal.steps.export.items.join(' ');

it.each([
  ['FAQ', deletion.a],
  ['principles', principles],
  ['privacy summary', summary],
  ['support steps', supportDelete],
])('%s keeps the deletion identifier apart from the token limit, as privacy §8 does', (_, copy) => {
  const clause = capture(
    section8('en'),
    /A random account identifier is (kept in the record of the deletion and in the log of the operator's actions, so that the account cannot reappear and those actions stay traceable)/,
  );
  expect(copy).toContain('a random account identifier');
  expect(copy).toContain(clause);
  const carrying = sentences(copy).filter((sentence) => sentence.includes('a random account identifier'));
  expect(carrying).toHaveLength(1);
  expect(carrying[0]).not.toContain('30 days');
});

it('German support keeps the deletion identifier as privacy §8 does', () => {
  const clause = capture(
    section8('de'),
    /Eine zufällige Kontokennung bleibt (in der Aufzeichnung der Löschung und im Protokoll der Aktionen des Betreibers erhalten, damit das Konto nicht wieder auftauchen kann und diese Aktionen nachvollziehbar bleiben)/,
  );
  const copy = de.legal.steps.delete.items.join(' ');
  expect(copy).toContain('zufällige Kontokennung');
  expect(copy).toContain(clause);
  const carrying = sentences(copy).filter((sentence) => sentence.includes('zufällige Kontokennung'));
  expect(carrying).toHaveLength(1);
  expect(carrying[0]).not.toContain('30 Tage');
});

it('the withdrawal answer carries the consent withdrawal details of privacy §8', () => {
  const policy = section8('en');
  const coach = capture(
    policy,
    /Withdrawing health-data consent deletes (coach decisions, pending decisions, guardrail periods and records of guardrail notifications) at once/,
  );
  const memory = capture(
    policy,
    /It also deletes meal-photo drafts, markers, request records, (correction memory and your contributions to weekly correction counts for weeks still open)/,
  );
  expect(withdrawal.a).toContain('a withdrawal of either consent');
  expect(withdrawal.a).toContain('deletes the drafts, markers and request records at once');
  // The owner-approved sentences (D440), exactly: each ties its records to their deletion at once.
  const all = sentences(withdrawal.a);
  expect(all).toContain(
    'If you used it in an earlier test, a withdrawal of either consent (to health data or to logging meals from photos) also deletes the drafts, markers and request records at once.',
  );
  expect(all).toContain(
    `Withdrawing your health-data consent also deletes at once the meal-photo ${memory} and, if you used the coach in an earlier test, ${coach}.`,
  );

  const minutes = capture(
    policy,
    /The heart-zone minutes and (heart-rate minutes outside sleep) of each day[^.]+deleted at once when you withdraw/,
  );
  const carrying = sentences(withdrawal.a).filter((sentence) => sentence.includes(minutes));
  expect(carrying.length).toBeGreaterThan(0);
  expect(carrying.some((sentence) => sentence.includes('deleted at once'))).toBe(true);
});

// The owner approved §8's and §9's sentences on 2026-12-17: from 2026-12-23 on, a withdrawal erases the health
// data without a request (D442). The FAQ and both support pages say it in §8's own words.
const support = (locale: 'en' | 'de') => readFileSync(`content/legal/${locale}/support.mdx`, 'utf8');

it.each([
  ['FAQ', withdrawal.a],
  ['support', support('en')],
])('%s says in the words of privacy §8 that a withdrawal erases the health data', (_, text) => {
  const policy = section8('en');
  const copy = text.replaceAll('ryft ', 'RYFT ');
  const erased = capture(policy, /(RYFT erases your health data without a request: [^.()]+) \(Art\. 17/);
  expect(erased).toMatch(/your drinks and NFC tags, your imported training and the body weight in it/);
  expect(copy).toContain(`stop at once, and ${erased}.`);
  const when = capture(policy, /(This usually happens right away\. [^.]+ within one month at the latest\.)/);
  expect(copy).toContain(when);
  expect(policy).toContain('If you withdrew before this version and want your health data erased, write to');
  expect(copy).toContain(
    'If you withdrew before version 2026-12-23 of the privacy policy and want your health data erased, write to',
  );
  expect(`${policy}${copy}`).not.toMatch(
    /ask us to erase|stored data stays|stored stays until you delete the account|erased after withdrawing/i,
  );
});

it('German support says in the words of privacy §8 that a withdrawal erases the health data', () => {
  const policy = section8('de');
  const copy = support('de');
  const erased = capture(
    policy,
    /(und RYFT löscht deine Gesundheitsdaten, ohne dass du darum bitten musst: .+? \(Art\. 17 Abs\. 1 lit\. b DSGVO\))/,
  );
  expect(erased).toContain('deine Getränke und NFC-Tags, deine importierten Trainingsdaten');
  expect(copy).toContain(erased);
  expect(copy).toContain(
    capture(policy, /(Das geschieht in der Regel sofort\. [^.]+ spätestens innerhalb eines Monats\.)/),
  );
  expect(policy).toContain('Hast du vor dieser Fassung widerrufen und möchtest deine Gesundheitsdaten');
  expect(copy).toContain(
    'Hast du vor der Fassung 2026-12-23 der Datenschutzerklärung widerrufen und möchtest deine Gesundheitsdaten',
  );
  expect(`${policy}${copy}`).not.toMatch(
    /um (?:die|ihre) Löschung bitte|alles andere bleibt|Gespeichertes bleibt|Löschung auf Anfrage/,
  );
});

it('privacy §9 says what a withdrawal does and to take a copy first', () => {
  expect(section9('en')).toContain(
    'Withdrawing your health-data consent erases your health data (Section 8). If you want a copy, export it first, and ask us for anything that is available on request before you withdraw.',
  );
  expect(section9('de')).toContain(
    'Widerrufst du deine Einwilligung in die Gesundheitsdatenverarbeitung, werden deine Gesundheitsdaten gelöscht (Abschnitt 8). Möchtest du eine Kopie, exportiere sie vorher und frag uns vor dem Widerruf nach allem, was es nur auf Anfrage gibt.',
  );
});

it.each([
  ['deletion FAQ', deletion.a, 'delete'],
  ['withdrawal FAQ', withdrawal.a, 'withdraw'],
  ['principles', principles, 'delete'],
  ['privacy summary', summary, 'delete'],
  ['support steps', `${supportExport} ${supportDelete}`, undefined],
])('%s names what the export holds and what is on request, as privacy §9 does', (_, copy, verb) => {
  const policy = section9('en');
  const held = capture(
    policy,
    /a JSON file of (your account, days, workouts and training sessions and what you added by hand)/,
  );
  // §9 (2026-12-23) also names exercises, sets and plans; the copy names examples.
  expect(policy).toContain(
    'anything else, such as exercises, sets and plans, the journal or morning check-ins, on request',
  );
  expect(copy).toContain(held);
  expect(copy).toContain('such as the journal, morning check-ins');
  expect(copy).toContain('heart-rate minutes outside sleep');
  expect(copy).toContain("ryft Age's weekly values");
  expect(copy).toContain('on request');
  if (verb) expect(copy).toMatch(new RegExp(`ask support[^.]*before you ${verb}`));
});

it('German support names what the export holds and what is on request, as privacy §9 does', () => {
  const policy = section9('de');
  const held = capture(
    policy,
    /eine JSON-Datei mit (deinem Konto, deinen Tagen, Workouts und Trainingseinheiten sowie deinen manuellen Eingaben)/,
  );
  expect(policy).toContain(
    'alles Weitere, etwa Übungen, Sätze und Pläne, das Tagebuch oder Morgen-Check-ins, auf Anfrage',
  );
  const copy = [...de.legal.steps.export.items, ...de.legal.steps.delete.items].join(' ');
  expect(copy).toContain(held);
  expect(copy).toContain('etwa das Tagebuch, Morgen-Check-ins');
  expect(copy).toContain('auf Anfrage');
  expect(copy).toContain('Herzfrequenzminuten außerhalb des Schlafs');
  expect(copy).toContain('ryft-Age-Wochenwerte');
});

it('limits photo meal logging to earlier testers and points them to the current retention policy', () => {
  expect(withdrawal.a).toContain('not part of the public beta');
  expect(withdrawal.a).not.toContain('If you log meals from photos');
  expect(withdrawal.a).toContain('either consent (to health data or to logging meals from photos)');
  expect(withdrawal.link?.href).toBe('/privacy');
});
