import type { ElementType, ReactNode } from 'react';
import { Icon, type IconName } from './Icon';

// The parts of the Direction design (web D33 step 3, D36). Server components, no script, no state: the
// "On this page" row is a native <details>. Styles: src/styles/direction.css.

const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(' ');

type ButtonProps = {
  href: string;
  children: ReactNode;
  /** `primary`: Volt with Carbon text. `secondary`: Pure with a hairline. `dark`: Carbon, for a Volt card. */
  variant?: 'primary' | 'secondary' | 'dark';
  /** The navigation's size (44, mobile 40) instead of the page's (60). */
  small?: boolean;
  /** A trailing arrow, as on "Email support" and "How to join". */
  arrow?: boolean;
};

/** Navigation actions are links. The Beta form uses a native submit button. */
export function Button({ href, children, variant = 'primary', small, arrow }: ButtonProps) {
  return (
    <a className={cx('dx-button', `dx-button-${variant}`, small && 'dx-button-small')} href={href}>
      {children}
      {arrow && <Icon name="right" />}
    </a>
  );
}

export type DotColor = 'volt' | 'recovery' | 'sleep' | 'strain';

/**
 * A small pill; the optional dot is a mark (never text) and says nothing the label does not. `dark` is the
 * Carbon pill on a Volt card.
 */
export function Pill({
  children,
  dot,
  tone,
}: {
  children: ReactNode;
  dot?: DotColor;
  tone?: 'default' | 'dark';
}) {
  return (
    <span className={cx('dx-pill', tone === 'dark' && 'dx-pill-dark')}>
      {dot && <span className={cx('dx-dot', `dx-dot-${dot}`)} aria-hidden="true" />}
      {children}
    </span>
  );
}

type CardProps = {
  children: ReactNode;
  /** Radius 32 (default), 28 or 24; the mobile frames take 28, 24 and 20. */
  size?: 'lg' | 'md' | 'sm';
  /** The one Volt card a page may have. */
  volt?: boolean;
  as?: ElementType;
  className?: string;
};

export function Card({ children, size = 'lg', volt, as: Tag = 'div', className }: CardProps) {
  return (
    <Tag className={cx('dx-card', size !== 'lg' && `dx-card-${size}`, volt && 'dx-card-volt', className)}>
      {children}
    </Tag>
  );
}

/** A card's title and its text, as `h3` by default (the page's sections are `h2`). */
export function CardTitle({ children, as: Tag = 'h3' }: { children: ReactNode; as?: ElementType }) {
  return <Tag className="dx-card-title">{children}</Tag>;
}

export function CardText({ children }: { children: ReactNode }) {
  return <p className="dx-card-text">{children}</p>;
}

/** 52 wide, radius 16, Volt at 50 %; the icon is decoration, the card's title names the thing. */
export function IconTile({ name }: { name: IconName }) {
  return (
    <span className="dx-tile">
      <Icon name={name} />
    </span>
  );
}

/** A small pill, the page title (64 / 68, mobile 44 / 46), then an optional lead and action. */
export function PageHeader({
  pill,
  dot,
  title,
  lead,
  children,
}: {
  pill: string;
  dot?: DotColor;
  title: string;
  lead?: string;
  children?: ReactNode;
}) {
  return (
    <div className="dx-page-header">
      <Pill dot={dot}>{pill}</Pill>
      <h1 className="dx-page-title">{title}</h1>
      {lead && <p className="dx-lead">{lead}</p>}
      {children}
    </div>
  );
}

export type TocItem = { href: string; label: string; current?: boolean };

function TocList({ items }: { items: TocItem[] }) {
  return (
    <ul className="dx-toc-list">
      {items.map((item) => (
        <li key={item.href}>
          {/* No aria-current: without a script it could not follow the reader, so the dot is drawing only. */}
          <a href={item.href}>
            {item.current && <span className="dx-dot dx-dot-volt" aria-hidden="true" />}
            {item.label}
          </a>
        </li>
      ))}
    </ul>
  );
}

/**
 * "On this page": a card of links, 280 wide, on desktop; a closed row that opens with no script on mobile.
 * Both are in the markup and CSS shows one (the hidden one is not exposed to assistive technology). The
 * current item is marked by the page; there is no scroll tracking without a script.
 */
export function OnThisPage({ label, items }: { label: string; items: TocItem[] }) {
  return (
    <>
      <nav className="dx-toc" aria-label={label}>
        <p className="dx-toc-title">{label}</p>
        <TocList items={items} />
      </nav>
      <details className="dx-toc-row">
        <summary>
          {label}
          <Icon name="down" className="dx-chevron" />
        </summary>
        <nav aria-label={label}>
          <TocList items={items} />
        </nav>
      </details>
    </>
  );
}

/** A real table in a Pure card, hairlines between the rows; the first cell of a row is its header. */
export function TableCard({
  caption,
  head,
  rows,
  scroll = true,
}: {
  caption: string;
  head: string[];
  rows: [string, ...ReactNode[]][];
  /** Tables whose columns wrap within the card need no scroll region or tab stop. */
  scroll?: boolean;
}) {
  const table = (
    <table className="dx-table">
      <caption className="visually-hidden">{caption}</caption>
      <thead>
        <tr>
          {head.map((cell) => (
            <th scope="col" key={cell}>
              {cell}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {rows.map(([first, ...rest]) => (
          <tr key={first}>
            <th scope="row">{first}</th>
            {rest.map((cell, index) => (
              <td key={index}>{cell}</td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
  if (!scroll) return table;
  return (
    <div className="dx-table-card">
      {/* A scroll area needs a tab stop, so a keyboard can reach the columns that scroll off on mobile. */}
      <div className="dx-table-scroll" role="region" aria-label={caption} tabIndex={0}>
        {table}
      </div>
    </div>
  );
}
