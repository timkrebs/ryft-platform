// What the landing page takes from the site's strings (web D33 step 4): plain TypeScript, so a test can read it.

/** The name in capitals (web D33): the site's strings still say "ryft" until the switch. */
export const brand = (text: string) => text.replace(/\bryft\b/g, 'RYFT');

/** The five questions of the drawn FAQ, as the site's own list (`home.faq.items`) words them. */
export const FAQ_QUESTIONS = [
  'Which devices work?',
  'Does RYFT cost anything?',
  'Is RYFT a medical device?',
  'Where is my data?',
  'How long does RYFT need to learn my baseline?',
];
