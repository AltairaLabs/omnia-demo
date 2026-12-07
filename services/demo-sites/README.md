# Demo sites

The demo companies' customer-facing websites, in one small Go server and one
image (`ghcr.io/altairalabs/omnia-demo-sites`). `--site` picks the brand:

| `--site` | What it serves | Agent behind the chat panel |
|---|---|---|
| `larkmere-mutual` | Larkmere Mutual's public site and member portal | `piiChat` (card support) |
| `wrenmoor-energy` | Wrenmoor Energy's public site, customer portal and staff intranet ("Wrenmoor Hub") | `wren` |
| `ellens-assistant` | Ellen's assistant: an unbranded, phone-shaped page (not a company) with a chat and a strip of the assistant's conversations with companies | `assistant` (`personalAgent`), with `--personal-agent-url` for the strip |

Every site is fictional and carries synthetic content. Do not point one at a
real customer system without adding authentication and security controls.

## Layout

```
site/shared/            vendored React, ReactDOM, lucide; react-shim.js
site/larkmere-mutual/   tokens, components, assets, ui_kits/{marketing,portal}
site/wrenmoor-energy/   tokens, components, assets, ui_kits/{marketing,portal,intranet}
site/halvern-partners/  tokens, assets, ui_kits/{marketing,practice-desk,design-system}
site/ellens-assistant/  tokens, assets, ui_kits/phone
```

A brand's directory is served over `shared/`, so `<site>/vendor/...` resolves
for every brand. The pages are React: `hack/build-kits.sh` compiles each UI
kit's `App.jsx` and its imports into one `app.js` beside its `index.html`
(esbuild; `react` resolves to `shared/react-shim.js`, which hands over the
vendored UMD global). The Dockerfile runs it before `go build` embeds the
site; run it yourself before a local `go run`. The bundles are gitignored.

The design exports loaded their JSX in the browser through Babel standalone
instead: a 2.4 MB download and one round trip per module, which behind the
catalogue's sign-in proxy kept Larkmere Mutual's page white for 15 seconds.

Text files are served gzipped, each compressed once and cached; the vendored
scripts, fonts and photos carry a day's Cache-Control. The cluster has no
egress, so nothing is hot-linked. (Larkmere Mutual's fonts still come from
Google Fonts, as before; Wrenmoor Energy's and Halvern Partners' are vendored
woff2 files.)

Halvern Partners' pages are plain HTML with a little script, converted from
the design handoff's prototypes; they use none of the shared React scripts.

## Routes

| Path | |
|---|---|
| `/` | relative redirect to `ui_kits/marketing/` |
| `/healthz` | readiness |
| `/api/assistant/ws` | WebSocket proxy to `--agent-url` `/ws`, asserting the customer's identity (`x-user-id`, `x-user-email`, `x-user-roles`) for the AgentRuntime's `externalAuth.edgeTrust` |
| `/api/assistant/consent` | POST, proxied to `--backend-url` `/wren/consent` (Wrenmoor Energy only) |
| `/api/assistant/receipts` | GET, proxied to `--backend-url` `/wren/receipts` (Wrenmoor Energy only) |
| `/api/conversations`, `/api/updates`, `/api/direct` | GET, GET (server-sent events, unbuffered) and POST, proxied to `--personal-agent-url` at the same paths (Ellen's assistant only). Never its `/tools/*`; nothing of the browser's identity passes |

The Wrenmoor Energy pages address all of these relative to the page, so the
site works under a path prefix with no rewrites. The Larkmere Mutual portal
opens its socket at the absolute `/api/assistant/ws`.

## Intranet mode

`--intranet --site <company>` serves the company's document intranet instead
of its public site; only `larkmere-mutual` and `wrenmoor-energy` have one, and
any other `--site` is a startup error. It is server-rendered HTML that
memory-ingestion crawls from `/docs/`. It is separate from Wrenmoor Hub, the
React staff intranet in Wrenmoor Energy's public site.

It is a stand-in for the company's document system (no sign-in, no editors, no
versions; see `intranet.go` and `docs/stand-ins.md`), so it is **never routed
publicly** (the chart has no HTTPRoute for it). Its NetworkPolicy admits only
memory-ingest where the Workspace does not isolate; under isolation (the
default) every in-namespace pod except sandboxes can reach it, and only the
absence of an arbitrary HTTP tool on any agent keeps agents out.

| Route | |
|---|---|
| `GET /healthz` | readiness |
| `GET /docs/` | index of every folder and page |
| `GET /docs/<folder>/` | a folder's index |
| `GET /docs/<folder>/<name>` | the page, with `Last-Modified` for published pages |
| `PUT /docs/<folder>/<name>` | publish Markdown (at most 1 MiB): 201 created, 204 replaced different content, 200 already published unchanged, 413 too large |
| `DELETE /docs/<folder>/<name>` | remove a published page: 204; a built-in page 409; absent 404 |

`<folder>` and `<name>` match `^[a-z0-9][a-z0-9-]{0,62}$`, else 400. A page's
`<name>` is its file name without `.md`. Built-in pages are Markdown under
`intranet/<company>/<folder>/`, embedded in the binary. Published pages are
written to `--intranet-store <dir>/<folder>/<name>.md`; with the flag empty,
PUT and DELETE answer 405. A published page shadows a built-in page of the
same path, and deleting it reveals the built-in one again. Raw HTML in
Markdown is not passed through.

## Run locally

```bash
go run ./services/demo-sites --site wrenmoor-energy --addr :8091 \
  --agent-url http://localhost:8080 --backend-url http://localhost:8081
go run ./services/demo-sites --site larkmere-mutual --addr :8092
go run ./services/demo-sites --intranet --site larkmere-mutual --addr :8093 --intranet-store /tmp/intranet
```
