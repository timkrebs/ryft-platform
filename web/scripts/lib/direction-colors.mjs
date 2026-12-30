// The app's Direction colours (web D33, D34), read from the one file that spells them as literals:
// Ryft/Direction/Design/DirectionColor.swift, `enum DirectionColorToken` (its `case` list and the
// `var hex: UInt32` switch, `case .volt: 0xD1FA38`). The app keeps no colour set for them, so
// scripts/tokens.mjs (Assets.xcassets) doesn't see them yet; step 2b of D33 makes them tokens with
// this parser. Until then scripts/icons.mjs checks the app icon's tile against it (D34).
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { appDir } from './app-icon.mjs';

/** The file, relative to the app. */
export const DIRECTION_COLOR_FILE = 'Ryft/Direction/Design/DirectionColor.swift';

/**
 * `{ cloud: '#f2f2f4', …, volt: '#d1fa38', … }` in the declaration's order, lower-case hex. Throws when
 * the enum, its case list or its hex switch can't be read, or when the two disagree: a token the
 * patterns skip would otherwise go missing silently.
 * @param {string} swift the file's text
 */
export function parseDirectionColors(swift) {
  const block = /enum DirectionColorToken\b[^{]*\{([\s\S]*?)\n\}/.exec(swift)?.[1];
  if (!block) throw new Error('direction-colors: enum DirectionColorToken not found');
  const declared = /^\s*case (\w+(?:,\s*\w+)*)\s*$/m.exec(block)?.[1].split(/,\s*/);
  if (!declared?.length) throw new Error('direction-colors: DirectionColorToken has no case list');
  const hexBlock = /var hex: UInt32 \{([\s\S]*?)\n {4}\}/.exec(block)?.[1];
  if (!hexBlock) throw new Error('direction-colors: DirectionColorToken.hex not found');
  const values = {};
  for (const [, name, hex] of hexBlock.matchAll(/case \.(\w+): 0x([0-9A-Fa-f]{6})\b/g)) {
    values[name] = `#${hex.toLowerCase()}`;
  }
  const names = new Set([...declared, ...Object.keys(values)]);
  for (const name of names) {
    if (!declared.includes(name) || !(name in values)) {
      throw new Error(`direction-colors: ${name} is not declared with a six-digit hex value`);
    }
  }
  return Object.fromEntries(declared.map((name) => [name, values[name]]));
}

/** The app's Direction colours, from the app appDir() finds (`--app`, RYFT_APP_DIR, ../../app). */
export function directionColors(app = appDir()) {
  const file = join(app, DIRECTION_COLOR_FILE);
  if (!existsSync(file)) throw new Error(`direction-colors: ${file} not found (set RYFT_APP_DIR).`);
  return parseDirectionColors(readFileSync(file, 'utf8'));
}

/** The app's launch mark uses two named colours outside the UI token enum. */
export function iconColors(app = appDir()) {
  const read = (file, pattern) => {
    const hex = pattern.exec(readFileSync(join(app, file), 'utf8'))?.[1];
    if (!hex) throw new Error('icon colour missing from ' + file);
    return '#' + hex.toLowerCase();
  };
  return {
    d3Ink: read(DIRECTION_COLOR_FILE, /static let d3Ink = color\(hex: 0x([0-9a-f]{6})\)/i),
    warmWhite: read(
      'Ryft/Direction/Design/DirectionReveal.swift',
      /static let warmWhite = DirectionColor\.color\(hex: 0x([0-9a-f]{6})\)/i,
    ),
  };
}
