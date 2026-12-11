import { Fragment, type ReactNode } from 'react';

export const topics = [
  {
    id: 'sleep',
    name: 'Sleep',
    details: ['Sleep stages', 'Bedtime', 'Wake time'],
    text: 'Follow the rhythm of your night, from bedtime to waking.',
    icon: ['00110', '01100', '11100', '11110', '01111'],
  },
  {
    id: 'recovery',
    name: 'Recovery',
    details: ['Overnight', 'HRV', 'Resting pulse'],
    text: 'Compare overnight signals with your personal baseline.',
    icon: ['00100', '01110', '11011', '00100', '00100'],
  },
  {
    id: 'strain',
    name: 'Strain',
    details: ['Activity load', 'Effort', 'Rest intervals'],
    text: 'Explore how movement and effort build up over a day.',
    icon: ['00001', '00011', '00111', '01111', '11111'],
  },
  {
    id: 'workouts',
    name: 'Workouts',
    details: ['Session log', 'Sets', 'Repetitions'],
    text: 'Read a training session through its sets, reps and rest periods.',
    icon: ['01010', '11011', '11111', '11011', '01010'],
  },
  {
    id: 'nutrition',
    name: 'Nutrition',
    details: ['Meal journal', 'Meal timing', 'Food notes'],
    text: 'A journal concept for placing meals alongside training and sleep.',
    icon: ['00010', '00100', '11111', '01110', '00100'],
  },
] as const;
const scoreArtwork = {
  Readiness: { id: 'readiness', details: ['Recovery', 'Sleep'] },
  Recovery: topics[1],
  Strain: topics[2],
  Sleep: topics[0],
} as const;

function pixels(rows: readonly string[]) {
  return rows
    .flatMap((row, y) => [...row].map((cell, x) => (cell === '1' ? 'M' + x + ' ' + y + 'h1v1h-1z' : '')))
    .join('');
}
function noise(columns: number, rows: number, seed: number, target?: readonly string[]) {
  // Fixed frames ensure identical images for the build and every visitor.
  let state = seed;
  const draw = () => (state = (state * 16807) % 2147483647) / 2147483647;
  let path = '';
  for (let frame = 0; frame < 8; frame++)
    for (let y = 0; y < rows; y++)
      for (let x = 0; x < columns; x++) {
        const on = target && draw() < frame / 8 ? target[y]?.[x] === '1' : draw() < 0.48;
        if (on) path += 'M' + (x + frame * columns) + ' ' + y + 'h1v1h-1z';
      }
  return path;
}
const glyph = ['1110', '0001', '0110', '1010', '1001'];
export function Mark() {
  return (
    <svg className="ryft-mark" viewBox="0 0 4 5" aria-hidden="true" fill="currentColor">
      <path className="clean-ink" d={pixels(glyph)} />
      <path className="pixel-strip four-cells" d={noise(4, 5, 39, glyph)} />
    </svg>
  );
}
export function Lettering() {
  return (
    <span className="ryft-type" aria-hidden="true">
      {[...'ryft'].map((letter, i) => {
        const cols = i === 1 ? 4 : 3;
        return (
          <span key={letter} className="pixel-letter">
            <span className="clean-ink">{letter}</span>
            <svg viewBox={'0 0 ' + cols + ' 6'} preserveAspectRatio="none" fill="currentColor">
              <path
                className={'pixel-strip ' + (cols === 4 ? 'four-cells' : 'three-cells')}
                d={noise(cols, 6, 13 + i)}
              />
            </svg>
          </span>
        );
      })}
    </span>
  );
}
const tileWidth = 112;
const tileDepth = 45;
const pitch = 0.52;

function floorVertex(column: number, row: number) {
  const along = column * tileWidth;
  const across = row * tileDepth;
  return { x: along - across, y: 330 - (along + across) * pitch };
}

function footprint(x: number, y: number, width: number, depth: number) {
  return `M${x} ${y}l${width} ${-width * pitch} ${-depth} ${-depth * pitch} ${-width} ${width * pitch}Z`;
}

