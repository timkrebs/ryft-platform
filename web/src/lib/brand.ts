/** Display the site's wordmark in public copy. */
export function brandText(text: string) {
  return text.replace(/\b(?:RYFT|Ryft)\b/g, 'ryft');
}
