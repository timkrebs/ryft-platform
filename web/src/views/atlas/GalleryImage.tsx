import { Screenshot } from '@/components/Screenshot';

export type GalleryView = 'Journal' | 'Training' | 'Insights';

function Capture({ name, enlarged = false }: { name: GalleryView; enlarged?: boolean }) {
  if (name === 'Journal') {
    return (
      // eslint-disable-next-line @next/next/no-img-element -- Pre-encoded local WebP in a static export.
      <img
        src="/art/journal.webp"
        alt="An open graph-paper notebook and a coffee in morning light."
        width={880}
        height={880}
        loading="lazy"
        decoding="async"
      />
    );
  }
  return (
    <Screenshot
      id={name === 'Training' ? 'train-session' : 'insights-cards'}
      alt={name === 'Training' ? 'A strength session in the ryft app.' : 'Insight cards in the ryft app.'}
      sizes={enlarged ? '(max-width: 760px) 90vw, 600px' : '(max-width: 760px) 76vw, 29vw'}
    />
  );
}

export function GalleryImage({ name }: { name: GalleryView }) {
  const id = 'enlarged-' + name.toLowerCase();
  return (
    <figure className="gallery-frame">
      <Capture name={name} />
      <button
        className="enlarge"
        type="button"
        {...{ commandfor: id, command: 'show-modal' }}
        aria-label={'Enlarge ' + name}
      >
        <span aria-hidden="true">⤢</span>
      </button>
    </figure>
  );
}

export function GalleryDialog({ name }: { name: GalleryView }) {
  const id = 'enlarged-' + name.toLowerCase();
  return (
    <dialog closedby="any" className="gallery-dialog" aria-labelledby={id + '-title'} id={id}>
      <div className="dialog-bar">
        <h3 id={id + '-title'}>{name}</h3>
        <button type="button" {...{ commandfor: id, command: 'close' }} aria-label="Close image">
          ×
        </button>
      </div>
      <Capture name={name} enlarged />
    </dialog>
  );
}
