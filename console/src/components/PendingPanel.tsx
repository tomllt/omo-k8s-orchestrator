// Placeholder panel for sections whose data wiring belongs to a later plan
// task (33-35). It states what will live here instead of faking data.
export function PendingPanel({ title, body }: { title: string; body: string }) {
  return (
    <section className="pending" aria-label={title}>
      <span className="pending-title">{title}</span>
      <p className="pending-body">{body}</p>
    </section>
  )
}
