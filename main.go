/*
  Copyright (C) 2017 Sinuhé Téllez Rivera

  dir2opds is free software: you can redistribute it and/or modify
  it under the terms of the GNU General Public License as published by
  the Free Software Foundation, either version 3 of the License, or
  (at your option) any later version.

  dir2opds is distributed in the hope that it will be useful,
  but WITHOUT ANY WARRANTY; without even the implied warranty of
  MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
  GNU General Public License for more details.

  You should have received a copy of the GNU General Public License
  along with dir2opds.  If not, see <http://www.gnu.org/licenses/>.
*/

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/dubyte/dir2opds/internal/service"
)

type multiFlag []string

func (f *multiFlag) String() string {
	return strings.Join(*f, ", ")
}

func (f *multiFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

var (
	port             = flag.String("port", "8080", "The server will listen in this port.")
	host             = flag.String("host", "0.0.0.0", "The server will listen in this host.")
	dirSpecs         multiFlag
	debug            = flag.Bool("debug", false, "Enable debug logging, including request logs.")
	hideCalibreFiles = flag.Bool("hide-calibre-files", true, "Hide files stored by calibre.")
	hideDotFiles     = flag.Bool("hide-dot-files", true, "Hide files that starts with dot.")
	noCache          = flag.Bool("no-cache", false, "Adds response headers to avoid client caching (takes precedence over -enable-cache).")
	enableCache      = flag.Bool("enable-cache", true, "Enable ETag and early conditional request handling.")
	gzip             = flag.Bool("gzip", false, "Enable gzip compression for responses.")
	sortBy           = flag.String("sort", "name", "Sort entries by: name, date, size.")
	showCovers       = flag.Bool("show-covers", true, "Show cover/folder images (.jpg, .jpeg, .png, .webp) as catalog cover.")
	mimeMapStr       = flag.String("mime-map", "", "Custom mime types (e.g., '.mobi:application/x-mobipocket-ebook,.azw3:application/vnd.amazon.ebook')")
	searchEnable     = flag.Bool("search", true, "Enable basic filename search.")
	extractMeta      = flag.Bool("extract-metadata", true, "Extract metadata (title, author, description, subjects, series) from EPUB, FB2, and PDF files.")
	enableHTML       = flag.Bool("enable-html", true, "Enable web-friendly HTML view for browsers.")
	baseURL          = flag.String("url", "", "The base URL used for absolute links in the feed (e.g., https://opds.example.com).")
	libraryTitle     = flag.String("title", "", "Library name shown in the root feed, OpenSearch, and HTML header.")
	logFormat        = flag.String("log-format", "json", "Log format: json, text.")
	pageSize         = flag.Int("page-size", 50, "Number of entries per page (0 for default, max 200).")
	noPagination     = flag.Bool("no-pagination", false, "Disable pagination and show all entries in a single feed.")

	// Will be deprecated in a future version; use -hide-calibre-files instead
	calibre = flag.Bool("calibre", true, "Hide files stored by calibre. Will be deprecated; use -hide-calibre-files.")
)

func init() {
	flag.Var(&dirSpecs, "dir", "Directory to serve. Repeat to serve multiple directories; use name=path for named mounts (default ./books).")
}

func logLevel(debug bool) slog.Level {
	if debug {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

func main() {

	flag.Parse()
	cliFlags := visitedFlagNames(flag.CommandLine)
	if err := applyEnvFlags(flag.CommandLine, os.LookupEnv); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		os.Exit(2)
	}
	allFlags := visitedFlagNames(flag.CommandLine)

	level := logLevel(*debug)

	var handler slog.Handler
	opts := &slog.HandlerOptions{Level: level}

	switch strings.ToLower(*logFormat) {
	case "text":
		handler = slog.NewTextHandler(os.Stderr, opts)
	default:
		handler = slog.NewJSONHandler(os.Stderr, opts)
	}

	logger := slog.New(handler)
	if *baseURL != "" {
		logger = logger.With("base_url", *baseURL)
	}
	slog.SetDefault(logger)

	// Use the absolute canonical path of each dir parameter as a trusted root.
	// Helps avoid http path traversal. https://github.com/dubyte/dir2opds/issues/17
	mounts, err := buildMounts(dirSpecs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		os.Exit(1)
	}

	for _, mount := range mounts {
		if mount.Name == "" {
			slog.Info("trusted root", "path", mount.Root)
		} else {
			slog.Info("trusted root", "mount", mount.Name, "path", mount.Root)
		}
	}
	warnOverlappingMounts(mounts)

	fmt.Println(startValues())

	hideCalibre, calibreDeprecated := resolveHideCalibre(cliFlags, allFlags, *hideCalibreFiles, *calibre)
	if calibreDeprecated {
		fmt.Fprintf(os.Stderr, "Warning: -calibre (or DIR2OPDS_CALIBRE) will be deprecated in a future version, use -hide-calibre-files (or DIR2OPDS_HIDE_CALIBRE_FILES) instead\n")
	}

	s := service.OPDS{
		Mounts:           mounts,
		HideCalibreFiles: hideCalibre,
		HideDotFiles:     *hideDotFiles,
		NoCache:          *noCache,
		EnableCache:      *enableCache,
		SortBy:           *sortBy,
		ShowCovers:       *showCovers,
		MimeMap:          parseMimeMap(*mimeMapStr),
		EnableSearch:     *searchEnable,
		ExtractMetadata:  *extractMeta,
		EnableHTML:       *enableHTML,
		BaseURL:          *baseURL,
		Title:            *libraryTitle,
		PageSize:         *pageSize,
		NoPagination:     *noPagination,
	}

	http.HandleFunc("/", errorHandler(s.Handler))
	http.HandleFunc("/health", service.HealthHandler)
	if *searchEnable {
		http.HandleFunc("/search", errorHandler(s.SearchHandler))
		http.HandleFunc("/opensearch.xml", s.OpenSearchHandler)
	}
	if *extractMeta {
		http.HandleFunc("/cover", errorHandler(s.CoverHandler))
	}

	var httpHandler http.Handler = http.DefaultServeMux
	if *gzip {
		slog.Info("gzip compression enabled")
		httpHandler = service.GzipMiddleware(httpHandler)
	}

	listener, err := net.Listen("tcp", *host+":"+*port)
	if err != nil {
		slog.Error("server listen failed", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Restore default signal handling once shutdown begins so a second signal
	// terminates immediately instead of waiting for the shutdown timeout.
	stopAfterShutdown := context.AfterFunc(ctx, stop)
	defer stopAfterShutdown()

	if err := serve(ctx, listener, httpHandler); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
)

// shutdownTimeout is a variable so tests can shorten it. It stays below
// Docker's default 10s stop grace period so containers can exit cleanly.
var shutdownTimeout = 8 * time.Second

// newHTTPServer returns the server used by main. WriteTimeout is intentionally
// left unset so slow clients can still download large books; requests are
// GET/HEAD only, so ReadHeaderTimeout covers slow-header attacks without a
// body ReadTimeout, and the default 1 MB MaxHeaderBytes is sufficient.
func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
}

// serve runs the HTTP server until the context is cancelled, then shuts down
// gracefully so in-flight requests can finish.
func serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	srv := newHTTPServer(handler)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(listener) }()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	slog.Info("shutting down server")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		slog.Warn("graceful shutdown timed out; closing active connections", "error", shutdownErr)
		_ = srv.Close()
	}
	err := <-errCh
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

type dirSpec struct {
	label string
	path  string
	named bool
}

var reservedMountNames = map[string]bool{
	"health":         true,
	"search":         true,
	"cover":          true,
	"opensearch.xml": true,
}

func validateMountName(name string) error {
	if name == "" {
		return fmt.Errorf("invalid mount name: name cannot be empty")
	}
	if name == "." || name == ".." {
		return fmt.Errorf("invalid mount name %q", name)
	}
	if strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid mount name %q: must be a single URL path segment", name)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("invalid mount name %q: control characters are not allowed", name)
		}
	}
	if reservedMountNames[name] {
		return fmt.Errorf("invalid mount name %q: reserved for a dir2opds endpoint", name)
	}
	return nil
}

