# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.15.1] - 2026-12-28

### Fixed

- **Release packaging** — `.goreleaser.yml` now includes `env.go` and `env_test.go` in the Docker build context. Previous release runs failed during the Docker image build because `env.go` was missing, so no release archives or container images were published. This restores binary archives and multi-arch container images.

## [1.15.0] - 2026-12-28

### Changed

- **Friendlier first-run defaults** — the HTML browser view, filename search, weak ETag/early-304 caching, and info-level logging are now enabled by default. The default root title is now `dir2opds` for OPDS feeds, HTML, and OpenSearch.
- **Folder classification matches ignored files** — dotfiles, Calibre sidecar files, and folder cover images no longer turn a folder of subfolders into an acquisition feed when they are filtered out.

### Fixed

- **Search polish** — empty searches redirect to `/` instead of returning 404, `-no-pagination` applies to search results, cancelled requests stop walking, and folder cover images are excluded from results when `-show-covers` is enabled.
- **HTML view respects `-url`** — search, breadcrumb, entry, cover, and pagination links now include the configured base URL path.
- **Quieter logs** — missing-file 404s are logged at debug level instead of error, and an empty `base_url` is omitted from log attributes.
- **MIME handling** — `.azw3` and `.txt` are registered explicitly, and `-mime-map` extension matching is case-insensitive.
- **Service templates and docs** — systemd/illumos templates no longer pass deprecated `-calibre` or force `-no-cache`; docs now say OPDS 1.2 and reflect the current defaults.

## [1.14.0] - 2026-12-28

### Added

