# dir2opds

[![Go Reference](https://pkg.go.dev/badge/github.com/dubyte/dir2opds.svg)](https://pkg.go.dev/github.com/dubyte/dir2opds)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](https://www.gnu.org/licenses/gpl-3.0)
[![Releases](https://img.shields.io/github/v/release/dubyte/dir2opds?include_prereleases&label=release)](https://github.com/dubyte/dir2opds/releases)

**dir2opds is a self-hosted OPDS ebook server that turns any folder into a digital library.** No database, no Calibre—just point it at your book collection and browse or download via any OPDS-compatible ebook reader or web browser.

---

## Table of contents

- [Start here: how folders become your library](#start-here-how-folders-become-your-library)
- [Quick start](#quick-start)
- [What is OPDS?](#what-is-opds)
- [Who is it for?](#who-is-it-for)
- [Features](#features)
- [Installation](#installation)
- [Usage](#usage)
- [Caching](#caching)
- [Pagination](#pagination)
- [Known limitations](#known-limitations)
- [Compatible clients](#compatible-clients)
- [Documentation](#documentation)
- [Contributing](#contributing)
- [License](#license)
- [Acknowledgments](#acknowledgments)

---

## Start here: how folders become your library

dir2opds turns folders into either a **menu** or a **book list** for your reader. Keeping those two kinds of folders separate avoids most browsing surprises.

> [!IMPORTANT]
> **Keep subfolders and book files in separate folders.** A folder should contain **either only subfolders** (a category or menu) **or only book files** (a shelf or book list), not both.

OPDS distinguishes navigation folders (folders that contain other folders) from book lists (folders that contain book files). If a folder contains both, dir2opds treats it as a book list. The subfolder may still appear as a link, but some OPDS readers will show the folder as a book list instead of letting you browse into it.

**Good layout:**

```text
library/
├── novels/
│   ├── Author A/
│   │   └── first-novel.epub
│   └── Author B/
│       └── second-novel.epub
└── guides/
    └── user-guide.pdf
```

**Avoid mixing books and subfolders in the same folder:**

```text
library/
├── loose-novel.epub   <-- book file mixed with a subfolder
└── guides/
    └── user-guide.pdf
```

If you already have mixed folders, move the loose files into a subfolder such as `unsorted/` or `novels/`. For collections that live in different places on disk, use multiple `-dir` mounts (see [Serving multiple directories](#serving-multiple-directories-named-mounts)).

Nesting can be as deep as you like (`Author/Series/Book.epub`). Folder names are flexible too: spaces, punctuation, uppercase letters, and content-based names like `novels`, `manuals`, or `comics` are supported—you do not need to group folders by file format.

---

## Quick start

Using Docker (replace `v1.14.0` with the [latest release](https://github.com/dubyte/dir2opds/releases) if desired):

```bash
docker run -d -p 8080:8080 -v ./library:/books --name dir2opds ghcr.io/dubyte/dir2opds:v1.14.0
```

Then open `http://localhost:8080` in an OPDS client or browser.

**Using Go:**

```bash
go install github.com/dubyte/dir2opds@latest
dir2opds -dir /path/to/library -port 8080
```

---

## What is OPDS?

[OPDS](http://opds-spec.org) (Open Publication Distribution System) is a standard for cataloging and distributing digital publications. OPDS clients (ebook readers, apps) can discover, browse, and download books from an OPDS server. dir2opds is a lightweight, self-hosted OPDS server that turns a plain directory tree into a personal digital library—no database or complex setup required.

## Who is it for?

dir2opds is ideal for anyone who wants a **self-hosted digital library** without the complexity of Calibre or other database-driven solutions. It is perfect for:

- **Home server enthusiasts** — Run a personal ebook server on a Raspberry Pi, NAS, or home server
- **Ebook collectors** — Browse and download EPUB, PDF, MOBI, and more from any OPDS-compatible reader
- **Privacy-focused users** — Keep your book collection local instead of relying on cloud services
- **Developers and sysadmins** — Deploy a lightweight, containerized ebook server in seconds

## Features

- **Self-hosted OPDS ebook server** — Run your own digital library at home or on a VPS
- **OPDS 1.2 compliant** — Works with standard ebook readers and OPDS clients
- **No database** — Reads directly from your filesystem; no Calibre or extra setup
- **Flexible layout** — Organize by folders; metadata from EPUB/PDF
- **Search** — Optional filename search (OpenSearch)
- **Covers** — `cover` / `folder` images (`.jpg`, `.jpeg`, `.png`, `.webp`, case-insensitive) as catalog covers, or extract covers from EPUB files
- **Web-friendly** — Optional HTML interface for browsing your collection via a web browser
- **Pagination** — Configurable page size for large catalogs
- **Caching** — ETag/Last-Modified for conditional requests, gzip compression
- **Health endpoint** — `/health` endpoint for monitoring and load balancers
- **Structured Logging** — Uses `log/slog` for JSON (default) or text logging
- **Multiple formats** — EPUB, PDF, MOBI, AZW3, and more via configurable MIME types
- **Lightweight** — Single binary; ideal for self-hosted setups, headless servers, and containers
- **Calibre alternative** — Simple, database-free approach to serving ebooks

## Installation

### Go install

```bash
go install github.com/dubyte/dir2opds@latest
```

For other installation methods (Docker, Podman, pre-built binaries, etc.), see [INSTALLATION.md](INSTALLATION.md).

---

## Usage

Default: serve `./books` on `http://0.0.0.0:8080`.

```bash
dir2opds -dir /path/to/library -port 8080
```

### Common tasks

- **Serve more than one folder:** repeat `-dir`:

  ```bash
  dir2opds -dir /srv/novels -dir /srv/comics
  ```

  Use `name=path` to choose the URL name: `dir2opds -dir novels=/srv/novels -dir comics=/srv/comics`.
  See [Serving multiple directories (named mounts)](#serving-multiple-directories-named-mounts).
- **Name your library:** `dir2opds -dir /srv/library -title "My Library"`.
- **Add folder covers:** place `cover.jpg` or `folder.jpg` in a folder. `.jpeg`, `.png`, and `.webp` also work, and names are case-insensitive.
- **Enable search:** add `-search`.
- **Browse in a web browser:** add `-enable-html`.
- **Change how books are sorted:** `-sort name` (default, natural and case-insensitive), `-sort date`, or `-sort size`.

### Options

| Flag | Description |
|------|-------------|
| `-hide-calibre-files` | Hide files stored by Calibre (default: `true`). The old `-calibre` flag still works but will show a deprecation warning. |
| `-debug` | Log requests |
| `-dir` | Directory to serve (default: `./books`). Repeat to serve multiple directories; use `name=path` for a named mount. |
| `-enable-cache` | Enable ETag/Last-Modified headers for conditional requests (bandwidth optimization) |
| `-enable-html` | Enable web-friendly HTML view for browsers |
| `-extract-metadata` | Extract title/author/description/series/subjects from EPUB, title/author from PDF, and covers from EPUB (default: `true`) |
| `-gzip` | Enable gzip compression for responses (reduces bandwidth) |
| `-hide-dot-files` | Hide files whose names start with a dot (default: `true`) |
| `-host` | Listen address (default: `0.0.0.0`) |
| `-log-format` | Log format: `json` (default), `text` |
| `-mime-map` | Custom MIME types, e.g. `.mobi:application/x-mobipocket-ebook,.azw3:application/vnd.amazon.ebook` |
| `-no-cache` | Add response headers to disable client caching |
| `-no-pagination` | Disable pagination and show all entries in a single feed |
| `-page-size` | Number of entries per page (default: `50`, max: `200`) |
| `-port` | Listen port (default: `8080`) |
| `-search` | Enable basic filename search |
| `-show-covers` | Use `cover.*` or `folder.*` images (`.jpg`, `.jpeg`, `.png`, `.webp`, case-insensitive) as catalog covers; `cover` beats `folder`, then `.jpg` > `.jpeg` > `.png` > `.webp` (default: `true`) |
| `-sort` | Sort entries: `name` (natural, case-insensitive), `date`, or `size` (default: `name`) |
| `-title` | Library name shown in the root feed, OpenSearch, and HTML header (default: `dir2opds` for HTML/OpenSearch, `Catalog in /` for the root feed) |
| `-url` | The base URL used for absolute links in the feed (e.g., `https://opds.example.com`) |

### Environment variables

Every flag can also be set with an environment variable named `DIR2OPDS_`
followed by the flag name in upper case with hyphens replaced by underscores
(for example `-page-size` becomes `DIR2OPDS_PAGE_SIZE`). Command-line flags take
precedence over environment variables, and empty environment variables are
ignored.

```bash
DIR2OPDS_PORT=8081 DIR2OPDS_SORT=date DIR2OPDS_PAGE_SIZE=100 \
  dir2opds -dir /srv/library
```

`DIR2OPDS_DIR` accepts a list separated by `:` on Unix and `;` on Windows (the
same separator as `PATH`), so named mounts also work from the environment:

```bash
DIR2OPDS_DIR=novels=/srv/novels:comics=/srv/comics dir2opds
```

On Unix, a directory path containing `:` cannot be passed through `DIR2OPDS_DIR`;
use `-dir` on the command line for that path instead. In systemd unit files, set
these variables with `Environment=` or `EnvironmentFile=`; with Docker, use `-e`.

### Serving multiple directories (named mounts)

`-dir` can be repeated to serve several directories from one server. A single,
unaliased `-dir /path` keeps the original behavior: `/` itself serves that
directory.

When you pass more than one `-dir`, or when you name a mount with
`name=path`, each directory is exposed as a **named mount** under `/<name>`,
and `/` becomes a navigation feed listing the mounts:

```bash
# Two unaliased directories: mounted at /novels and /comics
dir2opds -dir /srv/novels -dir /srv/comics

# Explicit mount names (useful when basenames collide or are reserved)
dir2opds -dir novels=/srv/library/novels -dir comics=/srv/comics

# A single named mount: mounted at /novels, with / listing it
dir2opds -dir novels=/srv/novels
```

Rules and behavior:

- In a multi-directory invocation, an unaliased entry uses the directory
  basename as its mount name. If two directories have the same basename, use
  `name=path` to give them distinct names.
- A mount name is a single URL path segment: it cannot contain `/` or `\`, and
  cannot be `.` or `..`. Names must be unique and cannot be the reserved
  routes `health`, `search`, `cover`, or `opensearch.xml`.
- Each mount has its own trusted filesystem root. Path traversal and symlink
  checks are performed against the selected mount's root.
- `-search` searches every mount; results and cover links include the mount
  prefix (e.g. `/novels/first-novel.epub`).
- The optional HTML view lists mounts on the home page and keeps navigation
  links within the mount prefix.
- If a path looks like `name=path` (for example a relative directory literally
  named `a=b`), refer to it as `./a=b` or assign an explicit mount name.
- Previously, repeating `-dir` silently kept only the last value. It now creates
  multiple mounts, so scripts that append an extra `-dir` should pass a single
  `-dir` or use explicit mount names.

### Legacy Behavior (Pre-v1.10.0)

If you need the old behavior where all files are shown and no metadata is extracted:

```bash
dir2opds -dir /path/to/library -hide-calibre-files=false -hide-dot-files=false -extract-metadata=false -show-covers=false
```

For public servers, also set the base URL:

```bash
dir2opds -dir /path/to/library -url https://opds.example.com
```

---

## Caching

dir2opds provides two caching-related options with different use cases:

### Default (no flags)

Catalog feeds, HTML views, and extracted covers include a `Last-Modified` header derived from the directory's newest entry modification time, floored at the server start time (so caches invalidate automatically when books are added, removed, or renamed, as well as when the server restarts with new flags). Search feeds omit `Last-Modified` and `ETag` so dynamic search results are never served stale.

### `-no-cache` — Disable Caching

Forces clients to always fetch fresh data from the server and suppresses `Last-Modified`, `ETag`, and `304 Not Modified` responses. Useful for:
- Troubleshooting client caching behavior
- Forcing full refetches on every request

```bash
dir2opds -dir /path/to/library -no-cache
```

This adds the following headers to responses and omits cache validators:
```
Cache-Control: no-cache, no-store, must-revalidate
Expires: 0
```

### `-enable-cache` — Enable ETag and Early Conditional Requests

Adds weak `ETag` headers and evaluates conditional requests (`If-None-Match` and `If-Modified-Since`) before marshaling feed XML or rendering HTML. The directory is still scanned to compute its modification time, and metadata is still extracted for the entries on the requested page before the conditional check. Useful for:
- Large libraries where skipping XML/HTML serialization on `304 Not Modified` saves CPU and bandwidth
- Sub-second edits or query-specific caching (`?sort=`, `?page=`, `?complete=true`, HTML vs XML)
- Mobile clients on metered connections

```bash
dir2opds -dir /path/to/library -enable-cache
```

This adds the following headers to catalog responses:
```
ETag: W/"<hash>"
Last-Modified: <timestamp>
```

Clients can then send conditional requests:
```
If-None-Match: W/"<hash>"
If-Modified-Since: <timestamp>
```

If the catalog hasn't changed, the server responds with `304 Not Modified` (no body), saving bandwidth.

When `-enable-html` is set, feed and search responses include `Vary: Accept`, since the same URL serves HTML to browsers and OPDS XML to readers.

### Combining Flags

If both `-no-cache` and `-enable-cache` are passed, `-no-cache` takes precedence: no `ETag` or `Last-Modified` headers are sent and `304 Not Modified` is never returned.

---

## Pagination

For large libraries, dir2opds paginates catalog feeds to improve performance and reduce bandwidth.

### How It Works

- Feeds are split into pages with a configurable number of entries per page
- Each page includes navigation links (`first`, `previous`, `next`, `last`)
- Clients can request specific pages via the `?page=N` query parameter

### Configuration

```bash
# Default: 50 entries per page
dir2opds -dir /path/to/library

# Custom page size: 100 entries per page
dir2opds -dir /path/to/library -page-size 100

# Maximum page size: 200 entries
dir2opds -dir /path/to/library -page-size 200

# Disable pagination: show all entries
dir2opds -dir /path/to/library -no-pagination
```

### Disabling Pagination

For small libraries or when using clients that work better with complete feeds, you can disable pagination entirely:

```bash
dir2opds -dir /path/to/library -no-pagination
```

When `-no-pagination` is set:
- All entries are included in a single feed
- No pagination navigation links are generated
- The `?page=N` query parameter is ignored
- Recommended for libraries with fewer than a few hundred books

### OPDS Feed Links

When pagination is active, feeds include navigation links:

```xml
<feed>
  <link rel="first" href="/?page=1" type="..."/>
  <link rel="previous" href="/?page=1" type="..."/>
  <link rel="next" href="/?page=3" type="..."/>
  <link rel="last" href="/?page=10" type="..."/>
  <!-- entries -->
</feed>
```

### Client Usage

Clients can navigate pages directly:

```
GET /                    # Page 1 (default)
GET /?page=2             # Page 2
GET /novels?page=1       # Page 1 of /novels
```

---

## Known limitations

### Mixed folders

A folder containing both book files and subfolders is treated as a book list. The subfolder remains available as a link, but some OPDS readers may not display it as a browsable folder. Keep books and subfolders in separate folders; see [Start here: how folders become your library](#start-here-how-folders-become-your-library).

### Preserved timestamps

Change detection relies on directory and file modification times. Tools that preserve timestamps when copying (e.g. `rsync -a`, `cp -p`) may set a directory's mtime to an older value than the server start time, so `Last-Modified` does not advance and clients may receive a stale `304 Not Modified` until the server restarts. Use `-no-cache`, restart the server after syncing, or run `touch` on the affected directory.

---

## Compatible clients

These OPDS clients have been tested with dir2opds:

| Client | Platform | Notes |
|--------|----------|--------|
| [Moon+ Reader](https://play.google.com/store/apps/details?id=com.flyersoft.moonreader) | Android | Tested |
| [OPDS Reader](https://play.google.com/store/apps/details?id=ru.grimsel.opdsreader.play) | Android | Tested by the app developer |
| [Cantook](https://apps.apple.com/us/app/cantook-by-aldiko/id1476410111) | iPhone | Tested |
| [KYBook 3](https://apps.apple.com/us/app/kybook-3-ebook-reader/id1348198785) | iOS | Enable **Settings → Apps → KyBook 3 → Local Network**. Older app may not show the prompt; enable manually. |

---

## Documentation

- [Installation](INSTALLATION.md)
- [Changelog](CHANGELOG.md)
- [OPDS specification](http://opds-spec.org)
- [Contributing](CONTRIBUTING.md)

---

## Contributing

Contributions are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) for license agreements, development setup, and pull request process.

---

## License

This project is licensed under the **GNU General Public License v3.0**. See [LICENSE](LICENSE) for the full text.

---

## Acknowledgments

- **@clach04** — Testing and reporting missing content type for comics.
- **@evgeni** — FB2 metadata extraction (title, authors, genres, annotation) and tests.
- **@jayhemnani9910** — URL escaping fixes for `%` and `#` in book and folder names, the EPUB multi-author and title fix, the "cover." file-hiding fix, and the AES-encrypted PDF fix.
- **@kulak** — Add podman support.
- **@masked-owl** — Reporting the HTTP path traversal security issue.
- **@mufeedali** — Update to push image to ghcr.io.
- **@rockavoldy** — For the docker command example.
- **@thenktor** - init files and Makefile improvements.
