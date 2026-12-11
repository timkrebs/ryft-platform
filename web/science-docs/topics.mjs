// Article IDs match the section anchors in content/science/en.mdx.
export const guides = [
  {
    id: 'sources',
    group: 'Foundations',
    title: 'Data sources',
    color: 'blue',
    lead: 'How ryft chooses a reading when more than one device records the same part of your day.',
    context:
      'If you wear a watch and carry an iPhone, a walk can appear in both streams. ryft selects a source for each hour. This lets the phone fill a gap while the watch is charging without counting the same walk twice.',
    question: 'Why is a score missing?',
    answer:
      'Recording time in bed can produce an estimated Sleep value. Recovery needs at least one usable input. Check what your device actually wrote to Apple Health, including whether it recorded heart rate overnight.',
    terms: 'Apple Health, devices, duplicate readings, missing data, wearables',
  },
  {
    id: 'baselines',
    group: 'Foundations',
    title: 'Personal baselines',
    color: 'lilac',
    lead: 'The reference range ryft builds from your own recent nights.',
    context:
      'Two people can record the same overnight heart rate and see different Recovery results. The comparison depends on each person’s recent average and how much their readings typically vary.',
    question: 'What does “calibrating” mean?',
    answer:
      'During the first few nights there is little history from which to estimate your usual variation. ryft temporarily uses typical spreads. As more readings arrive, your own history supplies that context.',
    terms: 'Calibration, baseline, z-score, heart rate variability, HRV',
  },
  {
    id: 'readiness',
    group: 'Daily scores',
    title: 'Readiness',
    color: 'lilac',
    lead: 'How overnight recovery, sleep and yesterday’s load shape the number at the top of Today.',
    context:
      'Start here when the morning headline differs from Recovery. Readiness also considers measured sleep performance and, under specific conditions, the previous day’s strain.',
    question: 'Does a hard workout always lower Readiness?',
    answer:
      'No. The load penalty requires both high strain yesterday and low recovery today. The formula below shows where it begins and how it grows.',
    terms: 'Morning score, balanced, depleted, overreach',
  },
  {
    id: 'recovery',
    group: 'Daily scores',
    title: 'Recovery',
    color: 'mint',
    lead: 'How last night’s signals compare with the patterns your body usually shows.',
    context:
      'Look at which signals contributed before comparing two mornings. A night without a usable HRV reading can still have a Recovery score because the available inputs share the weight.',
    question: 'Does a missing reading count as zero?',
    answer:
      'No. Its weight drops out. A change in the set of available inputs can therefore matter when comparing scores from two nights.',
    terms: 'HRV, resting pulse, respiration, overnight signals',
  },
  {
    id: 'strain',
    group: 'Daily scores',
    title: 'Strain',
    color: 'sand',
    lead: 'How heart-rate reserve and logged strength work contribute to daily load.',
    context:
      'A steady run and a lifting session leave different records. ryft integrates cardiovascular load over time and adds muscular load from completed sets before mapping the total to the daily scale.',
    question: 'Why are the last points harder to gain?',
    answer:
      'The daily scale compresses accumulated load. The same extra effort moves the score less near the top than it does near the bottom.',
    terms: 'Heart-rate reserve, HRR, TRIMP, workouts, sets, e1RM',
  },
  {
    id: 'sleep',
    group: 'Daily scores',
    title: 'Sleep',
    color: 'blue',
    lead: 'How ryft finds your main night, estimates sleep need and accounts for naps.',
    context:
      'Duration and performance answer different questions. Duration describes how much sleep was recorded. Performance compares that amount with the estimated need for that night.',
    question: 'Can two nights of the same length score differently?',
    answer:
      'Yes. Yesterday’s strain, sleep debt and naps can change your estimated need. Sleep quality also uses efficiency and the share of deep and REM sleep.',
    terms: 'Sleep need, naps, efficiency, restorative sleep, REM, consistency',
  },
  {
    id: 'journal',
    group: 'Interpretation',
    title: 'Journal insights',
    color: 'sand',
    lead: 'How a logged habit is compared with the following morning.',
    context:
      'For a habit such as late coffee, ryft groups mornings by what you logged the day before. It compares your own groups and reports the uncertainty around the difference.',
    question: 'Does an observed difference explain the cause?',
    answer:
      'No. Travel, training or a later bedtime can coincide with the habit. Read the result as a pattern worth exploring.',
    terms: 'Habits, association, bootstrap, uncertainty, morning after',
  },
  {
    id: 'limitations',
    group: 'Interpretation',
    title: 'Limits of the scores',
    color: 'sand',
    lead: 'What sensor coverage, device changes and delayed sync can mean for a result.',
    context:
      'When an unexpected number appears, first check whether your device recorded a full night and whether all readings have synced. These details can change what the model sees.',
    question: 'What happens after changing devices?',
    answer:
      'Two devices can estimate the same signal differently. Your baseline still includes readings from the earlier device until newer nights gradually replace them.',
    terms: 'Sensor accuracy, missing readings, estimates, device changes',
  },
  {
    id: 'versions',
    group: 'Reference',
    title: 'Model versions',
    color: 'blue',
    lead: 'How to identify the scoring method behind a stored result.',
    context:
      'A version ties a score to a particular set of rules. Use it when comparing an explanation here with a score shown in the app.',
    question: 'Why can a historical score change?',
    answer:
      'After model 2026.12.3 is deployed, a separate one-off job rescores the last 455 days for accounts with current consent to health-data processing. Each score keeps its original model version until the job reaches that day. Older days are outside its range and keep their stored version. When comparing scores from different days, compare the stored model versions first.',
    terms: 'Changelog, model version, history, rescoring',
  },
];