export function ArtDefinitions() {
  const tiles = [];
  // Paint order of the diagonal tiles in the approved illustration.
  const floorShades = [
    '11',
    '2150153',
    '601000202665',
    '01505012655115240',
    '0100560000416020510250',
    '061066100555410251215606510',
    '4226642005040040061150504501511',
    '006623063450410040011106055105',
    '50530610651211031011000010',
    '110330031000001500020',
    '45315601531405005',
    '15653010560',
    '2561100',
    '0',
  ].join('');
  let tileIndex = 0;
  for (let u = -10; u < 16; u++)
    for (let v = -26; v < 12; v++) {
      const { x, y } = floorVertex(u, v);
      if (x <= -140 || x >= 1550 || y <= -60 || y >= 650) continue;
      tiles.push(
        <path
          key={u + '/' + v}
          className={'tile-shade-' + floorShades[tileIndex++]}
          d={footprint(x, y, tileWidth, tileDepth)}
        />,
      );
    }
  const charts = [
    <path
      key="sleep"
      d="M2 12h13v13h14V7h18v13h16v10h15V14h18"
      fill="none"
      stroke="currentColor"
      strokeWidth="2.5"
    />,
    <path
      key="recovery"
      d="M0 22h19l5-8 7 14 8-26 8 33 7-14h14l4-7 6 8h19"
      fill="none"
      stroke="currentColor"
      strokeWidth="2.4"
    />,
    [5, 8, 7, 12, 16, 19, 17, 24, 27, 25, 32, 28].map((h, i) => (
      <rect key={i} x={i * 8} y={32 - h} width="5" height={h} />
    )),
    Array.from({ length: 18 }, (_, i) => (
      <rect
        key={i}
        x={(i % 6) * 16}
        y={Math.floor(i / 6) * 12}
        width="11"
        height="7"
        opacity={i % 3 ? 1 : 0.4}
      />
    )),
    <g key="nutrition" fill="none" stroke="currentColor" strokeWidth="2">
      <circle cx="25" cy="18" r="15" />
      <path d="M25 3v15l12 9M49 10h45m-45 9h30m-30 9h39" />
    </g>,
  ];
  return (
    <svg className="defs" aria-hidden="true">
      <defs>
        {topics.map((t, i) => (
          <Fragment key={t.id}>
            <path id={'motif-' + t.id} d={pixels(t.icon)} />
            <g id={'chart-' + t.id}>{charts[i]}</g>
          </Fragment>
        ))}
        <path id="motif-readiness" d={pixels(['00100', '10001', '01110', '11111', '00000'])} />
        <g id="chart-readiness" fill="none" stroke="currentColor" strokeWidth="2.4">
          <path d="M5 29h90M29 29a21 21 0 0 1 42 0M50 1v4M18 7l5 4M82 7l-5 4M10 19l7 2M90 19l-7 2" />
          <path d="M18 34h64" opacity=".55" />
        </g>
        <g id="atlas-ground" strokeWidth=".7">
          {tiles}
        </g>
        <pattern id="grid" width="100" height="52" patternUnits="userSpaceOnUse">
          <path d="M0 0L100 52M100 0L0 52" stroke="currentColor" opacity=".16" fill="none" />
        </pattern>
      </defs>
    </svg>
  );
}

type BoxPlacement = readonly [
  role: number,
  x: number,
  y: number,
  scale: number,
  w: number,
  d: number,
  h: number,
];
type AtlasPlacement = readonly [
  role: number,
  column: number,
  row: number,
  lengthInTiles: number,
  height: number,
];
const desktop: AtlasPlacement[] = [
  [2, 6, -9, 1, 58],
  [1, 3, -4, 1, 62],
  [3, 5, -12, 1, 36],
  [0, 2, -10, 2, 141],
];
const phone: AtlasPlacement[] = [
  [2, 4, -4, 1, 61],
  [1, 2, -3, 1, 65],
  [3, 3, -10, 1, 35],
  [0, 1, -10, 2, 141],
];
const feature: BoxPlacement[] = [
  [1, 60, 380, 1.1, 170, 42, 72],
  [2, 740, 146, 1.3, 172, 46, 74],
  [0, 389, 402, 1.62, 170, 45, 144],
];

