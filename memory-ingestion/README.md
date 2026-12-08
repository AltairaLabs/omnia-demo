# An example ingestion adapter

This directory is a working example of the piece a customer writes to get their
own documents into Omnia's institutional memory: an **ingestion adapter**. It
is a few small Go files, and the demo runs it as a CronJob that crawls the
company intranet at `http://intranet.<namespace>.svc:8080/docs/`.

Use it as the template for an adapter to SharePoint, Confluence, S3, a DMS or
a file share. The source changes; the boundary and the contract below do not.

## Three stages

```
Source  ->  Extractor  ->  Ingest
```

| Stage | Interface | Here |
|---|---|---|
| **Source** lists and fetches every document it holds | `Source` in [`adapter.go`](adapter.go): `Site()` and `Fetch(ctx) ([]Fetched, error)` | [`crawl.go`](crawl.go) walks a website; `dirSource` in [`main.go`](main.go) reads a directory |
| **Extractor** turns one fetched document into a title and text | `Extractor` in [`adapter.go`](adapter.go): `Extract(Fetched) (title, text, err)` | [`html.go`](html.go) converts a page's main content to Markdown; `passthrough` takes text as it is; `byType` picks one by media type |
| **Ingest** posts batches to memory-api with the manifest | `run` and `post` in [`adapter.go`](adapter.go) and [`main.go`](main.go) | unchanged whatever the source |

After a successful sync, [`wait.go`](wait.go) waits until memory has embedded
what was sent (see "Waiting until it is searchable").

## The boundary

A connector owns the **source**: authenticating to it, listing what is there,
and extracting text. Omnia's memory-api owns the **memory**: chunking, the
document → section → chunk hierarchy, embeddings, relations, deduplication and
retrieval.

So the connector has no database access, no embedding model and no vector
store. It sends whole documents over one HTTP endpoint and is done. That is the
production pattern, not a demo shortcut: a connector built this way can't
corrupt memory, needs no migration when Omnia's storage changes, and can be
written by a team that has never seen Omnia's internals.

## The contract

