// Three printed signal strips on an isometric sampling grid.
export function signalFigure() {
  const traces = [
    { x: 62, y: 109, top: 'blue', label: 'SLEEP', path: 'M12 30h14v-8h20v7h20v-14h17v6h18' },
    { x: 204, y: 76, top: 'mint', label: 'RECOVERY', path: 'M12 30h16l6-6 7 11 8-24 8 19 6-4h30' },
    { x: 343, y: 107, top: 'sand', label: 'STRAIN', path: 'M12 32h10v-4h14v-5h12v-5h14v-5h17v-6h14' },
  ];
  const block = ({ x, y, top, label, path }) => `<g transform="translate(${x} ${y})">
    <g transform="matrix(.92 -.4 0 1 0 0)"><rect class="face" width="114" height="48"/>
    <path d="${path}" fill="none" stroke="white" stroke-width="2"/></g>
    <path class="side ${top}" d="M0 0 -18 -11v48L0 48Z"/>
    <g transform="matrix(.92 -.4 .9 .55 -18 -11)"><rect class="${top}" width="114" height="20"/>
    <text x="8" y="14">${label}</text></g></g>`;
  return `<svg class="signal-figure"  aria-hidden="true">
  <defs><pattern id="grid" width="84" height="42" patternUnits="userSpaceOnUse"><path d="M-42 21 0 0 84 42 126 21M-42 21 0 42 84 0 126 21" fill="none" stroke="var(--line)" stroke-width=".8"/></pattern></defs>
  <rect width="100%" height="100%" fill="url(#grid)"/><svg width="100%" height="100%" viewBox="0 0 497 167">${[traces[1], traces[0], traces[2]].map(block).join('')}</svg></svg>`;
}
