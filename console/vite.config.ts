import { defineConfig } from "vite"
import react from "@vitejs/plugin-react"

// The build lands in console/dist; controlplane/internal/api serves that
// directory at "/" and falls back to index.html for client routes.
export default defineConfig({
  plugins: [react()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    port: 5173,
    strictPort: true,
  },
})
