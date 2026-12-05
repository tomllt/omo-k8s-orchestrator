import type { StreamEvent } from "./types.ts"

export function formatSseEvent(event: StreamEvent): string {
  return `id: ${event.seq}\nevent: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`
}

export function formatNdjsonEvent(event: StreamEvent): string {
  return `${JSON.stringify(event)}\n`
}

export async function* parseSseStream(stream: ReadableStream<Uint8Array>): AsyncGenerator<StreamEvent> {
  const reader = stream.getReader()
  const decoder = new TextDecoder()
  let buffer = ""

  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })

      let sepIdx = buffer.indexOf("\n\n")
      while (sepIdx !== -1) {
        const block = buffer.slice(0, sepIdx)
        buffer = buffer.slice(sepIdx + 2)
        const parsed = parseSseBlock(block)
        if (parsed) yield parsed
        sepIdx = buffer.indexOf("\n\n")
      }
    }
    const tail = buffer.trim()
    if (tail) {
      const parsed = parseSseBlock(tail)
      if (parsed) yield parsed
    }
  } finally {
    reader.releaseLock()
  }
}

function parseSseBlock(block: string): StreamEvent | null {
  const dataLines: string[] = []
  for (const rawLine of block.split("\n")) {
    const line = rawLine.trimEnd()
    if (!line || line.startsWith(":")) continue
    if (line.startsWith("data:")) {
      dataLines.push(line.slice(5).trimStart())
    }
  }
  if (dataLines.length === 0) return null
  try {
    return JSON.parse(dataLines.join("\n")) as StreamEvent
  } catch {
    return null
  }
}
