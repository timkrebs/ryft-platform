import { chromium, expect, test, type Browser, type Page } from '@playwright/test';

// Frame times through the morning stage (web D33), for the pull request: a measurement, not a guard, so CI skips
// it. Two ways through the runner in Chromium (4x CPU throttle, with a trace of the main thread's style, layout
// and paint): a stepped wheel (100 px notches, 120 ms apart) and one smooth scroll. Prints one JSON line per run,
// prefixed "scroll-moment-perf", and one "scroll-moment-stage" line (pinned or static) per size.
// Not WebKit: the marketing CSP's upgrade-insecure-requests makes WebKit fetch the emulator's
// http://localhost stylesheets over https, so it renders the page unstyled (Chromium exempts localhost). WebKit
// numbers need the https site.
test.skip(!!process.env.CI, 'A measurement for the pull request, not a guard.');
test.skip(({ browserName }) => browserName !== 'chromium', 'Launches its own browser.');
test.skip(({ isMobile }) => isMobile, 'Viewports are set explicitly.');
test.setTimeout(240_000);

const sizes = [
  [1440, 900],
  [390, 844],
] as const;

type Frames = { n: number; p50: number; p95: number; max: number; over20: number; over34: number };

function stats(times: number[]): Frames {
  const gaps = times.slice(1).map((t, i) => t - times[i]!);
  const sorted = [...gaps].sort((a, b) => a - b);
  const at = (q: number) => sorted[Math.min(sorted.length - 1, Math.floor(q * sorted.length))] ?? 0;
  const round = (n: number) => Math.round(n * 10) / 10;
  return {
    n: gaps.length,
    p50: round(at(0.5)),
    p95: round(at(0.95)),
    max: round(sorted.at(-1) ?? 0),
    over20: gaps.filter((g) => g > 20).length,
    over34: gaps.filter((g) => g > 34).length,
  };
}

async function runner(page: Page) {
  return page.evaluate(() => {
    const rect = document.querySelector('.dl-runner')!.getBoundingClientRect();
    return { top: rect.top + window.scrollY, bottom: rect.bottom + window.scrollY, view: window.innerHeight };
  });
}

async function startFrames(page: Page) {
  await page.evaluate(() => {
    const w = window as unknown as { frames_: number[]; stop_: boolean };
    w.frames_ = [];
    w.stop_ = false;
    const tick = (t: number) => {
      w.frames_.push(t);
      if (!w.stop_) requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  });
}

async function stopFrames(page: Page) {
  return page.evaluate(() => {
    const w = window as unknown as { frames_: number[]; stop_: boolean };
    w.stop_ = true;
    return w.frames_;
  });
}

async function jump(page: Page, y: number) {
  await page.evaluate(async (top) => {
    window.scrollTo({ top, behavior: 'instant' });
    for (let i = 0; i < 3; i++) await new Promise((done) => requestAnimationFrame(done));
  }, y);
}

async function wheel(page: Page, from: number, to: number) {
  await jump(page, from);
  await page.mouse.move(200, 400);
  await startFrames(page);
  for (let y = from; y < to; y += 100) {
    await page.mouse.wheel(0, 100);
    await page.waitForTimeout(120);
  }
  return stats(await stopFrames(page));
}

async function smooth(page: Page, from: number, to: number) {
  await jump(page, from);
  await startFrames(page);
  await page.evaluate(async (top) => {
    window.scrollTo({ top, behavior: 'smooth' });
    let last = -1;
    let still = 0;
    while (still < 10) {
      await new Promise((done) => requestAnimationFrame(done));
      still = window.scrollY === last ? still + 1 : 0;
      last = window.scrollY;
    }
  }, to);
  return stats(await stopFrames(page));
}

const MAIN = ['UpdateLayoutTree', 'Layout', 'PrePaint', 'Paint', 'Layerize', 'Commit'];

/** Main-thread milliseconds per event name in a Chromium trace, for the renderer's main thread. */
function mainThread(trace: Buffer) {
  const events = (JSON.parse(trace.toString()) as { traceEvents: Record<string, unknown>[] }).traceEvents;
  const main = events.find(
    (e) => e.name === 'thread_name' && (e.args as { name?: string })?.name === 'CrRendererMain',
  );
  const ms: Record<string, number> = {};
  let paints = 0;
  for (const e of events) {
    if (!main || e.tid !== main.tid || e.pid !== main.pid || e.ph !== 'X') continue;
    const name = e.name as string;
    if (!MAIN.includes(name)) continue;
    ms[name] = (ms[name] ?? 0) + ((e.dur as number) ?? 0) / 1000;
    if (name === 'Paint') paints++;
  }
  for (const k of Object.keys(ms)) ms[k] = Math.round(ms[k]! * 10) / 10;
  return { ms, paints };
}

async function measure(browser: Browser, baseURL: string) {
  for (const [width, height] of sizes) {
    const context = await browser.newContext({ viewport: { width, height }, reducedMotion: 'no-preference' });
    const page = await context.newPage();
    await page.goto(new URL('/', baseURL).href);
    await expect(page.locator('.dl-runner')).toHaveCount(1);
    const { top, bottom, view } = await runner(page);
    const stage = await page.evaluate(() => {
      const morning = document.querySelector('.dl-morning')!;
      return {
        position: getComputedStyle(morning).position,
        run: getComputedStyle(document.querySelector('.dl-how')!).getPropertyValue('--dl-run'),
      };
    });
    console.log('scroll-moment-stage ' + JSON.stringify({ width, ...stage }));
    const from = Math.max(0, top - view);
    const to = bottom;
    const cdp = await context.newCDPSession(page);
    await cdp.send('Emulation.setCPUThrottlingRate', { rate: 4 });
    for (const mode of ['wheel', 'smooth'] as const) {
      await browser.startTracing(page, { categories: ['devtools.timeline'] });
      const frames = mode === 'wheel' ? await wheel(page, from, to) : await smooth(page, from, to);
      const main = mainThread(await browser.stopTracing());
      const line = { width, height, mode, px: to - from, runner: bottom - top, frames, main };
      console.log('scroll-moment-perf ' + JSON.stringify(line));
    }
    await context.close();
  }
}

test('frame times through the morning stage', async ({ baseURL }) => {
  const browser = await chromium.launch();
  try {
    await measure(browser, baseURL!);
  } finally {
    await browser.close();
  }
});
