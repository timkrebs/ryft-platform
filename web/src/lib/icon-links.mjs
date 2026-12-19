// The main site and the separately hosted science guide use the same local PNGs.
export const favicons = [16, 32, 48].map((size) => ({ name: `favicon-${size}.png`, size }));
export const touchIcon = { name: 'apple-touch-icon.png', size: 180 };

/** @param {string} sha256 Hash of the default iOS icon, recorded by npm run icons. */
export function iconVersion(sha256) {
  return '?v=' + sha256.slice(0, 12);
}

/** @param {string} sha256 */
export function browserIcons(sha256) {
  const version = iconVersion(sha256);
  const png = ({ name, size }) => ({
    url: '/' + name + version,
    sizes: `${size}x${size}`,
    type: 'image/png',
  });
  return { icon: favicons.map(png), apple: [png(touchIcon)] };
}
