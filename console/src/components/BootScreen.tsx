export function BootScreen({ label }: { label: string }) {
  return (
    <div className="boot" role="status" aria-live="polite">
      <div className="boot-bar" aria-hidden="true" />
      <span className="boot-label">{label}</span>
    </div>
  )
}
