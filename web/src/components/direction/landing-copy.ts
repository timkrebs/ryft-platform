import { messages, ownPath, type Locale } from '@/lib/i18n';
import { WAITLIST_OPEN } from '@/lib/site';
import { brand } from './copy';

const en = messages('en');
const de = messages('de');

export function betaCopy(open: boolean, locale: Locale = 'en') {
  const t = messages(locale);
  if (WAITLIST_OPEN && !open) {
    const { action, lead } = t.beta.waitlist;
    return {
      href: ownPath(locale, '/beta#waitlist'),
      hero: action,
      card: action,
      label: t.landing.betaOpens,
      lead,
    };
  }
  const hero =
    locale === 'en'
      ? open
        ? en.direction.join
        : en.landing.betaDetails
      : open
        ? 'Beta beitreten'
        : 'Beta-Infos';
  return {
    href: ownPath(locale, '/beta'),
    hero,
    card: open ? brand(t.beta.join.title) : hero,
    label: open ? t.beta.title : t.landing.betaOpens,
    lead: open
      ? brand(t.beta.lead)
      : locale === 'en'
        ? en.landing.betaLeadSoon
        : 'Die Beta über TestFlight ist kostenlos. Zurzeit kannst du nur mit Einladung teilnehmen. Die Plätze sind begrenzt.',
  };
}

