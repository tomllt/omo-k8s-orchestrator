import { describe, expect, test } from "bun:test"
import { renderToString } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { PlatformSettingsPage } from "./PlatformSettingsPage"

describe("PlatformSettingsPage admin read-only view (Task 128)", () => {
  test("renders read-only cluster and policy summary for platform admin with zero write controls", () => {
    const html = renderToString(
      <MemoryRouter>
        <PlatformSettingsPage isPlatformAdmin={true} />
      </MemoryRouter>,
    )
    expect(html).toContain('data-testid="settings-readonly"')
    expect(html).toContain("omo-prod-east")
    expect(html).toContain("gvisor-hardened")
    expect(html).not.toContain("<form")
    expect(html).not.toContain("<input")
  })

  test("renders forbidden alert for non-admin users", () => {
    const html = renderToString(
      <MemoryRouter>
        <PlatformSettingsPage isPlatformAdmin={false} />
      </MemoryRouter>,
    )
    expect(html).toContain('data-testid="settings-forbidden"')
    expect(html).not.toContain("omo-prod-east")
  })
})
