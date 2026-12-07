import {
  TASK_EVENT_TYPES,
  TRANSITION_EVENT_TYPES,
  isPlainProgressNote,
  isTransitionEvent,
  transitionOf,
  type TaskEvent,
  type TaskEventType,
  type TransitionPayload,
} from "./contract"

// Event helpers for the timeline. The vocabulary itself is never re-declared
// here: every list and predicate comes from the generated contract module.

export function isKnownEventType(type: string): type is TaskEventType {
  return (TASK_EVENT_TYPES as readonly string[]).includes(type)
}

export function transitionOfEvent(event: TaskEvent): TransitionPayload | null {
  return isTransitionEvent(event) ? transitionOf(event) : null
}

// One-line summary used by the timeline row. Transition events say where the
// task moved; a plain progress note is a summary, not a state change.
export function describeEvent(event: TaskEvent): string {
  const transition = transitionOfEvent(event)
  if (transition) {
    const from = transition.from ?? "start"
    return `${event.type}: ${from} -> ${transition.to} (v${transition.taskVersion})`
  }
  if (isPlainProgressNote(event)) return `${event.type}: summary`
  return event.type
}

export const EVENT_VOCABULARY = {
  total: TASK_EVENT_TYPES.length,
  transitionMarkers: TRANSITION_EVENT_TYPES.length,
} as const
