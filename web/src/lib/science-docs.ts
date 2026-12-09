export function scienceGuide(env: string | undefined) {
  return env === 'on' ? 'https://docs.ryftlab.de/overview' : null;
}

export const SCIENCE_GUIDE = scienceGuide(process.env.RYFT_SCIENCE_DOCS_LIVE);
export const SCIENCE_LINK = SCIENCE_GUIDE ?? '/science';
