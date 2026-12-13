// Small pieces both tabs use.
import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

/** The dashed box bb's own pages use for loading and empty states. */
export function EmptyState({ children }: { children: ReactNode }) {
  return (
    <div
      role="status"
      className="rounded-lg border border-dashed border-border px-4 py-6 text-center text-sm text-muted-foreground"
    >
      {children}
    </div>
  );
}

export function ErrorText({ error }: { error: string | undefined }) {
  if (error === undefined) return null;
  return (
    <p role="alert" className="my-2 whitespace-pre-wrap text-sm text-destructive">
      {error}
    </p>
  );
}

/** LoadedContent, an error or nothing yet, else the children. */
export function LoadedContent({ loading, error, empty, children }: { loading: boolean; error?: string; empty?: ReactNode; children: ReactNode }) {
  if (error !== undefined && loading === false && empty === undefined) return <ErrorText error={error} />;
  if (loading && empty === undefined) return <EmptyState>Loading…</EmptyState>;
  return (
    <>
      <ErrorText error={error} />
      {empty ?? children}
    </>
  );
}

export function Chip({ children, className, onClick, title }: { children: ReactNode; className?: string; onClick?: () => void; title?: string }) {
  const classes = cn(
    "inline-flex items-center rounded border border-border px-1.5 py-0.5 font-mono text-[11px] leading-none text-muted-foreground",
    onClick && "cursor-pointer hover:bg-state-hover hover:text-foreground",
    className,
  );
  return onClick ? (
    <button type="button" className={classes} onClick={onClick} title={title}>
      {children}
    </button>
  ) : (
    <span className={classes} title={title}>
      {children}
    </span>
  );
}

export function SegmentedControl<T extends string>({
  value,
  options,
  onChange,
}: {
  value: T;
  options: readonly { value: T; label: string }[];
  onChange: (value: T) => void;
}) {
  return (
    <div className="inline-flex rounded-md border border-border p-0.5">
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          onClick={() => onChange(option.value)}
          className={cn(
            "rounded px-2 py-0.5 text-xs",
            option.value === value ? "bg-foreground text-background" : "text-muted-foreground hover:text-foreground",
          )}
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}
