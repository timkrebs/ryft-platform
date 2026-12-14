import temml from 'temml';

// Every option is spelled out, so the safe ones stay set when temml's defaults change.
// trust: false refuses the commands that write arbitrary attributes (\class, \id, \style, \data,
// \includegraphics); strict: true also refuses the commands outside standard LaTeX. \label,
// \tag and \ref remain: they write sanitised ids and in-page #links only.
const options = Object.freeze({
  displayMode: true,
  annotate: true,
  throwOnError: true,
  trust: false,
  strict: true,
});

/**
 * Native MathML for the science page and the documentation export. The stylesheet supplies
 * the display rules so both sites can keep their strict content policy.
 *
 * Build time only, repository content only: the result is inserted unescaped, so `tex` is a
 * string literal of a content file (`<Formula tex={String.raw`…`} />`). Never pass request,
 * user or API data. `tests/formula.test.ts` pins the options and the callers.
 *
 * @param {string} tex
 * @returns {string}
 */
export function renderFormula(tex) {
  if (typeof tex !== 'string') throw new TypeError('renderFormula takes a TeX string');
  return temml.renderToString(tex, options).replace(/\s+style="[^"]*"/g, '');
}
