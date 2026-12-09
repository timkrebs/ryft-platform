import temml from 'temml';

// Native MathML for the science page and the documentation export. The stylesheet
// supplies the display rules so both sites can keep their strict content policy.
export function renderFormula(tex) {
  return temml
    .renderToString(tex, { displayMode: true, annotate: true, throwOnError: true })
    .replace(/\s+style="[^"]*"/g, '');
}
