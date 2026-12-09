// The main site also serves the guide while the custom domain is being provisioned.
export const SCIENCE_GUIDE =
  process.env.RYFT_SCIENCE_DOCS_LIVE === 'on' ? 'https://docs.ryftlab.de/overview' : '/science/docs/overview';