const privacy = en.home.privacy.items;
export const landingCopy = {
  en: {
    headline: ['How hard', 'today?'],
    track: 'A day with RYFT',
    chapters: ['Morning', 'Journal', 'Workout', 'Sleep'],
    dawn: 'A runner on a bend in the road in the first light of day.',
    invitation: 'Your next morning.',
    intro: 'See how well you recovered overnight and how hard to train today with RYFT for iPhone.',
    action: 'Explore the scores',
    runner: 'A runner’s stride and shadow crossing a patch of sunlight.',
    previewCaption: 'Design preview · Sample data',
    todayAlt: 'RYFT Today on iPhone with a morning briefing, 82% Recovery, 91% Sleep and HRV of 68 ms.',
    how: 'First, last night.',
    stages: ['Awake', 'REM', 'Light', 'Deep'],
    duration: '7h 32m',
    after: 'Strain after your run and lifts',
    target: 'Target 12.2–16.2',
    week: 'vs. 7 days',
    bedBy: 'Bed by 22:50',
    share: '91%',
    need: 'of your sleep need.',
    needLabel: 'Sleep need',
    needed: '8h 17m',
    shortfall: '45 minutes short.',
    groups: ['With caffeine', 'Without caffeine'],
    days: '5 days',
    compare: 'RYFT averages the Recovery scores in each group. A difference alone can’t tell you the cause.',
    sample: 'Sample data',
    howBody:
      'RYFT compares sleep and heart rate from Apple Health with your usual range. See what shaped your recovery before your workout.',
    choose: 'Explore a sample day',
    scores: {
      recovery: [
        'Recovery',
        '82%',
        'Your heart rate variability (HRV) rose to 68 ms, 9% above your weekly average. A lower resting heart rate also helped lift your Recovery.',
      ],
      strain: [
        'Strain',
        '12.4',
        'Strain measures effort on a scale of 0–21. Your Recovery in the morning helps set the target range for the day.',
      ],
      sleep: [
        'Sleep',
        '91%',
        'Your sleep need changes from day to day. Yesterday’s effort and missed sleep can raise it. A nap yesterday can bring it down.',
      ],
    },
    formula: 'See the calculation',
    wellness: brand(en.home.scores.disclaimer),
    strength: 'One more rep.',
    lift: 'Check what you lifted last time. Log weight and reps for each set, then start the rest timer. Your muscles’ work counts toward Strain, too.',
    hands: 'A lifter tightens a wrist wrap beside a dumbbell.',
    bench: en.landing.alt.train,
    night: 'The day ends here.',
    rest: 'The next morning, see how much of the night you spent asleep and how that compares with the sleep you needed.',
    room: 'A narrow shaft of sunlight falls across the bedding.',
    journal: 'Coffee or no coffee?',
    patterns:
      'Log days with and without caffeine. RYFT compares your Recovery the next morning once you have at least 5 days in each group.',
    walk: 'A person walking past a tree in long afternoon shadows.',
    science: 'Behind the 82%.',
    inputs: en.home.scores.items.recovery.inputs.map(([name]) => name),
    weights: 'Weights with all four signals',
    missing: 'A missing signal drops out. The remaining weights are scaled to total 100%.',
    setup: 'Your first night.',
    steps: [
      'Pair a watch or ring that writes heart rate and sleep to Apple Health.',
      'Connect RYFT on your iPhone and choose what to share.',
      'Wear your device overnight. Check Today in the morning.',
    ],
    faq: 'Before you start.',
    questions: [
      [
        'Can I train without a watch?',
        'Yes. Log a strength workout in RYFT and your sets count toward Strain. For overnight Recovery, use a watch or ring.',
      ],
      [
        'When does RYFT learn my baseline?',
        'Full calibration takes at least 7 nights with HRV and 7 days with a measured resting heart rate in the last 30 days. You may see a Recovery score sooner.',
      ],
      [
        'What does the beta cost?',
        'The beta is free. Your scores, your history and the export of your data stay free after the beta too. If RYFT Plus comes later, it adds features; it never takes away what you already have.',
      ],
    ],
    privacy: en.home.redesign.privacyTitle,
    privacyItems: [privacy[0], { title: privacy[3].title, body: en.landing.privacyExport }, privacy[2]],
    policy: en.home.privacy.link,
  },
  de: {
    headline: ['Wie viel geht', 'heute?'],
    track: 'Ein Tag mit RYFT',
    chapters: ['Morgen', 'Journal', 'Workout', 'Schlaf'],
    dawn: 'Eine Person läuft im ersten Morgenlicht durch eine Kurve.',
    invitation: 'Dein nächster Morgen.',
    intro:
      'RYFT zeigt dir auf dem iPhone, wie gut du erholt bist und wie intensiv du heute trainieren kannst.',
    action: 'Werte erkunden',
    runner: 'Laufschuhe und ein langer Schatten im Sonnenlicht.',
    previewCaption: 'Designvorschau · Beispieldaten',
    todayAlt:
      'Die englische Heute-Ansicht von RYFT auf dem iPhone mit Morgen-Briefing, 82 % Erholung, 91 % Schlaf und einer HRV von 68 ms.',
    how: 'Wie war deine Nacht?',
    stages: ['Wach', 'REM', 'Leicht', 'Tief'],
    duration: '7 Std. 32 Min.',
    after: 'Belastung nach Lauf und Krafttraining',
    target: 'Ziel 12,2–16,2',
    week: 'im 7-Tage-Vergleich',
    bedBy: 'Bis 22:50 ins Bett',
    share: '91 %',
    need: 'deines Schlafbedarfs.',
    needLabel: 'Schlafbedarf',
    needed: '8 Std. 17 Min.',
    shortfall: '45 Minuten fehlen.',
    groups: ['Mit Koffein', 'Ohne Koffein'],
    days: '5 Tage',
    compare:
      'Pro Gruppe zählt der Mittelwert der Erholungswerte. Ein Unterschied allein erklärt noch nicht die Ursache.',
    sample: 'Beispieldaten',
    howBody:
      'RYFT vergleicht Schlaf und Puls aus Apple Health mit deinen üblichen Werten. So kannst du deine Erholung vor dem Workout einschätzen.',
    choose: 'Werte für einen Beispieltag',
    scores: {
      recovery: [
        'Erholung',
        '82%',
        'Deine Herzfrequenzvariabilität (HRV) lag bei 68 ms und damit 9 % über deinem Wochenschnitt. Auch dein niedrigerer Ruhepuls hat zur besseren Erholung beigetragen.',
      ],
      strain: [
        'Belastung',
        '12,4',
        'RYFT misst deine Belastung auf einer Skala von 0 bis 21. Deine Erholung am Morgen fließt in den Zielbereich für den Tag ein.',
      ],
      sleep: [
        'Schlaf',
        '91%',
        'Dein Schlafbedarf ändert sich täglich. Die Belastung vom Vortag und fehlender Schlaf können ihn erhöhen. Ein Nickerchen am Vortag kann ihn senken.',
      ],
    },
    formula: 'Berechnung ansehen (Englisch)',
    wellness: brand(de.beta.wellness),
    strength: 'Noch eine Wiederholung.',
    lift: 'Sieh nach, wie viel du zuletzt gestemmt hast. Trag Gewicht und Wiederholungen für jeden Satz ein und starte den Pausentimer. Auch Muskelarbeit zählt zur Belastung.',
    hands: 'Hände ziehen neben einer Hantel eine Bandage fest.',
    bench:
      'Beispiel für Bankdrücken in RYFT. Zwei von vier Sätzen mit je acht Wiederholungen und 60 kg sind geschafft.',
    night: 'Der Tag klingt aus.',
    rest: 'Am nächsten Morgen siehst du, wie lange du tatsächlich geschlafen hast und wie viel Schlaf du gebraucht hast.',
    room: 'Ein schmaler Sonnenstrahl fällt auf die Bettdecke.',
    journal: 'Heute mit Koffein?',
    patterns:
      'RYFT vergleicht deine Erholung am nächsten Morgen. Dafür brauchst du mindestens fünf Tage mit und fünf ohne Koffein.',
    walk: 'Eine Person geht am Nachmittag durch den Schatten eines Baums.',
    science: 'Woher kommen die 82 %?',
    inputs: ['Herzfrequenzvariabilität', 'Ruhepuls', 'Anteil am Schlafbedarf', 'Atemfrequenz'],
    weights: 'Gewichtung bei vier Signalen',
    missing: 'Fehlt ein Signal, werden die übrigen Gewichte proportional auf 100 % umgerechnet.',
    setup: 'Deine erste Nacht.',
    steps: [
      'Richte deine Uhr oder deinen Ring so ein, dass Herzfrequenz und Schlaf in Apple Health ankommen.',
      'Verbinde RYFT auf deinem iPhone mit Apple Health und wähle aus, was du teilen möchtest.',
      'Trag deine Uhr oder deinen Ring über Nacht. Schau morgens unter „Heute“ nach.',
    ],
    faq: 'Häufige Fragen',
    questions: [
      [
        'Kann ich ohne Uhr trainieren?',
        'Ja. Wenn du ein Krafttraining in RYFT einträgst, zählen deine Sätze zur Belastung. Für die Erholung über Nacht brauchst du eine Uhr oder einen Ring.',
      ],
      [
        'Ab wann kennt RYFT meine üblichen Werte?',
        'Für die vollständige Kalibrierung braucht RYFT in den letzten 30 Tagen mindestens 7 Nächte mit HRV und 7 Tage mit gemessenem Ruhepuls. Einen Erholungswert kannst du schon vorher sehen.',
      ],
      [
        'Was kostet die Beta?',
        'Die Beta ist kostenlos. Deine Werte, dein Verlauf und der Export deiner Daten bleiben auch nach der Beta kostenlos. Wenn später RYFT Plus kommt, kommen Funktionen dazu; was du schon hast, bleibt.',
      ],
    ],
    privacy: de.beta.privacyLink,
    privacyItems: [{ title: '', body: de.beta.privacy }],
    policy: de.beta.privacyLink,
  },
} as const;
export type LandingCopy = (typeof landingCopy)[Locale];
