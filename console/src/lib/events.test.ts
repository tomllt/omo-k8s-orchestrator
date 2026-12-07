import { describe, expect, test } from "bun:test"
import { EVENT_VOCABULARY, describeEvent, isKnownEventType, transitionOfEvent } from "./events"
import type { TaskEvent } from "./contract"

function event(overrides: Partial<TaskEvent> = {}): TaskEvent {
  return {
    v: 1,
    taskId: "t1",
    attemptId: null,
    cursor: 1,
    type: "task_queued",
    at: "2026-12-06T00:00:00Z",
    payload: {},
    ...overrides,
  }
}

describe("event helpers", () => {
  test("reads a transition marker through the contract predicate", () => {
    const queued = event({ payload: { transition: { from: null, to: "queued", taskVersion: 1 } } })
    expect(transitionOfEvent(queued)).toEqual({ from: null, to: "queued", taskVersion: 1 })
    expect(describeEvent(queued)).toBe("task_queued: start -> queued (v1)")
  })

  test("treats a progress_note without a marker as a plain summary", () => {
    const note = event({ type: "progress_note", payload: { summary: "pulling image" } })
    expect(transitionOfEvent(note)).toBeNull()
    expect(describeEvent(note)).toBe("progress_note: summary")
  })

  test("rejects a malformed transition marker instead of guessing", () => {
    const broken = event({ payload: { transition: { from: "queued", to: "nope", taskVersion: 2 } } })
    expect(transitionOfEvent(broken)).toBeNull()
  })

  test("the vocabulary comes from the contract module, not a local copy", () => {
    expect(EVENT_VOCABULARY.total).toBeGreaterThan(EVENT_VOCABULARY.transitionMarkers)
    expect(isKnownEventType("source_gap")).toBe(true)
    expect(isKnownEventType("review_injected")).toBe(false)
  })
})