const readinessLayout: BoxPlacement[] = [
  [1, 150, 378, 1, 148, 42, 72],
  [2, 694, 177, 1, 148, 42, 74],
  [0, 407, 402, 1.4, 192, 51, 144],
];

function BoxFaces({
  role,
  width: w,
  depth: d,
  height: h,
  artId,
  title,
  details,
}: {
  role: number;
  width: number;
  depth: number;
  height: number;
  artId: (typeof topics)[number]['id'] | 'readiness';
  title: string;
  details: readonly string[];
}) {
  return (
    <g className={'carton box-role-' + role}>
      <g transform={`matrix(1 ${pitch} 0 1 0 0)`}>
        <g className="wall">
          <rect x={-d} y={-h} width={d} height={h} fill="var(--side)" />
          {role === 0 && (
            <g transform={'translate(' + (-d + 6) + ' ' + (-h + 10) + ') scale(' + (d - 12) / 7 + ')'}>
              <rect width="7" height="7" className="icon-bg" />
              <use href={'#motif-' + artId} className="icon-face" transform="translate(1 1)" />
            </g>
          )}
        </g>
      </g>
      <g transform={`matrix(1 ${-pitch} 0 1 0 0)`}>
        <g className="wall">
          <rect y={-h} width={w} height={h} fill="var(--front)" />
          {role === 0 ? (
            <>
              <text x="12" y={-h + 24} className="box-kicker">
                <tspan className="signal-wordmark">ryft</tspan> / SIGNAL
              </text>
              <text x="12" y={-h + 59} className="box-heading">
                {title}
              </text>
              <svg
                x="12"
                y={-h + 70}
                width={w - 24}
                height={h - 81}
                viewBox="0 0 100 36"
                preserveAspectRatio="none"
              >
                <use className="chart-face" href={'#chart-' + artId} />
              </svg>
            </>
          ) : (
            <>
              <text x="8" y={-h + 16} className="box-kicker">
                {details[role - 1]}
              </text>
              {h < 45 ? (
                <path d={'M8 -10h' + w * 0.62 + 'm4 0h8'} stroke="currentColor" opacity=".6" />
              ) : (
                Array.from({ length: 8 }, (_, j) => (
                  <rect
                    key={j}
                    x={8 + (j * (w - 16)) / 8}
                    y="-18"
                    width={(w - 24) / 10}
                    height="8"
                    fill="currentColor"
                    opacity={0.35 + (j % 4) * 0.18}
                  />
                ))
              )}
            </>
          )}
        </g>
      </g>
      <g transform={'translate(0 ' + -h + ')'}>
        <g className={'lid lid-' + h}>
          <path d={footprint(0, 0, w, d)} fill="var(--top)" />
          {role === 0 && (
            <text transform="matrix(1 -.52 1 .52 -9 -7)" x="8">
              {title}
            </text>
          )}
        </g>
      </g>
    </g>
  );
}
function HoverBlock({
  width,
  depth,
  height,
  className = '',
  children,
}: {
  width: number;
  depth: number;
  height: number;
  className?: string;
  children: ReactNode;
}) {
  const farY = -width * pitch;
  const sideY = -depth * pitch;
  return (
    <g className={'hover-block ' + className}>
      <rect
        className="floor-shadow"
        transform={`matrix(1 ${-pitch} 1 ${pitch} 0 0)`}
        x="0"
        y={-depth}
        width={width}
        height={depth + height * 0.14}
      />
      {/* The resting silhouette keeps hover stable when the lifted faces move past the pointer. */}
      <path
        fill="transparent"
        d={`M0 0L${width} ${farY}v${-height}l${-depth} ${sideY}l${-width} ${-farY}v${height}Z`}
      />
      <g className="block-lift">{children}</g>
    </g>
  );
}

