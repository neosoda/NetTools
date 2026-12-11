import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { copyFileSync, mkdirSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { createRequire } from 'node:module'

// Bundles Swagger UI (served offline by the NetTools API at /api/docs/).
function swaggerUI(): Plugin {
  return {
    name: 'nettools-swagger-ui',
    apply: 'build',
    closeBundle() {
      const src = dirname(createRequire(import.meta.url).resolve('swagger-ui-dist/package.json'))
      const dest = resolve(dirname(fileURLToPath(import.meta.url)), 'dist/swagger-ui')
      mkdirSync(dest, { recursive: true })
      for (const f of ['swagger-ui-bundle.js', 'swagger-ui.css', 'LICENSE', 'NOTICE', 'swagger-ui-bundle.js.LICENSE.txt']) {
        copyFileSync(resolve(src, f), resolve(dest, f))
      }
    },
  }
}

export default defineConfig({
  // Preserve the Vite 7 browser baseline when upgrading the build tool.
  build: {
    target: ['chrome107', 'edge107', 'firefox104', 'safari16'],
  },
  plugins: [
    tailwindcss(),
    react(),
    swaggerUI(),
  ],
})
