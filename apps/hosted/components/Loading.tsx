export function Loading({ label = "Loading your account…" }: { label?: string }) {
  return (
    <div className="loading" role="status">
      {label}
    </div>
  );
}