The contract is documented in the Omnia docs, which are the reference:
[Ingest documents](https://omnia.altairalabs.ai/how-to/memory/ingest-documents/)
covers the request, its limits (100 documents or 5,000 items a request),
pre-split `sections[]`, structured `items[]` and `edges[]` for sources that
already know their structure, forgetting a whole source, and troubleshooting.
The [Memory API reference](https://omnia.altairalabs.ai/reference/platform/memory-api/)
covers authentication and scope. What this connector uses of it is one endpoint
on the workspace's memory-api:

```
POST <memory-api>/api/v1/institutional/ingest/batch
Authorization: Bearer <token>
Content-Type: application/json
```

```json
{
  "workspace_id": "wrenmoor-energy",
  "source": "intranet",
  "documents": [
    {
      "title": "Isolation and safety",
      "url": "http://intranet.wrenmoor-energy.svc:8080/docs/manuals/isolation-and-safety",
      "site": "http://intranet.wrenmoor-energy.svc:8080",
      "text": "# Isolation and safety\n...",
      "modified_at": "2026-11-09T21:14:03Z",
      "content_hash": "sha256:9f2c..."
    }
  ],
  "present": {
    "kind": "document",
    "keys": ["http://intranet.wrenmoor-energy.svc:8080/docs/manuals/isolation-and-safety", "..."]
  }
}
```

| Field | What it is for |
|---|---|
| `source` | Names this connector's documents. Everything below is scoped to it, so two connectors never step on each other. |
| `url` | The document's identity within the source, and the link an agent cites. Stable across runs. |
| `content_hash` | Makes re-runs cheap and safe: an unchanged document is skipped. |
| `modified_at` | Optional. Kept with the memory for recency. |
| `present` | Sent on the **final** batch only: every `url` the source holds now. Documents of this source that are not listed are forgotten, so a deleted file leaves memory too. |

memory-api answers `202` with what it did:

```json
{"accepted": 4, "skipped": 1, "forgotten": 0, "rejected": [], "embedding_backlog": 12}
```

`skipped` counts unchanged documents (same `content_hash`), `forgotten` the
documents the manifest removed, and `embedding_backlog` the chunks still to be
embedded: ingest does not wait for vectors. A document in `rejected` (for
example, a `url` another `source` already owns) fails this connector's run, so a
bad document is never silently missing from memory.

`text` is split by memory-api on Markdown headings; a source that already knows
its headings can send `sections[]` instead (see the docs). Send documents in
batches (this example sends 20) and put `present` on the last request. A run that fails part-way leaves memory as it was for anything not yet
sent, and the next run picks up where the hashes say it should.

## Authentication

The connector presents a bearer token from a file (`MEMORY_TOKEN_PATH`), read
on every request so a rotated token is picked up.

In the demo chart that file is a projected Kubernetes ServiceAccount token
bound to the audience memory-api enforces (`memory.serviceAuth.audience`,
`omnia-session-api`), which is Omnia's internal service auth: no secret to
create or rotate. Outside the cluster, point `MEMORY_TOKEN_PATH` at a token
issued for the workspace (`memory.auth.secretName` in the chart).

## Running it

| Variable | Required | Meaning |
|---|---|---|
| `MEMORY_API_URL` | yes | Base URL of the workspace's memory-api |
| `WORKSPACE_ID` | yes | Workspace name or UID |
| `CRAWL_START_URL` | one of the three | Crawl the site from this URL (see below) |
| `SOURCE_DIR` | one of the three | Read text-like files from this directory, for local runs |
| `FORGET_SOURCE` | one of the three | Forget mode: remove every document stored for this source, then exit. Reads nothing; needs only `MEMORY_API_URL` and `WORKSPACE_ID` |
| `CRAWL_MAX_PAGES` | no | Most pages the crawler requests (default `500`). Reaching it with pages still queued fails the run with nothing sent (a truncated listing would make memory forget the rest); a site of exactly that size succeeds |
| `MEMORY_SOURCE` | no | The `source` name (default `intranet`) |
| `WAIT_EMBEDDED_TIMEOUT` | no | How long to wait for embeddings after a sync (default `10m`; `0` skips the wait) |
| `MEMORY_TOKEN_PATH` | no | File holding the bearer token |

```bash
CRAWL_START_URL=http://localhost:8080/docs/ go run .
```

### The crawler

Breadth-first from `CRAWL_START_URL`, one request at a time. It follows
`<a href>` links on the same scheme and host whose path is under the start
URL's path, drops fragments and queries, and never fetches a URL twice. A path
ending `/` is an index: followed, not stored. Anything else is a document,
keyed by its URL, with `Content-Type` and `Last-Modified` from the response.

An HTML page becomes Markdown: the content root is the first `<main>`, else
`<article>`, else `<body>`; `nav`, `header`, `footer`, `aside`, `script`,
`style` and `form` are removed. The title is the first `<h1>`, else `<title>`,
else the last path segment. The content hash covers the title and the text.

### Never forget on a partial listing

The adapter lists the whole source before it posts anything. A failure of the
listing itself (start URL unreachable or non-2xx, an index page that fails,
an unreadable directory) fails the run with nothing sent, so a partial manifest
can never make memory-api forget documents the source still holds. A single
document that can't be fetched or extracted is skipped with a warning but stays
in the manifest, so memory keeps the copy it has. A failed document page does not have its onward links followed that run, so
pages reachable only through it would be forgotten; the demo intranet links every
document from its indexes. An index page that fails (other than 404) aborts the
run for the same reason. Reaching `CRAWL_MAX_PAGES` with pages still queued also
aborts it. Redirects out of the crawl scope (scheme, host or path prefix, matched
on a segment boundary) are refused and the page counts as failed. A linked page that returns
404 is gone: it is left out of the manifest and memory forgets it. An empty
listing is a valid manifest, so a source that is genuinely empty makes memory
forget everything it held.

### Waiting until it is searchable

Ingest does not wait for vectors, so a finished sync is not yet searchable.
After a successful sync the adapter posts an empty batch (no documents, no
manifest) every 5 seconds; memory-api answers with `embedding_backlog` and
changes nothing. It logs the backlog and exits 0 when it reaches 0, or fails
with `embedding backlog <n> after <timeout>`. The wait applies to the crawler
and `SOURCE_DIR`, never to `FORGET_SOURCE`.

To forget a source (for example after renaming `MEMORY_SOURCE`):

```bash
FORGET_SOURCE=old-source go run .
```

`SOURCE_DIR` accepts `.txt`, `.md`, `.markdown`, `.csv`, `.json`, `.yaml`,
`.yml` and `.log` files up to 16 MiB; the crawler caps a page at the same size.
A batch that hits a network error, a 429 or a 5xx is retried twice with
backoff; any other error fails the run at once with memory-api's message. The
sync ends with one JSON log line:

```json
{"level":"INFO","msg":"sync complete","site":"http://intranet.wrenmoor-energy.svc:8080","documents":5,"accepted":5,"skipped":0,"forgotten":0,"embedding_backlog":31}
```

`documents` counts what the source listed; a gap between it and
`accepted` + `skipped` is documents the adapter skipped, each logged as
`skip document`.

## How the demo runs it

`charts/omnia-demo` with memory enabled renders a ServiceAccount and a CronJob
that run this adapter against the company intranet, `http://intranet.<namespace>.svc:8080/docs/`,
and post to the tenant's memory-api. The intranet is a stand-in for the
customer's real document site (see [docs/stand-ins.md](../docs/stand-ins.md));
the agents then recall those documents as institutional memory.

## Writing your own

The Omnia docs walk through the same pattern in
[Write an S3 memory populator](https://omnia.altairalabs.ai/how-to/memory/write-an-s3-populator/).
Replace one stage and plug it into `main`.

**A Source** (SharePoint, S3). Implement `Site()` (a stable prefix for the
`site` field) and `Fetch`. Return one `Fetched` per item with a stable `URL`
(the document's identity), `ContentType`, `Body` and `ModifiedAt`. Return an
error only when the listing itself failed. Set `Fetched.Err` for an item you
could not read, so it stays in the manifest. For SharePoint, `Fetch` is a Graph
drive listing; for S3, a `ListObjectsV2` plus `GetObject`, using the object
key's URL as `URL`. Then add a case to the `switch` in `main`:

```go
case cfg.s3Bucket != "":
    src = s3Source{bucket: cfg.s3Bucket}
```

**An Extractor** (PDF). Implement `Extract(Fetched) (title, text, err)` and
register it by media type:

```go
ex = byType{"application/pdf": pdfExtractor{}, "text/html": htmlExtractor{}, "": passthrough{}}
```

An extraction error skips that document and keeps it in the manifest.

Keep `post` and the batch shape as they are. Then add what a real source
needs: a durable cursor so a large source isn't relisted from scratch, bounded
concurrency, metrics, and a dead-letter path for items that won't extract.
Don't write to the memory database directly: the batch-ingest contract is the
versioned interface.

Institutional ingestion requires an Omnia Enterprise deployment with the
institutional ingest endpoint enabled. This repository contains no Enterprise
code or private package dependency.

## Image

`.github/workflows/publish.yml` builds `ghcr.io/altairalabs/omnia-demo-memory-ingestion`
on pushes to `main` (tag `latest`), on `v*` tags, and on manual runs (tag
`sha-<short>`). For local development:

```bash
docker build -t omnia-demo-memory-ingestion:dev memory-ingestion
```

and set `memory.image.repository` and `memory.image.tag` to use it.
