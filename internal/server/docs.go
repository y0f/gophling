package server

import (
	"net/http"
	"strconv"
)

// The reference UI is Scalar from a CDN, so the binary carries no front-end
// assets. The script is pinned to one published file and checked against its
// SRI hash: a compromised or changed CDN file is refused by the browser. To
// upgrade, change the version and recompute the hash:
//
//	curl -sL <url> | openssl dgst -sha384 -binary | openssl base64 -A
const (
	scalarScript    = "https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.87.0/dist/browser/standalone.js"
	scalarIntegrity = "sha384-+sgZYb2eSTs2GLw3iFI0qYbCoogQntMNTpDj7r+JdL53zyrzVGjlh2zhF9SPmc7M"
)

// docsCSP allows the pinned script and nothing else from outside. Scalar
// injects its styles at runtime, hence the inline styles; connect-src 'self'
// covers the spec fetch and "try it" requests against this server.
const docsCSP = "default-src 'none'; " +
	"script-src " + scalarScript + "; " +
	"style-src 'unsafe-inline'; " +
	"img-src 'self' data: blob:; " +
	"font-src 'self' data:; " +
	"connect-src 'self'; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// The configuration script is empty, so it runs without 'unsafe-inline'.
const docsPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>API reference</title>
</head>
<body>
<script id="api-reference" data-url="/openapi.yaml"></script>
<script src="` + scalarScript + `" integrity="` + scalarIntegrity + `" crossorigin="anonymous"></script>
</body>
</html>
`

// SpecHandler serves the OpenAPI document verbatim, so clients consume exactly
// the contract the server validates against.
func SpecHandler(spec []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		w.Header().Set("Content-Length", strconv.Itoa(len(spec)))
		_, _ = w.Write(spec)
	}
}

// DocsHandler serves the interactive API reference for /openapi.yaml.
func DocsHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Security-Policy", docsCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(docsPage))
}
