// The main site and the separately hosted science guide use the same local files. The tab icons are the R
// monogram (scripts/lib/monogram.mjs); favicon.ico isn't linked: browsers ask for /favicon.ico on their own.
export const favicons = [16, 32, 48].map((size) => ({ name: `favicon-${size}.png`, size }));
export const svgIcon = { name: 'favicon.svg' };
export const icoIcon = { name: 'favicon.ico' };
export const touchIcon = { name: 'apple-touch-icon.png', size: 180 };
export const installIcons = ['icon-192.png', 'icon-512.png', 'icon-maskable-512.png'];

/** Every icon file in public/, in the order their hashes make the `?v=` (scripts/lib/monogram.mjs). */
export const versionedIcons = [
  svgIcon.name,
  ...favicons.map(({ name }) => name),
  icoIcon.name,
  touchIcon.name,
  ...installIcons,
];

/** @param {string} version The icon files' version, recorded by npm run icons (config/app-icon.json). */
export function iconVersion(version) {
  return '?v=' + version.slice(0, 12);
}

/** @param {string} version */
export function browserIcons(version) {
  const query = iconVersion(version);
  const png = ({ name, size }) => ({
    url: '/' + name + query,
    sizes: `${size}x${size}`,
    type: 'image/png',
  });
  const svg = { url: '/' + svgIcon.name + query, sizes: 'any', type: 'image/svg+xml' };
  return { icon: [...favicons.map(png), svg], apple: [png(touchIcon)] };
}
