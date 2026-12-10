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
  const policy = section8('en');
  expect(policy).toMatch(
    /stored data stays until you delete the account, subject to the earlier deletions listed above/,
  );
  // Each early deletion that §8 ties to a withdrawal, and the words the answer uses for it.
  const losses: [RegExp, string][] = [
    [/They are deleted at once when you withdraw your consent/, "RYFT Age's weekly values"],
    [/deleted at once when you withdraw your consent, and for/, 'the heart-zone minutes per day'],
    [/deletes the decision log and outstanding work/, 'the coach decision log and its outstanding work'],
    [/deletes the record when[^.]+when you withdraw health-data consent/, 'a guardrail period'],
    [/notes for 90 days, with earlier deletion on account deletion or withdrawal/, 'AI coach notes'],
    [/Meal-photo memory: 12 months after last use/, 'the meal-photo correction memory'],
  ];
  for (const [inPolicy, inAnswer] of losses) {
    expect(policy).toMatch(inPolicy);
    expect(withdrawal.a).toContain(inAnswer);
  }
  expect(withdrawal.a).toContain('except what the privacy policy deletes earlier');
  expect(withdrawal.a).toMatch(/uploads and the computation of scores stop at once/i);
  expect(withdrawal.a).toMatch(/what is stored stays until you delete the account/i);
  expect(withdrawal.a).toMatch(/export[^.]+before withdraw/i);
});

it('both FAQ answers point to the policy in force for retention periods', () => {
  for (const answer of [deletion, withdrawal]) expect(answer.link?.href).toBe('/privacy');
});

const principles = en.home.principles.items.find((item) => item.title === 'Your data is yours')!.body;
const summary = en.home.privacy.items.find((item) => item.title === 'Export and delete')!.body;
const supportDelete = en.legal.steps.delete.items.join(' ');
const supportExport = en.legal.steps.export.items.join(' ');

/** The paragraph of a support page that tells how deleting the account works. */
function supportPageDeletion(locale: 'en' | 'de') {
  const page = readFileSync(`content/legal/${locale}/support.mdx`, 'utf8');
  const heading =
    locale === 'en'
      ? 'Delete your account or withdraw consent'
      : 'Konto löschen oder Einwilligung widerrufen';
  return capture(page, new RegExp(`^## ${heading}\\n\\n([^\\n]+)`, 'm'));
}

