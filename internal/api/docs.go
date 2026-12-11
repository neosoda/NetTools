package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const docsIndex = `<!doctype html>
<html lang="fr">
<head>
<meta charset="utf-8">
<title>NetTools API — documentation</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="swagger-ui.css">
<style>body{margin:0;background:#fafafa}.nt-bar{font:14px system-ui,sans-serif;padding:10px 16px;background:#0f172a;color:#e2e8f0}.nt-bar a{color:#93c5fd}</style>
</head>
<body>
<div class="nt-bar">NetTools API v1 — cliquez sur <b>Authorize</b> et collez votre clé API (ntk_…). Contrat brut : <a href="/api/v1/openapi.json">openapi.json</a> · MCP : <code>POST /mcp</code></div>
<div id="swagger-ui"></div>
<script src="swagger-ui-bundle.js"></script>
<script src="init.js"></script>
</body>
</html>`

const docsInit = `window.ui = SwaggerUIBundle({
  url: "/api/v1/openapi.json",
  dom_id: "#swagger-ui",
  deepLinking: true,
  persistAuthorization: false,
  tryItOutEnabled: true,
  displayRequestDuration: true,
  filter: true
});`

const docsFallback = `<!doctype html><html lang="fr"><head><meta charset="utf-8"><title>NetTools API</title></head>
<body style="font:15px system-ui,sans-serif;max-width:720px;margin:40px auto">
<h1>NetTools API v1</h1>
<p>L'interface Swagger n'est pas incluse dans cette compilation.</p>
<p>Contrat OpenAPI 3.1 : <a href="/api/v1/openapi.json">/api/v1/openapi.json</a></p>
</body></html>`

func (s *Server) docsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/api/docs")
	name = strings.TrimPrefix(name, "/")
	assetsOK := false
	if s.opts.DocsFS != nil {
		if _, err := fs.Stat(s.opts.DocsFS, "swagger-ui-bundle.js"); err == nil {
			assetsOK = true
		}
	}
	switch name {
	case "", "index.html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if !assetsOK {
			_, _ = w.Write([]byte(docsFallback))
			return
		}
		_, _ = w.Write([]byte(docsIndex))
	case "init.js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write([]byte(docsInit))
	case "swagger-ui-bundle.js", "swagger-ui.css":
		if !assetsOK {
			writeError(w, "", NotFound("documentation assets not bundled"))
			return
		}
		data, err := fs.ReadFile(s.opts.DocsFS, name)
		if err != nil {
			writeError(w, "", NotFound("asset not found"))
			return
		}
		if strings.HasSuffix(name, ".css") {
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		} else {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(data)
	default:
		writeError(w, "", NotFound("not found"))
	}
}