func parseDirSpec(raw string) (dirSpec, error) {
	if raw == "" {
		return dirSpec{}, fmt.Errorf("empty -dir value")
	}
	if label, rest, ok := strings.Cut(raw, "="); ok {
		if label == "" {
			return dirSpec{}, fmt.Errorf("invalid mount name in -dir %q: name cannot be empty", raw)
		}
		if !strings.ContainsAny(label, `/\`) && label != "." && label != ".." {
			if rest == "" {
				return dirSpec{}, fmt.Errorf("missing directory after mount name in -dir %q", raw)
			}
			if err := validateMountName(label); err != nil {
				return dirSpec{}, err
			}
			return dirSpec{label: label, path: rest, named: true}, nil
		}
	}
	return dirSpec{path: raw}, nil
}

func buildMounts(specs []string) ([]service.Mount, error) {
	if len(specs) == 0 {
		specs = []string{"./books"}
	}

	parsed := make([]dirSpec, 0, len(specs))
	for _, raw := range specs {
		spec, err := parseDirSpec(raw)
		if err != nil {
			return nil, err
		}
		parsed = append(parsed, spec)
	}

	multiple := len(parsed) > 1
	seen := make(map[string]bool, len(parsed))
	mounts := make([]service.Mount, 0, len(parsed))
	for _, spec := range parsed {
		root, err := absoluteCanonicalPath(spec.path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("directory %q not found; create it or pass -dir /path/to/library: %w", spec.path, err)
			}
			return nil, err
		}
		label := spec.label
		derivedLabel := !spec.named && multiple
		if derivedLabel {
			label = filepath.Base(root)
		}
		if label != "" {
			if err := validateMountName(label); err != nil {
				if derivedLabel {
					return nil, fmt.Errorf("%w; use -dir name=path to choose a mount name", err)
				}
				return nil, err
			}
			if seen[label] {
				return nil, fmt.Errorf("duplicate mount name %q: use -dir name=path to choose distinct names", label)
			}
			seen[label] = true
		}
		mounts = append(mounts, service.Mount{Name: label, Root: root})
	}
	return mounts, nil
}

func pathWithin(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func mountRootsOverlap(a, b string) bool {
	return pathWithin(a, b) || pathWithin(b, a)
}

func warnOverlappingMounts(mounts []service.Mount) {
	for i := 0; i < len(mounts); i++ {
		for j := i + 1; j < len(mounts); j++ {
			if mountRootsOverlap(mounts[i].Root, mounts[j].Root) {
				slog.Warn("mounts overlap; search may return duplicate results",
					"mount_a", mounts[i].Name,
					"mount_b", mounts[j].Name,
					"path_a", mounts[i].Root,
					"path_b", mounts[j].Root,
				)
			}
		}
	}
}

func parseMimeMap(s string) map[string]string {
	if s == "" {
		return nil
	}
	m := make(map[string]string)
	for _, pair := range strings.Split(s, ",") {
		kv := strings.SplitN(pair, ":", 2)
		if len(kv) != 2 {
			continue
		}
		ext := strings.ToLower(strings.TrimSpace(kv[0]))
		mimeType := strings.TrimSpace(kv[1])
		if ext != "" && mimeType != "" {
			m[ext] = mimeType
		}
	}
	return m
}

func startValues() string {
	result := fmt.Sprintf("listening on: %s:%s", *host, *port)
	return result
}

func errorHandler(f func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := f(w, r)
		if err == nil {
			return
		}
		if errors.Is(err, context.Canceled) {
			slog.Debug("request canceled", "uri", r.RequestURI, "error", err)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		slog.Error("request error", "uri", r.RequestURI, "error", err)
	}
}

// absoluteCanonicalPath returns the canonical path of the absolute path that was passed
func absoluteCanonicalPath(aPath string) (string, error) {
	// get absolute path
	aPath, err := filepath.Abs(aPath)
	if err != nil {
		return "", fmt.Errorf("get absolute path %s: %w", aPath, err)
	}

	// get canonical path
	aPath, err = filepath.EvalSymlinks(aPath)
	if err != nil {
		return "", fmt.Errorf("get canonical path from absolute path %s: %w", aPath, err)
	}

	return aPath, nil
}