it.each([
  {
    locale: 'en' as const,
    request: /asks any connected provider to end RYFT’s access/,
    confirmation: /Until the provider confirms/,
    retry:
      /(retries for up to \d+ days, keeping the encrypted tokens and the identifiers needed for the retry, then deletes them)/,
  },
  {
    locale: 'de' as const,
    request: /bittet jeden verbundenen Anbieter, den Zugriff zu beenden/,
    confirmation: /Bis der Anbieter das Ende des Zugriffs bestätigt/,
    retry:
      /(versucht RYFT es bis zu \d+ Tage erneut\. Dafür speichert RYFT die verschlüsselten Token und die benötigten Kennungen und löscht sie danach)/,
  },
])('$locale support describes the provider request and retry from privacy §4', (test) => {
  const section4 = capture(policyText(test.locale), /^## 4\.[^\n]*\n([\s\S]+?)^## /m);
  const copy = supportPageDeletion(test.locale);
  expect(copy).toMatch(test.request);
  expect(copy).toMatch(test.confirmation);
  expect(copy).toContain(capture(section4, test.retry));
});

it('the support page gives the deletion periods and scope of privacy §8', () => {
  const policy = section8('en');
  const copy = supportPageDeletion('en');
  const backups = capture(policy, /Database backups at Supabase are kept for (\d+) days/);
  const tokens = capture(
    policy,
    /the encrypted Apple token[^.]+providers' encrypted tokens[^.]+for at most (\d+) days/,
  );
  expect(capture(copy, /backups at Supabase[^.]+?(\d+) days/i)).toBe(backups);
  expect(capture(copy, /encrypted Apple token[^.]+for at most (\d+) days/i)).toBe(tokens);
  expect(copy).toContain('kept until Apple confirms the revocation');
  expect(copy).toContain('from the database at once');
  expect(copy).toMatch(/deleted data leaves them within that time/i);
  // Not "everything": §8 keeps an identifier, tokens, backups and what is not tied to the account.
  expect(copy).not.toMatch(/everything RYFT stores about you/i);
  expect(copy).toMatch(/crash reports and usage-analytics events are not tied to your account/i);
  expect(copy).toContain('Section 8 of the [privacy policy](/privacy)');
  // A direct Suunto connection is not available (§4).
  expect(copy).not.toMatch(/suunto/i);
});

it('the German support page gives the deletion scope of the German §8', () => {
  const policy = section8('de');
  const copy = supportPageDeletion('de');
  expect(policy).toContain('höchstens 30 Tage');
  expect(policy).toContain('Datenbank-Sicherungen bei Supabase werden 7 Tage aufbewahrt');
  expect(copy).toContain('sofort aus der Datenbank');
  expect(copy).toContain('höchstens 30 Tage');
  expect(copy).toMatch(/Sicherungen bis zu 7 Tage/);
  expect(copy).toContain('zufällige Kontokennung');
  expect(copy).toContain('Absturz- und Fehlerberichte, die nicht mit deinem Konto verknüpft sind');
  expect(copy).toContain(
    capture(policy, /PostHog löscht die Ereignisse (spätestens nach \d+ Monaten \(derzeit nach \d+ Tagen\))/),
  );
  expect(copy).not.toMatch(/Suunto/);
});

it.each([
  ['FAQ', deletion.a],
  ['principles', principles],
  ['privacy summary', summary],
  ['support steps', supportDelete],
  ['support page', supportPageDeletion('en')],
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
  const meals = capture(
    policy,
    /A withdrawal of either consent (deletes the drafts, markers and request records at once)/,
  );
  expect(withdrawal.a).toContain('a withdrawal of either consent');
  expect(withdrawal.a).toContain(meals);

  const minutes = capture(
    policy,
    /The heart-zone minutes and (heart-rate minutes outside sleep) of each day[^.]+deleted at once when you withdraw/,
  );
  const carrying = sentences(withdrawal.a).filter((sentence) => sentence.includes(minutes));
  expect(carrying.length).toBeGreaterThan(0);
  expect(carrying.some((sentence) => sentence.includes('deleted at once'))).toBe(true);

  const period = capture(
    policy,
    /If you want your health data erased after withdrawing without deleting the account[\s\S]+?within (one month)/,
  );
  expect(withdrawal.a).toContain('without deleting the account');
  expect(withdrawal.a).toContain('support@ryftlab.de');
  expect(withdrawal.a).toContain(`within ${period}`);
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
  const other = capture(
    policy,
    /anything else, (such as the journal, morning check-ins, the food diary or a connection's data), on request/,
  );
  expect(copy).toContain(held);
  expect(copy).toContain(other);
  expect(copy).toContain('heart-rate minutes outside sleep');
  expect(copy).toContain("RYFT Age's weekly values");
  expect(copy).toContain('on request');
  if (verb) expect(copy).toMatch(new RegExp(`ask support[^.]*before you ${verb}`));
});

it('German support names what the export holds and what is on request, as privacy §9 does', () => {
  const policy = section9('de');
  const held = capture(
    policy,
    /eine JSON-Datei mit (deinem Konto, deinen Tagen, Workouts und Trainingseinheiten sowie deinen manuellen Eingaben)/,
  );
  const other = capture(
    policy,
    /alles Weitere, (etwa das Tagebuch, Morgen-Check-ins, das Ernährungstagebuch oder Daten aus einer Verbindung), auf Anfrage/,
  );
  const copy = [...de.legal.steps.export.items, ...de.legal.steps.delete.items].join(' ');
  expect(copy).toContain(held);
  expect(copy).toContain(other);
  expect(copy).toContain('auf Anfrage');
  expect(copy).toContain('Herzfrequenzminuten außerhalb des Schlafs');
  expect(copy).toContain('RYFT-Age-Wochenwerte');
});

const policyText = (locale: 'en' | 'de') =>
  readFileSync(`content/legal/${locale}/privacy/${versions.at(-1)}.mdx`, 'utf8');

it('the cost answer and the site copy match privacy §4b: Plus is optional and free in the TestFlight beta', () => {
  const cost = faq('Does RYFT cost anything?').a;
  expect(cost).toMatch(/RYFT Plus is an optional subscription/);
  expect(cost).toMatch(/free[^.]*TestFlight|TestFlight[^.]*free/i);
  expect(JSON.stringify(en)).not.toMatch(/no subscription/i);
  const policy = policyText('en');
  expect(policy).toContain('A purchase you make in a TestFlight build is an Apple sandbox (test) purchase');
  expect(policy).toContain('It costs nothing, and during the beta it can unlock RYFT Plus');
  expect(policy).toContain('a TestFlight subscription renews about daily');
  expect(policy).toContain('Outside TestFlight, you buy and pay for RYFT Plus in Apple');
  const german = policyText('de');
  expect(german).toContain('Ein TestFlight-Abonnement verlängert sich etwa täglich');
  expect(german).toContain('Außerhalb von TestFlight kaufst und bezahlst du RYFT Plus');
});

it('the coaching section names the optional measurements and the two-cycle rule in both languages', () => {
  const english = policyText('en');
  const german = policyText('de');
  expect(english).not.toContain('feedback such as effort or digestive discomfort');
  expect(english).toContain('only when at least two cycles are tracked');
  expect(german).toContain('nur dann, wenn mindestens zwei Zyklen erfasst sind');
  for (const topic of [
    'sweat rate',
    'sweat sodium',
    'digestive discomfort',
    'resting metabolic rate',
    'disturbed your night',
  ]) {
    expect(english).toContain(topic);
  }
});

it.each([
  [
    'en',
    'marked the day as a fasting day',
    'zero calories and zero grams of carbohydrate',
    'only days you marked complete',
  ],
  [
    'de',
    'den Tag als Fastentag markiert',
    'null Kilokalorien und null Gramm Kohlenhydraten',
    'nur Tage, deren Tagebuch du als vollständig bestätigt hast',
  ],
] as const)(
  '%s privacy §4c distinguishes fasting from a complete diary',
  (locale, fasting, zero, complete) => {
    const coaching = capture(policyText(locale), /^## 4c\.[^\n]*\n([\s\S]+?)^## /m);
    for (const phrase of [fasting, zero, complete]) expect(coaching).toContain(phrase);
  },
);
