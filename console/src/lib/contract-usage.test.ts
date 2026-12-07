import { describe, expect, test } from "bun:test"
import { API_ERROR_HTTP, TASK_EVENT_TYPES } from "./contract"

// Guards the "one vocabulary" rule: the app imports the generated contract and
// never pastes a second copy of the event or error code list into its source.
const CONTRACT_FILES = new Set(["src/lib/contract.ts", "src/lib/contract.test.js"])

async function appSources(): Promise<{ path: string; text: string }[]> {
  const glob = new Bun.Glob("src/**/*.{ts,tsx,js,jsx}")
  const out: { path: string; text: string }[] = []
  for await (const file of glob.scan({ cwd: process.cwd() })) {
    const normalized = file.replaceAll("\\", "/")
    if (CONTRACT_FILES.has(normalized)) continue
    if (normalized.includes(".test.")) continue
    out.push({ path: normalized, text: await Bun.file(normalized).text() })
  }
  return out
}

describe("contract vocabulary reuse", () => {
  test("no app source duplicates an event type or API error code literal", async () => {
    const sources = await appSources()
    expect(sources.length).toBeGreaterThan(0)
    const vocabulary = [...TASK_EVENT_TYPES, ...Object.keys(API_ERROR_HTTP)]
    const offenders: string[] = []
    for (const source of sources) {
      for (const word of vocabulary) {
        if (source.text.includes(`"${word}"`) || source.text.includes(`'${word}'`)) {
          offenders.push(`${source.path}: ${word}`)
        }
      }
    }
    expect(offenders).toEqual([])
  })

  test("pages that show task states import them from the contract", async () => {
    const taskList = await Bun.file("src/pages/TaskListPage.tsx").text()
    expect(taskList).toContain("from \"../lib/contract\"")
    expect(taskList).toContain("TASK_STATUSES")
  })
})
