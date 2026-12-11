/** Display the site's wordmark in text supplied by legal archives and the app. */
export function brandText(text: string) {
  return text.replace(/\b(?:RYFT|Ryft)\b/g, 'ryft');
}
