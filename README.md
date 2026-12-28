# dir2opds

[![Go Reference](https://pkg.go.dev/badge/github.com/dubyte/dir2opds.svg)](https://pkg.go.dev/github.com/dubyte/dir2opds)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](https://www.gnu.org/licenses/gpl-3.0)
[![Releases](https://img.shields.io/github/v/release/dubyte/dir2opds?include_prereleases&label=release)](https://github.com/dubyte/dir2opds/releases)

**dir2opds is a self-hosted OPDS ebook server that turns any folder into a digital library.** No database, no Calibre—just point it at your book collection and browse or download via any OPDS-compatible ebook reader or web browser.

[OPDS](http://opds-spec.org) (Open Publication Distribution System) is the standard used by ebook readers and apps to browse and download digital publications. dir2opds is aimed at home-server users, ebook collectors, and anyone who wants a simple self-hosted library without Calibre or a database.

## Contents

**Getting started**

- [Features](#features)
- [Quick start](#quick-start)
- [Organizing your library](#organizing-your-library)
- [Connect your ebook reader](#connect-your-ebook-reader)
- [Common tasks](#common-tasks)
- [Troubleshooting and known limitations](#troubleshooting-and-known-limitations)

**Reference**

- [Command-line options](#command-line-options)
- [Environment variables](#environment-variables)
- [Multiple directories (named mounts)](#serving-multiple-directories-named-mounts)
- [Caching and HTTP headers](#caching-and-http-headers)
- [Pagination](#pagination)
- [Restoring pre-v1.10.0 behavior](#restoring-pre-v1100-behavior)
- [More documentation](#more-documentation)
- [Acknowledgments](#acknowledgments)

## Features

- **No database** — reads directly from your filesystem; no Calibre or extra setup
- **Works with standard OPDS readers** — OPDS 1.2 catalog, plus a built-in web browser view
- **Folder-based layout** — organize by content; metadata from EPUB, FB2, and PDF
- **Search** — filename search through OpenSearch
- **Covers** — folder covers (`cover.*` / `folder.*`) or covers extracted from EPUB files
- **Multiple formats** — EPUB, PDF, MOBI, AZW3, FB2, CBZ/CBR, and more via configurable MIME types
- **Pagination and caching** — configurable page sizes, ETag/Last-Modified, and gzip compression
- **Operations-friendly** — `/health` endpoint, structured logs, and environment variable configuration
- **Lightweight** — single binary; ideal for self-hosted setups, headless servers, containers, and Raspberry Pi

## Quick start

### With Docker

Replace `v1.14.0` with the [latest release](https://github.com/dubyte/dir2opds/releases) if desired, and replace `./library` with the folder that holds your books:

```bash
docker run -d -p 8080:8080 -v ./library:/books --name dir2opds \
  ghcr.io/dubyte/dir2opds:v1.14.0
```

The container serves `/books` by default, so `-v ./library:/books` maps your host folder into it.

### Without Docker

Download a pre-built binary for your platform from the [releases page](https://github.com/dubyte/dir2opds/releases). [INSTALLATION.md](INSTALLATION.md) covers binaries, Podman, systemd, Raspberry Pi, and building from source. Or install with Go:

```bash
go install github.com/dubyte/dir2opds@latest
dir2opds -dir /path/to/library -port 8080
```

### Check it works

Open `http://localhost:8080/` in a browser. You should see your top-level folders listed. To browse from a phone or e-reader, see [Connect your ebook reader](#connect-your-ebook-reader).

## Organizing your library

**Folders become menus, files become book lists.** A folder that holds other folders shows up in your reader as a menu you can tap into. A folder that holds book files shows up as a shelf of books. Keep each folder to one or the other.

**Good layout:**

```text
library/
├── novels/
│   └── Author A/
│       ├── first-novel.epub
│       └── second-novel.epub
├── comics/
│   └── Series Name/
│       └── volume-01.cbz
├── cookbooks/
│   └── pasta.pdf
└── kids/
    └── picture-book.epub
```

**Fixing a mixed folder:**

```text
Before                          After
library/                        library/
├── loose-novel.epub            ├── novels/
└── guides/                     │   └── loose-novel.epub
    └── user-guide.pdf          └── guides/
                                      └── user-guide.pdf
```

If you already have a mixed folder, move the loose files into a subfolder such as `novels/` or `unsorted/`. For collections in different places on disk, use multiple `-dir` mounts (see [Serving multiple directories](#serving-multiple-directories-named-mounts)).

Nesting can be as deep as you like (`Author/Series/Book.epub`). Folder names are flexible: spaces, punctuation, uppercase letters, and content-based names like `novels`, `manuals`, or `comics` are supported—you do not need to group folders by file format.

<details>
<summary>Why does this matter?</summary>

OPDS uses different feed types for navigation folders and book lists. With the default settings, dotfiles, Calibre sidecar files, and folder cover images are ignored when deciding whether a folder is a menu or a shelf; any other file makes it a book list. Turning off those filters can make the corresponding files count. That is why mixing subfolders and loose files can make some readers treat the folder as a book list instead of a menu.

</details>

## Connect your ebook reader

Point your OPDS reader at your server's URL:

- **Same computer:** `http://localhost:8080/`
- **Phone, tablet, or e-reader on your network:** `http://<computer-ip>:8080/` (for example, `http://192.168.1.20:8080/`). On a phone, `localhost` means the phone itself, so use the computer's local IP address.

Tested clients:

| Client | Platform | Notes |
|--------|----------|--------|
| [Moon+ Reader](https://play.google.com/store/apps/details?id=com.flyersoft.moonreader) | Android | Tested |
| [OPDS Reader](https://play.google.com/store/apps/details?id=ru.grimsel.opdsreader.play) | Android | Tested by the app developer |
| [Cantook](https://apps.apple.com/us/app/cantook-by-aldiko/id1476410111) | iPhone | Tested |
| [KYBook 3](https://apps.apple.com/us/app/kybook-3-ebook-reader/id1348198785) | iOS | Enable **Settings → Apps → KyBook 3 → Local Network**. Older app may not show the prompt; enable manually. |

Having trouble connecting? See [My reader cannot connect from another device](#my-reader-cannot-connect-from-another-device).

## Common tasks

**How do I serve more than one folder?**

Repeat `-dir`:

```bash
dir2opds -dir /srv/novels -dir /srv/comics
```

Use `name=path` to choose the URL name:

```bash
dir2opds -dir novels=/srv/novels -dir comics=/srv/comics
```

See [Multiple directories (named mounts)](#serving-multiple-directories-named-mounts) for the full rules.

**How do I give my library a name?**

`dir2opds -dir /srv/library -title "My Library"`. This sets the root feed title, OpenSearch name, and HTML header.

**How do I add covers?**

Place `cover.jpg` or `folder.jpg` in a folder. `.jpeg`, `.png`, and `.webp` also work, and names are case-insensitive. If several covers exist, `cover` wins over `folder`, then `.jpg` > `.jpeg` > `.png` > `.webp`. Covers are also extracted from EPUB files automatically.

**How do I search my library?**

Filename search is enabled by default. Add `-search=false` to disable it. Search currently matches filenames.

**How do I browse in a web browser?**

The HTML view is enabled by default. Use `-enable-html=false` to disable it. The same URL serves HTML to browsers and OPDS XML to ebook readers.

**How do I change how books are sorted?**

Use `-sort name` (default, natural and case-insensitive), `-sort date`, or `-sort size`.

**How do I run dir2opds on a public URL or behind a reverse proxy?**

Set `-url https://opds.example.com` so links in feeds use the public URL.

**How do I start dir2opds automatically at boot?**

See [INSTALLATION.md](INSTALLATION.md) for a systemd unit example, or use Docker with `--restart unless-stopped`.

**Why do newly added or synced books not appear?**

See [New or synced books do not appear](#new-or-synced-books-do-not-appear).

## Troubleshooting and known limitations

### My reader shows a folder as a book list

A folder containing both book files and subfolders is treated as a book list. The subfolder remains available as a link, but some OPDS readers may not display it as a browsable folder. Keep books and subfolders in separate folders; see [Organizing your library](#organizing-your-library).

### New or synced books do not appear

Change detection relies on directory and file modification times. Tools that preserve timestamps when copying (e.g. `rsync -a`, `cp -p`) may set a directory's mtime to an older value than the server start time, so `Last-Modified` does not advance and clients may receive a stale `304 Not Modified` until the server restarts. Use `-no-cache`, restart the server after syncing, or run `touch` on the affected directory.

### My reader cannot connect from another device

- Make sure you used the computer's local IP address, not `localhost`.
- Check that the server and reader are on the same network and that port `8080` (or your `-port`) is allowed through the firewall.
- On iOS, grant the reader app Local Network access (see the KYBook 3 note in [Connect your ebook reader](#connect-your-ebook-reader)).

---

## Reference

Everything below is for advanced configuration; you do not need it to get started.

### Command-line options

| Flag | Description |
|------|-------------|
| `-hide-calibre-files` | Hide files stored by Calibre (default: `true`). The old `-calibre` flag still works but will show a deprecation warning. |
| `-debug` | Enable debug logging, including request logs |
| `-dir` | Directory to serve (default: `./books`). Repeat to serve multiple directories; use `name=path` for a named mount. |
| `-enable-cache` | Enable weak ETag headers and early conditional requests (default: `true`; `-no-cache` overrides) |
| `-enable-html` | Enable web-friendly HTML view for browsers (default: `true`) |
| `-extract-metadata` | Extract metadata from EPUB, FB2, and PDF files (titles, authors, descriptions, subjects, and series where available), plus covers from EPUB (default: `true`) |
| `-gzip` | Enable gzip compression for responses (reduces bandwidth) |
| `-hide-dot-files` | Hide files whose names start with a dot (default: `true`) |
| `-host` | Listen address (default: `0.0.0.0`) |
| `-log-format` | Log format: `json` (default), `text` |
| `-mime-map` | Custom MIME types, e.g. `.mobi:application/x-mobipocket-ebook,.azw3:application/vnd.amazon.ebook` |
| `-no-cache` | Add response headers to disable client caching |
| `-no-pagination` | Disable pagination and show all entries in a single feed |
| `-page-size` | Number of entries per page (default: `50`, max: `200`) |
| `-port` | Listen port (default: `8080`) |
| `-search` | Enable basic filename search (default: `true`) |
| `-show-covers` | Use `cover.*` or `folder.*` images (`.jpg`, `.jpeg`, `.png`, `.webp`, case-insensitive) as catalog covers; `cover` beats `folder`, then `.jpg` > `.jpeg` > `.png` > `.webp` (default: `true`) |
| `-sort` | Sort entries: `name` (natural, case-insensitive), `date`, or `size` (default: `name`) |
| `-title` | Library name shown in the root feed, OpenSearch, and HTML header (default: `dir2opds`) |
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
- The HTML view lists mounts on the home page and keeps navigation links
  within the mount prefix.
- If a path looks like `name=path` (for example a relative directory literally
  named `a=b`), refer to it as `./a=b` or assign an explicit mount name.
- Previously, repeating `-dir` silently kept only the last value. It now creates
  multiple mounts, so scripts that append an extra `-dir` should pass a single
  `-dir` or use explicit mount names.

### Caching and HTTP headers

dir2opds uses HTTP caching headers by default. Two flags adjust that behavior.

#### Default

Catalog feeds, HTML views, and extracted covers include a `Last-Modified` header derived from the directory's newest entry modification time, floored at the server start time (so caches invalidate automatically when books are added, removed, or renamed, as well as when the server restarts with new flags). Search feeds omit `Last-Modified` and `ETag` so dynamic search results are never served stale.

With `-enable-cache` enabled by default, catalog and HTML responses also include weak `ETag` headers and evaluate conditional requests (`If-None-Match` and `If-Modified-Since`) before marshaling feed XML or rendering HTML. The directory is still scanned to compute its modification time, and metadata is still extracted for the entries on the requested page before the conditional check. This is useful for:

- Large libraries where skipping XML/HTML serialization on `304 Not Modified` saves CPU and bandwidth
- Sub-second edits or query-specific caching (`?sort=`, `?page=`, `?complete=true`, HTML vs XML)
- Mobile clients on metered connections

This adds the following headers to catalog responses:

```
ETag: W/"<hash>"
Last-Modified: <timestamp>
```

Clients can send conditional requests:

```
If-None-Match: W/"<hash>"
If-Modified-Since: <timestamp>
```

If the catalog has not changed, the server responds with `304 Not Modified` (no body), saving bandwidth.

When the HTML view is enabled (the default), feed and search responses include `Vary: Accept`, since the same URL serves HTML to browsers and OPDS XML to readers.

#### `-no-cache` — Disable Caching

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

#### `-enable-cache=false` — Disable ETag and Early Conditional Requests

If you want to keep `Last-Modified` responses but disable weak `ETag` headers and the early conditional request check:

```bash
dir2opds -dir /path/to/library -enable-cache=false
```

#### Combining Flags

If `-no-cache` is passed, it takes precedence over `-enable-cache` (whether enabled by default or passed explicitly): no `ETag` or `Last-Modified` headers are sent and `304 Not Modified` is never returned.

### Pagination

For large libraries, dir2opds paginates catalog feeds to improve performance and reduce bandwidth.

#### How It Works

- Feeds are split into pages with a configurable number of entries per page
- Each page includes navigation links (`first`, `previous`, `next`, `last`)
- Clients can request specific pages via the `?page=N` query parameter

#### Configuration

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

#### Disabling Pagination

For small libraries or when using clients that work better with complete feeds, you can disable pagination entirely:

```bash
dir2opds -dir /path/to/library -no-pagination
```

When `-no-pagination` is set:
- All entries are included in a single feed
- No pagination navigation links are generated
- The `?page=N` query parameter is ignored
- Recommended for libraries with fewer than a few hundred books

#### OPDS Feed Links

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

#### Client Usage

Clients can navigate pages directly:

```
GET /                    # Page 1 (default)
GET /?page=2             # Page 2
GET /novels?page=1       # Page 1 of /novels
```

### Restoring pre-v1.10.0 behavior

If you need the old behavior where all files are shown and no metadata is extracted:

```bash
dir2opds -dir /path/to/library -hide-calibre-files=false -hide-dot-files=false -extract-metadata=false -show-covers=false
```

For OPDS-only output with no HTML view or search endpoints, add `-enable-html=false -search=false`.

## More documentation

- [Installation](INSTALLATION.md)
- [Changelog](CHANGELOG.md)
- [OPDS specification](http://opds-spec.org)
- [Contributing](CONTRIBUTING.md)

dir2opds is licensed under the **GNU General Public License v3.0**. See [LICENSE](LICENSE) for the full text.

## Acknowledgments

- **@clach04** — Testing and reporting missing content type for comics.
- **@evgeni** — FB2 metadata extraction (title, authors, genres, annotation) and tests.
- **@jayhemnani9910** — URL escaping fixes for `%` and `#` in book and folder names, the EPUB multi-author and title fix, the "cover." file-hiding fix, and the AES-encrypted PDF fix.
- **@kulak** — Add podman support.
- **@masked-owl** — Reporting the HTTP path traversal security issue.
- **@mufeedali** — Update to push image to ghcr.io.
- **@rockavoldy** — For the docker command example.
- **@thenktor** — init files and Makefile improvements.
