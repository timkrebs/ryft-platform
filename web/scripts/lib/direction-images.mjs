// The app pictures of the Direction landing page (web D33 step 4): which exports become which files, and at
// which widths. Shared by scripts/direction-images.mjs (which writes them) and tests/direction-landing.test.ts
// (which holds src/components/direction/Picture.tsx's PICTURES to the same numbers).
//
// The widths follow the drawn sizes. The phone pictures are drawn 330 wide at 1440 and about 300 wide on the
// phone layout: the widths are 1x, 2x and 3x of 330 (the sources are 1205 wide, so nothing is upscaled). The
// Train card is drawn 365 wide on desktop and about 280 on the phone layout: 280, 365 and the 2x of 365.
export const SOURCE_DIR = 'docs/work/2026-12-15-direction-web/images';
export const OUT_DIR = 'public/direction';

export const IMAGES = [
  { id: 'today', source: 'app-today@3x.png', widths: [330, 660, 990] },
  { id: 'sleep', source: 'app-sleep@3x.png', widths: [330, 660, 990] },
  { id: 'health', source: 'app-health@3x.png', widths: [330, 660, 990] },
  { id: 'train-card', source: 'app-train-card@3x.png', widths: [280, 365, 730] },
];
