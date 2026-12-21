// Validate the final HTML before granting either page its POST exception (web D45).
import { DomUtils, parseDocument } from 'htmlparser2';
import { SUBSCRIBE } from './csp.mjs';

export function checkForms(file, html, waitlist) {
  const locale = file === 'beta.html' ? 'en' : file === 'de/beta.html' ? 'de' : null;
  const enabled = waitlist && locale !== null;
  const fail = () => {
    throw new Error(`${file}: unexpected form or waitlist fields`);
  };
  const doc = parseDocument(html);
  const tags = (name) => DomUtils.getElementsByTagName(name, doc.children);
  const forms = tags('form');
  if (forms.length !== Number(enabled)) fail();
  // A submitter can override the method or destination even from outside the form.
  for (const name of ['button', 'input', 'textarea', 'select', 'fieldset', 'object']) {
    if (tags(name).some((tag) => Object.keys(tag.attribs).some((key) => key.startsWith('form')))) fail();
  }
  if (!enabled) return;
  const { action, method, enctype, target } = forms[0].attribs;
  if (
    action !== SUBSCRIBE ||
    method?.toLowerCase() !== 'post' ||
    target ||
    (enctype && enctype !== 'application/x-www-form-urlencoded')
  )
    fail();
  const inputs = DomUtils.getElementsByTagName('input', forms[0].children);
  const fields = new Map(inputs.map(({ attribs: a }) => [a.name, a]));
  if (
    fields.size !== inputs.length ||
    fields.size !== (fields.has('website') ? 4 : 3) ||
    fields.get('email')?.type !== 'email' ||
    fields.get('email').value ||
    fields.get('website')?.value ||
    inputs.some(({ attribs }) => 'disabled' in attribs) ||
    [...tags('button'), ...tags('textarea'), ...tags('select')].some((tag) => 'name' in tag.attribs)
  )
    fail();
  for (const [name, value] of [
    ['locale', locale],
    ['notice', 'wl-2026-12-21'],
  ]) {
    const field = fields.get(name);
    if (field?.type !== 'hidden' || field.value !== value) fail();
  }
}