- **Environment variable configuration** — every flag can also be set with `DIR2OPDS_<FLAG>` (upper-case flag name, hyphens as underscores). Command-line flags take precedence, empty variables are ignored, and repeatable `-dir` accepts a `PATH`-style list (`:` on Unix, `;` on Windows).
- **More flexible folder covers** — folder covers now match `cover` or `folder` case-insensitively with `.jpg`, `.jpeg`, `.png`, or `.webp` extensions (e.g. `Cover.PNG`, `Folder.WebP`). When several candidates exist, `cover` beats `folder`, then `.jpg` > `.jpeg` > `.png` > `.webp`.
- **Custom library title (`-title`) and folder feed titles** — `-title` sets the root feed title, OpenSearch `ShortName`/`Description` (with `ShortName` capped at OpenSearch's 16-character limit), and the HTML header/title. Subfolder feeds now use the folder name instead of `Catalog in /path`.
- **HTTP server timeouts and graceful shutdown** — the server now sets `ReadHeaderTimeout` (10s) and `IdleTimeout` (120s) while leaving `WriteTimeout` unset for large downloads, and handles SIGINT/SIGTERM by letting in-flight requests finish for up to 8s before closing active connections. This also lets `docker stop` and systemd stop the scratch container cleanly instead of reporting failures.

### Changed

- **Natural, case-insensitive name sorting** — the default `-sort=name` now compares runs of digits numerically and ignores case, so `Vol 2` sorts before `Vol 10` and `apple` sorts next to `Banana`. Leading zeros and original case only break remaining ties.
- **Metadata extraction is limited to the requested page** — directory feeds now sort and paginate using stat-only fields before reading book metadata, so EPUB/FB2/PDF metadata is only extracted for the entries on the requested page. Full feeds (`-no-pagination` and `?complete=true`) still extract metadata for every entry.

## [1.13.0] - 2026-12-27

### Added

- **Repeatable `-dir` with named mounts (#91)** — `-dir` can now be passed multiple times to serve several directories from one server. A single unaliased `-dir /path` keeps its existing behavior at `/`. Multiple directories or `name=path` entries are mounted under `/<name>` with a navigation feed listing them at `/`. Search, cover URLs, HTML links, and path verification are mount-aware, and each mount keeps its own trusted root. Previously, repeating `-dir` silently kept only the last value; now it creates named mounts.

### Fixed

- **Folder navigation links no longer repeat the folder name in an optional `title` attribute (#91)** — `rel="subsection"` links now rely on the entry `<title>`, matching the OPDS navigation model. File links (acquisition and image) keep their file-name titles. This also avoids a released KOReader bug that mistook a folder named exactly `pdf` for a PDF download link.

## [1.12.5] - 2026-12-07

### Fixed

- **Books whose name contains `cover.` were hidden (#86)** — with the default `-hide-calibre-files`, any file whose name contained `cover.` (e.g. `Undercover.epub`, `Discover.pdf`) was dropped from every feed and from search. The same check dropped `cover.jpg` before `-show-covers` saw it, so only `folder.jpg` ever worked as a folder cover. Calibre files are now matched as `cover.` prefix and `.opf` suffix, and the cover check runs first, so `cover.jpg` becomes the folder cover.
- **One AES-encrypted PDF emptied its whole folder (#87)** — permission-restricted PDFs (AES-128, empty user password) made `rsc.io/pdf` panic with `AES not implemented` during metadata extraction, so the folder's feed and HTML page returned an empty reply. The panic is now recovered and the book is listed by its file name.
- **File descriptor leak, silent panics, and loose Calibre name matching (#88)** — `rsc.io/pdf`'s `pdf.Open` never closed its file, leaking one descriptor per scanned PDF; files are now opened and closed by dir2opds. Recovered PDF panics are logged with `slog.Warn`. The remaining Calibre checks (`metadata.db`, `metadata_db_prefs_backup.json`, `.caltrash`, `.calnotes`) now use exact or prefix matches, so book titles containing those names are no longer hidden.

## [1.12.4] - 2026-12-02

### Fixed

- **EPUB co-authors and subtitles (#83)** — the OPF `<dc:title>` and `<dc:creator>` elements were decoded into plain strings, so `encoding/xml` kept only the last one: a book with two authors (e.g. `Good Omens` by Terry Pratchett and Neil Gaiman) listed only Neil Gaiman, and a book with a subtitle was listed by the subtitle instead of its main title. Titles and creators are now read as lists: the first non-blank `<dc:title>` is the title, and every `<dc:creator>` is kept, joined with `, `.
- **EPUB metadata whitespace and non-author creators (#84)** — pretty-printed OPF files leaked the indentation around their values into the feed and the HTML view, and creators tagged with a non-`aut` `opf:role` (editors, translators of an annotated edition) were listed as co-authors. Title, author, and subject values are now whitespace-trimmed, blank subjects are dropped, and creators are filtered by `opf:role` so only the actual authors are listed. When every creator carries another role, all names are kept rather than publishing a book with no author at all.

## [1.12.3] - 2026-11-28

### Fixed

- **Books and folders with `%` in their names (#79)** — `Handler` and `CoverHandler` no longer call `url.PathUnescape` on `req.URL.Path` and `req.URL.Query().Get("file")`, which `net/http` has already decoded. Previously, a literal `%` followed by non-hex characters (e.g. `Top 10% Tips.epub` or a `100% Pure` folder) returned HTTP 500, and `%` followed by hex digits (e.g. `%20`) resolved to the wrong path.
- **Escaped folder paths in feed and HTML navigation links (#80)** — OPDS feed navigation links (`self`, `up`, `first`, `previous`, `next`, `last`, `crawlable`, and sort `facet` links) and HTML view breadcrumbs and pagination links now use the URL-escaped path instead of the decoded path, fixing broken links for folders containing `#`, `?`, or spaces (e.g. `C# Programming`).

## [1.12.2] - 2026-11-20

### Fixed

- **Release build for Windows 32-bit ARM** — the Go toolchain no longer supports the `windows/arm` port, so GoReleaser failed the v1.12.1 release with `-buildmode=exe not supported on windows/arm`. That target is now excluded, like `windows/arm64` already was; Windows releases are `windows/386` and `windows/amd64`.

## [1.12.1] - 2026-11-19

### Changed

- **Container image is `scratch`-based** — the published image holds only the statically linked binary: no shell, no package manager, and no OS packages left for scanners to flag (clears the 6 critical / 36 high image findings). Building it no longer relies on the builder image lacking a C compiler. `docker exec … sh` is unavailable now; use the flags and `/health` instead. Healthchecks that run `wget`/`curl` inside the container no longer work — probe `/health` from outside instead (e.g. Kubernetes `httpGet`), or the container is reported unhealthy and restarted.
- **Go 1.27.4** — module and build toolchain bumped, dependencies updated (`testify` 1.12.1, `x/net` 0.63.0).
- **CI builds and smoke-tests the container image** on every PR and verifies the published image after each release, and runs `go vet` and `govulncheck`. Previously the image was only built and pushed on tag, unverified, and dependency vulnerabilities were only found by a third party running an external scanner.

## [1.12.0] - 2026-10-25

### Fixed

- **Truthful `Last-Modified` and `<updated>` on feeds (#71)** — Catalog feeds and HTML views now derive `Last-Modified` (floored at process start and clamped to current time) and Atom `<updated>` from the directory's newest entry modification time instead of freezing the process start time for the lifetime of the server. Clients such as KOReader now invalidate their cache as soon as books are added, removed, or renamed.
- **Query and format-aware `ETag` (#71)** — Feed ETags now include the full query string (`sort`, `page`, `complete`) and format variant (`xml` vs `html`), preventing cross-variant `304 Not Modified` collisions. `If-None-Match` now takes precedence over `If-Modified-Since` per RFC 9110 §13.2.2.
- **Cover and `-no-cache` caching** — `/cover` responses now use the EPUB file's modification time for `Last-Modified`, and `-no-cache` takes precedence over `-enable-cache`, omitting `ETag`/`Last-Modified` and suppressing `304 Not Modified` across feeds, HTML views, search, and covers.
- **`Vary: Accept` with `-enable-html`** — Feed and search responses now send `Vary: Accept` so shared caches don't serve the HTML view to OPDS clients (or vice versa).

### Changed

- **Search feeds omit `Last-Modified` and `ETag`** — Dynamic search results no longer emit cache validators so deletions or renames cannot produce stale cached results.
- **Weak ETags** — Feed `ETag` headers now use the weak `W/"..."` format and weak comparison so they remain valid across gzip and identity encodings.

## [1.11.0] - 2026-09-04

### Added

- **FB2 metadata extraction** — Title, all authors (first/middle/last), genres and the annotation (→ `<atom:summary>`) are now extracted from `.fb2` files, including legacy encodings such as windows-1251.

## [1.10.1] - 2026-07-11

### Added

- **EPUB description extraction** — `<dc:description>` metadata is now extracted and emitted as `<atom:summary>` in acquisition feeds, enabling richer book previews in OPDS clients.
- **EPUB series metadata extraction** — `calibre:series` and `calibre:series_index` are extracted and emitted as `<dc:series>` and `<dc:seriesPosition>`, enabling reading order views in supporting clients.
- **EPUB subject/category extraction** — `<dc:subject>` tags are extracted and emitted as `<atom:category>` elements, enabling genre/subject browsing.
- **PDF metadata extraction** — Replaced regex-based PDF metadata scanner with proper `rsc.io/pdf` parser. Now extracts Title, Author, Subject (→ `<atom:summary>`), and Keywords (→ `<atom:category>`).

## [1.10.0] - 2026-07-11

### Added

- **OPDS 1.2 self links** — All feeds now include `rel="self"` links pointing to their canonical URL.
- **OPDS 1.2 up links** — Subfolder feeds include `rel="up"` links for breadcrumb navigation.
- **OPDS 1.2 open-access relation** — Book acquisition links use `http://opds-spec.org/acquisition/open-access` instead of the generic `acquisition` relation, enabling "free" badges in modern clients.
- **OPDS 1.2 facet links** — Feeds include `rel="http://opds-spec.org/facet"` links for name/date/size sorting with `opds:facetGroup="Sort By"` and `opds:activeFacet="true"` attributes.
- **OPDS 1.2 crawlable feed** — `?complete=true` query parameter returns all entries in a single unpaginated feed. Paginated feeds include `rel="http://opds-spec.org/crawlable"` links for aggregators and search engines.
- **Custom OPDS/Atom structs** — Replaced `golang.org/x/tools/blog/atom` with native OPDS-aware structs supporting custom XML attributes.

### Changed

- **Default flags for OPDS compliance** — Changed defaults for `-hide-calibre-files` (formerly `-calibre`), `-hide-dot-files`, `-extract-metadata`, and `-show-covers` from `false` to `true`. This produces correct OPDS feeds out of the box without manual configuration.
- **Renamed `-calibre` to `-hide-calibre-files`** — The old `-calibre` flag is deprecated but still works for backward compatibility.

## [1.9.0] - 2026-04-27

### Added

- **Browser detection and HTML view** — `-enable-html` flag to provide a modern, web-friendly interface when accessed via a web browser.
- **No Pagination option** — `-no-pagination` flag to disable pagination and show all entries in a single feed.

## [1.8.0] - 2026-03-28

### Added

- **Pagination** — `-page-size` flag to control entries per page (default: 50, max: 200). Feeds include `first`, `previous`, `next`, `last` navigation links.
- **ETag/Last-Modified caching** — `-enable-cache` flag for conditional requests (304 Not Modified) to reduce bandwidth.
- **Gzip compression** — `-gzip` flag to compress responses and reduce bandwidth.
- **Health endpoint** — `/health` endpoint returning `{"status":"ok"}` for monitoring and load balancers.
- **EPUB cover extraction** — `-extract-metadata` now extracts cover images from EPUB files and serves them via `/cover?file=` endpoint.
- **Recommended configuration** — README section with suggested flags for best experience.

### Changed

- `-extract-metadata` now extracts covers from EPUB files in addition to title/author.
- Removed separate `-extract-covers` flag (consolidated into `-extract-metadata`).

## [1.7.0] - 2026-03-26

### Added

- `-url` flag to specify a base URL for absolute links in the feed (useful for reverse proxies).
- `GEMINI.md` with project overview and development guidelines.
- Support for absolute URLs in OpenSearch and feed generation.
- Tests for Base URL functionality.
- Migrated to `log/slog` for structured logging.
- Added `-log-format` flag (options: `json`, `text`) to configure log output.
- Included `base_url` in default log attributes for better traceability.

### Changed

- Default log format is now JSON.
- Cleaned up logs to avoid exposing internal filesystem paths (`fPath`).
- Updated `errorHandler` to use structured logging.

## [1.6.0] - 2026-03-08

### Added

- `-sort` flag to sort entries by name, date, or size.
- `-show-covers` flag to automatically detect and show `cover.jpg` or `folder.jpg` as catalog covers.
- `-search` flag to enable a basic recursive filename search (OpenSearch compliant).
- `-mime-map` flag to allow custom MIME-type mapping for file extensions.
- `-extract-metadata` flag to extract Title and Author from EPUB and PDF files.

### Changed

- Catalog model expanded to include metadata for sorting, cover support and book metadata.
- Refactor `Handler` and `makeFeed` to use the new `Catalog` model for better separation of concerns.

## [1.5.0] - 2026-03-08

### Added

- `Catalog` and `CatalogEntry` models to represent the directory structure.
- `Scan` method in `OPDS` service to decouple filesystem discovery from feed generation.

### Changed

- Refactor `Handler` and `makeFeed` to use the new `Catalog` model for better separation of concerns.
- Update documentation with more installation options and building from source instructions.

## [1.4.0] - 2026-03-07

### Security

- Harden path traversal check: require trusted root + separator so paths like `/home/bookkeeping` are not allowed when root is `/home/books`.

### Fixed

- Handler no longer double-writes when path does not exist (return nil after sending 404).
- Avoid nil dereference in `getPathType` when `os.Stat` fails.
- Handle and log `ReadDir` error in `makeFeed` instead of ignoring it.
- Use `log` instead of `fmt.Println` in `verifyPath` for consistent logging.

### Changed

- Comment and error message typos (traversal, canonical, Navigation).
- Test: use `filepath.Join` for expected path and rename `Test_absoluteCanonicalPath`.

## [1.3.2] - 2025-11-01

### Dependencies

- Module go version changed to 1.25

## [1.3.1] - 2025-09-01

### Dependencies

- Bump gopkg.in/yaml.v3 from 3.0.0 to 3.0.1

## [1.3.0] - 2024-12-10

### Added

- pod container creation by @kulak

### Changed

- fail to start will log error on stderr in this case when book dir was not found.

## [1.2.0] - 2024-06-18

### Added

- no-cache argument can be passed to add Cache-Control and expires headers to let the client know we dont want to use cache.

### Changed

- make file allow to build for multiple goarch and goos.

## [1.1.0] - 2024-06-14

### Changed

- when calibre option is passed now also excludes .calnotes .caltrash

### Added

- hide-dot-files can be passed to ignere .files

## [1.0.6] - 2024-03-12

### Security

- Fix HTTP directory traversal vulnerability.
- Dir parameter will be used as trusted root.

### Changed

- Trusted root is obtained from dir parameter after get the absolut and canonical path.
- Module go version changed to 1.22

### Fixed

- Fix README.md error marked by linter

### Added

- Adding Make file

## [1.0.5] - 2024-01-30

### Changed

- Fix go releaser config
- name of binaries will result differently

## [1.0.4] - 2024-01-30

### Changed

- Update goreleaser deprecation fields

## [1.0.3] - 2024-01-30

### Changed

- Update some function calls to not deprecated versions.

## [1.0.2] - 2022-12-16

### Changed

- go releaser ignore windows arm64 build

## [1.0.1] - 2022-12-16

### Added

- pdf mime type

## [1.0.0] - 2022-04-30

### Changed

- logic that ignores favicon.ico was removed.

### Added

- when a request is recieved from a path that does not exists it logs and return 404
- calibre program argument was added to hide some files like metadata.opf and cover.jpg

### Fixed

- A panic when a path does not exists, not it logs an error instead.

## [0.1.2] - 2022-04-30

### Changed

- fix favicon.ico typo
- remove app arguments about author is not necesary and is not intuitive

## [0.1.1] - 2022-04-26

### Changed

- Returns 404 when the path contains favicon.ico

## [0.1.0] - 2021-06-10

### Changed

- time is calculated only once
- updated the mimetype returned for the navigation and acquisition xmls

## [0.0.11] - 2021-06-05

### Changed

- return to filepath as the best way to handle paths for different platforms.

## [0.0.10] - 2021-05-06

### Added

- Unittests

### Changed

- structure of the project changed but public endpoint remains backward compatible.

## [0.0.9] - 2021-05-06

### Changed

- using actions in github for building binaries only when tagging.

## [0.0.8] - 2021-05-06

### Changed

- using actions in github for building binaries only when tagging.

## [0.0.7] - 2021-05-06

### Changed

- using actions in github for testing

## [0.0.6] - 2021-05-06

### Changed

- using actions in github for testing

## [0.0.5] - 2020-05-06

### removed

- usage of filepath package

## [0.0.4] - 2020-05-15

### Added

- debug flag (idea from @clash04)
- comic support thanks to @clash04
- fix hrel that didnt allow the download. (found the issue @clash04)

## [0.0.3] - 2019-03-10

### Added

- A change log was added.
- Added a message when the server started in the stadin

### Changed

- fix rel and type for acquisition
- In the code change where the parameters are defined.
- Changed serveFeedauthor parameter for author.
- Adding host parameter.
- Start using go modules.
- Fixing typo in file extension gif
- The MIME-type for FB2 changed to text/fb2+xml

### Removed

- vendor folder.

## [0.0.2] - 2017-05-11

### Changed

- Using builders to generate the xml.
- Adding binaries in the release section.

## [0.0.1] - 2017-03-24

### Added

- first version of dir2opds was relased.