export function Scene({ mobile = false }: { mobile?: boolean }) {
  // Increasing ground y paints the nearest solid last, independently of topic or viewport.
  const placements = [...(mobile ? phone : desktop)].sort(
    (a, b) => floorVertex(a[1], a[2]).y - floorVertex(b[1], b[2]).y,
  );
  return (
    <svg
      className={'scene ' + (mobile ? 'scene-mobile' : 'scene-wide')}
      viewBox={mobile ? '0 0 520 412' : '0 0 1400 460'}
      aria-hidden="true"
    >
      <g transform={mobile ? 'translate(-230 -15) scale(.8)' : undefined}>
        <use href="#atlas-ground" />
        {placements.map(([role, column, row, tiles, height]) => {
          const { x, y } = floorVertex(column, row);
          const width = tiles * tileWidth;
          return (
            <g key={role} transform={`translate(${x} ${y})`}>
              <HoverBlock
                className={'atlas-block entry-role-' + role}
                width={width}
                depth={tileDepth}
                height={height}
              >
                {topics.map((topic) => (
                  <g key={topic.id} className={'topic-layer theme-' + topic.id} data-topic={topic.id}>
                    <BoxFaces
                      role={role}
                      width={width}
                      depth={tileDepth}
                      height={height}
                      artId={topic.id}
                      title={topic.name}
                      details={topic.details}
                    />
                  </g>
                ))}
              </HoverBlock>
            </g>
          );
        })}
      </g>
    </svg>
  );
}
type ScoreName = keyof typeof scoreArtwork;

export function ScoreArt({ names }: { names: readonly ScoreName[] }) {
  return (
    <svg
      className="feature-art"
      viewBox="0 0 960 470"
      preserveAspectRatio="xMidYMid slice"
      aria-hidden="true"
    >
      {names.map((name, i) => (
        <rect
          key={name}
          data-score-layer={i}
          className={'score-ground theme-' + scoreArtwork[name].id}
          width="960"
          height="470"
        />
      ))}
      <rect width="960" height="470" fill="url(#grid)" />
      {names.map((title, i) => {
        const artwork = scoreArtwork[title];
        const layout = title === 'Readiness' ? readinessLayout : feature;
        return (
          <g key={title} className={'score-solids theme-' + artwork.id} data-score-layer={i}>
            {layout.map(([role, x, y, scale, width, depth, height]) => (
              <g key={role} transform={`translate(${x} ${y}) scale(${scale})`}>
                <HoverBlock width={width} depth={depth} height={height}>
                  <BoxFaces
                    role={role}
                    width={width}
                    depth={depth}
                    height={height}
                    artId={artwork.id}
                    title={title}
                    details={artwork.details}
                  />
                </HoverBlock>
              </g>
            ))}
          </g>
        );
      })}
    </svg>
  );
}
export function Ribbon() {
  return (
    <svg className="ribbon scroll-in" viewBox="0 0 1200 140" aria-hidden="true">
      {Array.from({ length: 34 }, (_, i) => {
        const t = i / 33,
          w = 8 + 17 * (1 - Math.cos(Math.PI * t)),
          h = 37 - 18 * t,
          lean = 22 * Math.sin(1.7 * Math.PI * t);
        return (
          <g
            key={i}
            transform={'translate(' + (20 + i * 35.1) + ' ' + (73 + 14 * Math.sin(2 * Math.PI * t)) + ')'}
          >
            <g className="ribbon-fin">
              <path
                d={
                  'M' +
                  -w / 2 +
                  ' ' +
                  h +
                  'l' +
                  lean +
                  ' ' +
                  -2 * h +
                  'h' +
                  w +
                  'l' +
                  -lean +
                  ' ' +
                  2 * h +
                  'z'
                }
                fill="var(--fin)"
              />
              <path
                d={'M' + w / 2 + ' ' + h + 'l' + lean + ' ' + -2 * h + ' 7 -4 ' + -lean + ' ' + 2 * h + 'z'}
                fill="var(--fin-edge)"
              />
              <path d={'M' + (-w / 2 + lean) + ' ' + -h + 'l7 -4h' + w + 'l-7 4z'} fill="var(--fin-cap)" />
            </g>
          </g>
        );
      })}
    </svg>
  );
}
