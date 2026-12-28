// package service provides a http handler that reads the path in the request.url and returns
// an xml document that follows the OPDS 1.2 standard
// https://specs.opds.io/opds-1.2.html
package service

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dubyte/dir2opds/opds"
	"golang.org/x/net/html/charset"
	"rsc.io/pdf"
)

func init() {
	_ = mime.AddExtensionType(".mobi", "application/x-mobipocket-ebook")
	_ = mime.AddExtensionType(".azw3", "application/vnd.amazon.ebook")
	_ = mime.AddExtensionType(".txt", "text/plain; charset=utf-8")
	_ = mime.AddExtensionType(".epub", "application/epub+zip")
	_ = mime.AddExtensionType(".cbz", "application/x-cbz")
	_ = mime.AddExtensionType(".cbr", "application/x-cbr")
	_ = mime.AddExtensionType(".fb2", "text/fb2+xml")
	_ = mime.AddExtensionType(".pdf", "application/pdf")
}

const (
	pathTypeFile = iota
	pathTypeDirOfDirs
	pathTypeDirOfFiles
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

const (
	ignoreFile       = true
	includeFile      = false
	currentDirectory = "."
	parentDirectory  = ".."
	hiddenFilePrefix = "."
)

// Mount maps a filesystem root to a URL path prefix. An empty Name serves Root
// directly at "/"; a non-empty Name serves it under "/<Name>".
// Root must be a canonical directory path with symlinks already resolved.
type Mount struct {
	Name string
	Root string
}

type OPDS struct {
	TrustedRoot      string
	Mounts           []Mount
	HideCalibreFiles bool
	HideDotFiles     bool
	NoCache          bool
	EnableCache      bool
	SortBy           string
	ShowCovers       bool
	MimeMap          map[string]string
	EnableSearch     bool
	ExtractMetadata  bool
	EnableHTML       bool
	BaseURL          string
	Title            string
	PageSize         int
	NoPagination     bool
}

type Catalog struct {
	ID       string
	Title    string
	Type     int
	Entries  []CatalogEntry
	Cover    string
	Total    int
	Page     int
	PageSize int
	ModTime  time.Time
}

type CatalogEntry struct {
	Name        string
	Type        int
	ModTime     time.Time
	Size        int64
	Title       string
	Author      string
	CoverPath   string
	Description string
	Series      string
	SeriesIndex string
	Subjects    []string
}

type IsDirer interface {
	IsDir() bool
}

func isFile(e IsDirer) bool {
	return !e.IsDir()
}

const navigationType = "application/atom+xml;profile=opds-catalog;kind=navigation"

var (
	// TimeNow returns the process start time. It is used as the floor for
	// Last-Modified so restarts invalidate client caches. Overridable in tests.
	TimeNow = timeNowFunc()
	// wallClock returns the real current time, used to clamp future mtimes.
	wallClock = time.Now
)

func effectiveModTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	if start := TimeNow(); start.After(t) {
		return start
	}
	return t
}

func httpModTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	truncated := t.Truncate(time.Second)
	if now := wallClock().Truncate(time.Second); truncated.After(now) {
		return now
	}
	return truncated
}

// feedUpdated returns the Atom <updated> value: the catalog modtime clamped to
// the wall clock, or the process start time when the modtime is unknown.
func feedUpdated(catalog *Catalog) time.Time {
	if catalog == nil || catalog.ModTime.IsZero() {
		return TimeNow().UTC()
	}
	if now := wallClock(); catalog.ModTime.After(now) {
		return now.UTC()
	}
	return catalog.ModTime.UTC()
}

// Scan inspects the directory and builds a Catalog model
func (s OPDS) pageSize() int {
	if s.PageSize <= 0 {
		return defaultPageSize
	}
	if s.PageSize > maxPageSize {
		return maxPageSize
	}
	return s.PageSize
}

func parsePage(pageStr string) int {
	if pageStr == "" {
		return 1
	}
	page := 1
	if n, err := strconv.Atoi(pageStr); err == nil && n > 0 {
		page = n
	}
	return page
}

func getSortFromQuery(req *http.Request) string {
	sortBy := req.URL.Query().Get("sort")
	switch sortBy {
	case "name", "date", "size":
		return sortBy
	default:
		return ""
	}
}

func cloneURLValues(v url.Values) url.Values {
	clone := make(url.Values, len(v))
	for k, vals := range v {
		clone[k] = append([]string(nil), vals...)
	}
	return clone
}

func feedKey(req *http.Request, urlPath string, html bool) string {
	variant := "xml"
	if html {
		variant = "html"
	}
	return urlPath + "?" + req.URL.RawQuery + "#" + variant
}

func etag(key string, modTime time.Time) string {
	h := sha256.New()
	h.Write([]byte(key))
	h.Write([]byte(modTime.UTC().Format(time.RFC3339Nano)))
	return `W/"` + hex.EncodeToString(h.Sum(nil))[:16] + `"`
}

func weakETagMatches(ifNoneMatch, target string) bool {
	targetOpaque := strings.TrimPrefix(target, "W/")
	for _, raw := range strings.Split(ifNoneMatch, ",") {
		cand := strings.TrimSpace(raw)
		if cand == "*" {
			return true
		}
		if strings.TrimPrefix(cand, "W/") == targetOpaque {
			return true
		}
	}
	return false
}

// cacheHeaders sets caching headers and reports whether a 304 was written.
//
// With -enable-cache it evaluates conditional requests early so a 304 can skip
// XML marshaling / HTML rendering. http.ServeContent repeats the same checks
// later with the same Last-Modified value, so the two paths must stay in sync.
// Note that Scan (including metadata extraction) has already run by now.
func (s OPDS) cacheHeaders(w http.ResponseWriter, req *http.Request, key string, modTime time.Time) bool {
	if s.EnableHTML {
		// The same URL serves HTML or XML depending on Accept.
		w.Header().Add("Vary", "Accept")
	}

	if s.NoCache {
		w.Header().Add("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Add("Expires", "0")
		return false
	}

	if s.EnableCache && !modTime.IsZero() {
		eTag := etag(key, modTime)
		lastModified := httpModTime(modTime).UTC()

		w.Header().Set("ETag", eTag)
		w.Header().Set("Last-Modified", lastModified.Format(http.TimeFormat))

		if req.Method == http.MethodGet || req.Method == http.MethodHead {
			if ifNoneMatch := req.Header.Get("If-None-Match"); ifNoneMatch != "" {
				if weakETagMatches(ifNoneMatch, eTag) {
					w.WriteHeader(http.StatusNotModified)
					return true
				}
			} else if ifModifiedSince := req.Header.Get("If-Modified-Since"); ifModifiedSince != "" {
				if t, err := time.Parse(http.TimeFormat, ifModifiedSince); err == nil {
					if !lastModified.After(t) {
						w.WriteHeader(http.StatusNotModified)
						return true
					}
				}
			}
		}
	}

	return false
}

func (s OPDS) Scan(fPath string, urlPath string, page int) (*Catalog, error) {
	dirEntries, err := os.ReadDir(fPath)
	if err != nil {
		return nil, err
	}

	dirInfo, err := os.Stat(fPath)
	if err != nil {
		return nil, err
	}

	catalog := &Catalog{
		ID:      urlPath,
		Title:   s.feedTitle(urlPath),
		Type:    s.pathType(fPath),
		ModTime: dirInfo.ModTime(),
	}

	bestCoverRank := -1
	for _, entry := range dirEntries {
		if s.ShowCovers && !entry.IsDir() {
			if rank, ok := folderCoverRank(entry.Name()); ok {
				if bestCoverRank == -1 || rank < bestCoverRank {
					catalog.Cover = filepath.Join(urlPath, entry.Name())
					bestCoverRank = rank
				}
				continue
			}
		}

		if fileShouldBeIgnored(entry.Name(), s.HideCalibreFiles, s.HideDotFiles) {
			continue
		}

		entryPath := filepath.Join(fPath, entry.Name())
		info, err := entry.Info()
		if err != nil {
			slog.Error("error getting info for entry", "error", err)
			continue
		}

		catalog.Entries = append(catalog.Entries, CatalogEntry{
			Name:    entry.Name(),
			Type:    s.pathType(entryPath),
			ModTime: info.ModTime(),
			Size:    info.Size(),
		})

		if info.ModTime().After(catalog.ModTime) {
			catalog.ModTime = info.ModTime()
		}
	}

	s.sortEntries(catalog.Entries)
	s.paginateCatalog(catalog, page)

	// Metadata extraction can be expensive (unzipping EPUBs, parsing PDFs),
	// so only read metadata for the entries on the requested page. Full feeds
	// (no-pagination or ?complete=true) still extract metadata for every entry.
	if s.ExtractMetadata {
		for i := range catalog.Entries {
			if catalog.Entries[i].Type != pathTypeFile {
				continue
			}
			entryPath := filepath.Join(fPath, catalog.Entries[i].Name)
			populateEntryMetadata(&catalog.Entries[i], entryPath)
		}
	}

	return catalog, nil
}

// extractMetadataFunc is a seam for tests that count metadata extraction.
var extractMetadataFunc = extractMetadata

// populateEntryMetadata fills the metadata fields of one catalog entry.
func populateEntryMetadata(entry *CatalogEntry, entryPath string) {
	title, author, coverPath, description, series, seriesIndex, subjects := extractMetadataFunc(entryPath)
	if title != "" {
		entry.Title = title
	}
	if author != "" {
		entry.Author = author
	}
	if coverPath != "" {
		entry.CoverPath = coverPath
	}
	if description != "" {
		entry.Description = description
	}
	if series != "" {
		entry.Series = series
	}
	if seriesIndex != "" {
		entry.SeriesIndex = seriesIndex
	}
	if len(subjects) > 0 {
		entry.Subjects = subjects
	}
}

func (s OPDS) paginateCatalog(catalog *Catalog, page int) {
	total := len(catalog.Entries)
	pageSize := s.pageSize()
	if page < 1 {
		page = 1
	}

	// When NoPagination is enabled, show all entries on a single page
	if s.NoPagination {
		pageSize = total
		if pageSize == 0 {
			pageSize = 1 // Avoid division by zero
		}
	}

	start := (page - 1) * pageSize
	end := start + pageSize
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}

	catalog.Total = total
	catalog.Page = page
	catalog.PageSize = pageSize
	catalog.Entries = catalog.Entries[start:end]
}

func (s OPDS) mounts() []Mount {
	if len(s.Mounts) > 0 {
		return s.Mounts
	}
	if s.TrustedRoot != "" {
		return []Mount{{Root: s.TrustedRoot}}
	}
	return nil
}

func (s OPDS) hasMountRoot() bool {
	mounts := s.mounts()
	return len(mounts) > 1 || (len(mounts) == 1 && mounts[0].Name != "")
}

// resolveMount maps a decoded URL path to its mount and the path relative to
// that mount's filesystem root.
func (s OPDS) resolveMount(urlPath string) (Mount, string, bool) {
	mounts := s.mounts()
	if len(mounts) == 0 {
		return Mount{}, "", false
	}
	if len(mounts) == 1 && mounts[0].Name == "" {
		return mounts[0], strings.TrimPrefix(urlPath, "/"), true
	}

	trimmed := strings.TrimPrefix(urlPath, "/")
	for _, mount := range mounts {
		if trimmed == mount.Name {
			return mount, "", true
		}
		if strings.HasPrefix(trimmed, mount.Name+"/") {
			return mount, strings.TrimPrefix(trimmed, mount.Name+"/"), true
		}
	}
	return Mount{}, "", false
}

// rootTitle returns the configured library title, or dir2opds when none is set.
func (s OPDS) rootTitle() string {
	if title := strings.TrimSpace(s.Title); title != "" {
		return title
	}
	return "dir2opds"
}

// feedTitle returns the library name for the root feed and the folder name
// for subfolder feeds.
func (s OPDS) feedTitle(urlPath string) string {
	trimmed := strings.TrimSuffix(urlPath, "/")
	if trimmed == "" {
		return s.rootTitle()
	}
	if name := path.Base(trimmed); name != "." && name != "/" {
		return name
	}
	return s.rootTitle()
}

// libraryTitle returns the configured library title, or the dir2opds default
// when no title is configured.
func (s OPDS) libraryTitle() string {
	if title := strings.TrimSpace(s.Title); title != "" {
		return title
	}
	return "dir2opds"
}

func (s OPDS) scanMountRoot(page int) (*Catalog, error) {
	catalog := &Catalog{
		ID:    "/",
		Title: s.rootTitle(),
		Type:  pathTypeDirOfDirs,
	}

	for _, mount := range s.mounts() {
		info, err := os.Stat(mount.Root)
		if err != nil {
			return nil, err
		}
		catalog.Entries = append(catalog.Entries, CatalogEntry{
			Name:    mount.Name,
			Type:    s.pathType(mount.Root),
			ModTime: info.ModTime(),
			Size:    info.Size(),
		})
		if info.ModTime().After(catalog.ModTime) {
			catalog.ModTime = info.ModTime()
		}
	}

	s.sortEntries(catalog.Entries)
	s.paginateCatalog(catalog, page)
	return catalog, nil
}

func extractMetadata(path string) (string, string, string, string, string, string, []string) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".epub":
		return extractEpubMetadata(path)
	case ".fb2":
		return extractFb2Metadata(path)
	case ".pdf":
		title, author, description, subjects := extractPdfMetadata(path)
		return title, author, "", description, "", "", subjects
	}
	return "", "", "", "", "", "", nil
}

// fb2Author holds one <author> element of an FB2 <title-info>.
type fb2Author struct {
	FirstName  string `xml:"first-name"`
	MiddleName string `xml:"middle-name"`
	LastName   string `xml:"last-name"`
	Nickname   string `xml:"nickname"`
}

// fb2Name renders a single author as "First Middle Last", skipping empty parts.
// FB2 allows nickname-only authors (common for pseudonyms), used as a fallback
// when no name parts are present.
func fb2Name(a fb2Author) string {
	parts := make([]string, 0, 3)
	for _, p := range []string{a.FirstName, a.MiddleName, a.LastName} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return strings.TrimSpace(a.Nickname)
	}
	return strings.Join(parts, " ")
}

// fb2Text returns the text of an FB2 inline fragment (e.g. a paragraph that
// may contain <emphasis> or <a> markup), with whitespace collapsed. encoding/xml
// skips nested elements when unmarshaling into a plain string, so paragraphs are
// captured as raw inner XML and decoded here. CharData is concatenated without a
// separator (inter-element whitespace is itself CharData) so mid-word markup
// such as anti<emphasis>hero</emphasis> stays "antihero".
func fb2Text(fragment string) string {
	decoder := xml.NewDecoder(strings.NewReader("<r>" + fragment + "</r>"))
	var b strings.Builder
	for {
		tok, err := decoder.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			// Malformed fragment: drop the paragraph rather than emit half of it.
			return ""
		}
		if data, ok := tok.(xml.CharData); ok {
			b.Write(data)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func extractFb2Metadata(path string) (string, string, string, string, string, string, []string) {
	fb2Content, err := os.ReadFile(path)
	if err != nil {
		slog.Error("error opening fb2 file", "error", err)
		return "", "", "", "", "", "", nil
	}

	var fb2 struct {
		Description struct {
			TitleInfo struct {
				Authors    []fb2Author `xml:"author"`
				BookTitle  string      `xml:"book-title"`
				Genre      []string    `xml:"genre"`
				Annotation struct {
					Paragraphs []struct {
						Inner string `xml:",innerxml"`
					} `xml:"p"`
				} `xml:"annotation"`
			} `xml:"title-info"`
		} `xml:"description"`
	}

	decoder := xml.NewDecoder(bytes.NewReader(fb2Content))
	decoder.CharsetReader = charset.NewReaderLabel
	if err := decoder.Decode(&fb2); err != nil {
		slog.Error("error parsing fb2 file", "error", err)
		return "", "", "", "", "", "", nil
	}

	var authors []string
	for _, author := range fb2.Description.TitleInfo.Authors {
		if name := fb2Name(author); name != "" {
			authors = append(authors, name)
		}
	}

	// FB2 annotations wrap their text in <p> elements, so a plain string field
	// would never capture anything.
	var paragraphs []string
	for _, p := range fb2.Description.TitleInfo.Annotation.Paragraphs {
		if text := fb2Text(p.Inner); text != "" {
			paragraphs = append(paragraphs, text)
		}
	}

	return strings.TrimSpace(fb2.Description.TitleInfo.BookTitle), strings.Join(authors, ", "), "", strings.Join(paragraphs, " "), "", "", fb2.Description.TitleInfo.Genre
}

// opfCreator is one <dc:creator> element; Role is the optional opf:role
// attribute, "aut" for the actual authors of most EPUBs.
type opfCreator struct {
	Name string `xml:",chardata"`
	Role string `xml:"role,attr"`
}

// opfMetadata holds the <metadata> fields decoded from an EPUB OPF package document.
type opfMetadata struct {
	Title       []string     `xml:"title"`
	Creator     []opfCreator `xml:"creator"`
	Description string       `xml:"description"`
	Subject     []string     `xml:"subject"`
	Meta        []struct {
		Name    string `xml:"name,attr"`
		Content string `xml:"content,attr"`
	} `xml:"meta"`
}

func extractEpubMetadata(path string) (string, string, string, string, string, string, []string) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return "", "", "", "", "", "", nil
	}
	defer r.Close()

	var opfPath string
	for _, f := range r.File {
		if strings.HasSuffix(f.Name, ".opf") {
			opfPath = f.Name
			break
		}
	}

	if opfPath == "" {
		return "", "", "", "", "", "", nil
	}

	f, err := r.Open(opfPath)
	if err != nil {
		return "", "", "", "", "", "", nil
	}
	defer f.Close()

	opfContent, err := io.ReadAll(f)
	if err != nil {
		return "", "", "", "", "", "", nil
	}

	var opf struct {
		Metadata opfMetadata `xml:"metadata"`
		Manifest struct {
			Items []struct {
				ID        string `xml:"id,attr"`
				Href      string `xml:"href,attr"`
				MediaType string `xml:"media-type,attr"`
			} `xml:"item"`
		} `xml:"manifest"`
	}

	decoder := xml.NewDecoder(bytes.NewReader(opfContent))
	if err := decoder.Decode(&opf); err != nil {
		return "", "", "", "", "", "", nil
	}

	// If standard unmarshal fails to get values due to namespaces
	if len(opf.Metadata.Title) == 0 || len(opf.Metadata.Creator) == 0 || opf.Metadata.Description == "" {
		decoder = xml.NewDecoder(bytes.NewReader(opfContent))
		decoder.DefaultSpace = "http://purl.org/dc/elements/1.1/"
		var opf2 struct {
			Metadata opfMetadata `xml:"metadata"`
		}
		_ = decoder.Decode(&opf2)
		if len(opf2.Metadata.Title) > 0 {
			opf.Metadata.Title = opf2.Metadata.Title
		}
		if len(opf2.Metadata.Creator) > 0 {
			opf.Metadata.Creator = opf2.Metadata.Creator
		}
		if opf2.Metadata.Description != "" {
			opf.Metadata.Description = opf2.Metadata.Description
		}
		if len(opf2.Metadata.Subject) > 0 && len(opf.Metadata.Subject) == 0 {
			opf.Metadata.Subject = opf2.Metadata.Subject
		}
		if len(opf2.Metadata.Meta) > 0 && len(opf.Metadata.Meta) == 0 {
			opf.Metadata.Meta = opf2.Metadata.Meta
		}
	}

	var series, seriesIndex string
	for _, meta := range opf.Metadata.Meta {
		switch meta.Name {
		case "calibre:series":
			series = meta.Content
		case "calibre:series_index":
			seriesIndex = meta.Content
		}
	}

	// Find cover image in manifest
	coverPath := findEpubCover(r, opf.Manifest.Items, opfPath)

	// The first dc:title is the main title; later ones are subtitles or other forms
	// (or empty leftovers), so the first non-blank value wins.
	var title string
	for _, t := range opf.Metadata.Title {
		if t = cleanXMLText(t); t != "" {
			title = t
			break
		}
	}

	var subjects []string
	for _, subj := range opf.Metadata.Subject {
		if subj = cleanXMLText(subj); subj != "" {
			subjects = append(subjects, subj)
		}
	}

	description := strings.TrimSpace(opf.Metadata.Description)

	return title, epubAuthors(opf.Metadata.Creator), coverPath, description, series, seriesIndex, subjects
}

// cleanXMLText collapses the whitespace pretty-printed OPF files leave around
// element values, which would otherwise reach the feed and the HTML view.
func cleanXMLText(s string) string { return strings.Join(strings.Fields(s), " ") }

// epubAuthors renders <dc:creator> values as one author line. When creators carry
// an opf:role, only the authors are kept so an editor or translator of an annotated
// edition is not listed as a co-author.
// shortcut: only the opf:role attribute is read, EPUB3 <meta refines> roles are ignored.
func epubAuthors(creators []opfCreator) string {
	names := make([]string, 0, len(creators))
	authors := make([]string, 0, len(creators))
	for _, c := range creators {
		name := cleanXMLText(c.Name)
		if name == "" {
			continue
		}
		names = append(names, name)
		role := strings.ToLower(strings.TrimSpace(c.Role))
		if role == "" || role == "aut" {
			authors = append(authors, name)
		}
	}
	// An edited anthology may tag every creator with another role; keep the names
	// rather than publishing a book with no author at all.
	if len(authors) == 0 {
		return strings.Join(names, ", ")
	}
	return strings.Join(authors, ", ")
}

func findEpubCover(r *zip.ReadCloser, items []struct {
	ID        string `xml:"id,attr"`
	Href      string `xml:"href,attr"`
	MediaType string `xml:"media-type,attr"`
}, opfPath string) string {
	// Common cover image IDs and properties
	coverIDs := []string{"cover", "cover-image", "coverimage", "coverimage"}
	imageExtensions := []string{".jpg", ".jpeg", ".png", ".gif", ".webp"}

	// Get the base directory of the OPF file
	opfDir := filepath.Dir(opfPath)

	// First, look for items with cover-related IDs
	for _, item := range items {
		itemID := strings.ToLower(item.ID)
		for _, coverID := range coverIDs {
			if strings.Contains(itemID, coverID) {
				for _, ext := range imageExtensions {
					if strings.HasSuffix(strings.ToLower(item.Href), ext) {
						return filepath.Join(opfDir, item.Href)
					}
				}
			}
		}
	}

	// Second, look for common cover image filenames in the EPUB
	coverNames := []string{"cover.jpg", "cover.jpeg", "cover.png", "cover.gif", "cover.webp"}
	for _, f := range r.File {
		name := strings.ToLower(f.Name)
		for _, coverName := range coverNames {
			if strings.HasSuffix(name, coverName) {
				return f.Name
			}
		}
	}

	// Third, look in common image directories
	for _, f := range r.File {
		name := strings.ToLower(f.Name)
		if strings.Contains(name, "images/") || strings.Contains(name, "oebps/images/") {
			for _, ext := range imageExtensions {
				if strings.HasSuffix(name, ext) {
					// Prefer files with "cover" in the name
					if strings.Contains(name, "cover") {
						return f.Name
					}
				}
			}
		}
	}

	return ""
}

func extractPdfMetadata(path string) (title, author, description string, subjects []string) {
	// Known unfixable: rsc.io/pdf GO-2026-5781 (stack-overflow DoS, no patched
	// version). Accepted because the path only parses files the operator put in
	// the served directory. recover() cannot catch it; only replacing the
	// dependency fixes it.
	//
	// rsc.io/pdf panics with "AES not implemented" when it decrypts a string
	// in an AES-128 encrypted PDF (the default for permission-restricted PDFs
	// that open without a password). That one can be recovered: list the book
	// without metadata instead of failing the whole folder.
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("pdf metadata extraction panicked", "path", path, "panic", r)
			title, author, description, subjects = "", "", "", nil
		}
	}()

	// pdf.Open never closes the file it opens, which leaks one descriptor per
	// scanned PDF. Open the file here so it is always closed.
	f, err := os.Open(path)
	if err != nil {
		return "", "", "", nil
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return "", "", "", nil
	}

	reader, err := pdf.NewReader(f, fi.Size())
	if err != nil {
		return "", "", "", nil
	}

	info := reader.Trailer().Key("Info")
	if info.IsNull() {
		return "", "", "", nil
	}

	title = info.Key("Title").Text()
	author = info.Key("Author").Text()
	description = info.Key("Subject").Text()

	if kw := info.Key("Keywords").Text(); kw != "" {
		for _, s := range strings.Split(kw, ",") {
			if s = strings.TrimSpace(s); s != "" {
				subjects = append(subjects, s)
			}
		}
	}

	return title, author, description, subjects
}

func (s OPDS) sortEntries(entries []CatalogEntry) {
	switch s.SortBy {
	case "date":
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].ModTime.After(entries[j].ModTime)
		})
	case "size":
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Size > entries[j].Size
		})
	default: // name
		sort.Slice(entries, func(i, j int) bool {
			return naturalLess(entries[i].Name, entries[j].Name)
		})
	}
}

// isASCIIDigit reports whether b is an ASCII decimal digit.
func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// compareNatural compares strings case-insensitively using Unicode
// lowercasing (not full case folding) and treats runs of ASCII digits as
// numbers, so "Vol 2" sorts before "Vol 10". Leading-zero padding and original
// case only break ties after the rest of the name compares equal, keeping the
// ordering deterministic.
func compareNatural(a, b string) int {
	ai, bi := 0, 0
	paddingCmp := 0
	for ai < len(a) && bi < len(b) {
		if isASCIIDigit(a[ai]) && isASCIIDigit(b[bi]) {
			aStart, bStart := ai, bi
			for ai < len(a) && isASCIIDigit(a[ai]) {
				ai++
			}
			for bi < len(b) && isASCIIDigit(b[bi]) {
				bi++
			}
			aRun, bRun := a[aStart:ai], b[bStart:bi]
			aNum, bNum := strings.TrimLeft(aRun, "0"), strings.TrimLeft(bRun, "0")
			if len(aNum) != len(bNum) {
				if len(aNum) < len(bNum) {
					return -1
				}
				return 1
			}
			if aNum != bNum {
				return strings.Compare(aNum, bNum)
			}
			if paddingCmp == 0 && aRun != bRun {
				paddingCmp = strings.Compare(aRun, bRun)
			}
			continue
		}

		aRune, aSize := utf8.DecodeRuneInString(a[ai:])
		bRune, bSize := utf8.DecodeRuneInString(b[bi:])
		al, bl := unicode.ToLower(aRune), unicode.ToLower(bRune)
		if al != bl {
			if al < bl {
				return -1
			}
			return 1
		}
		ai += aSize
		bi += bSize
	}
	if ai < len(a) {
		return 1
	}
	if bi < len(b) {
		return -1
	}
	if paddingCmp != 0 {
		return paddingCmp
	}
	return strings.Compare(a, b)
}

// naturalLess reports whether a sorts before b under natural name ordering.
func naturalLess(a, b string) bool {
	return compareNatural(a, b) < 0
}

func isBrowser(r *http.Request) bool {
	accept := r.Header.Get("Accept")
	htmlQ := -1.0
	atomQ := -1.0
	for _, part := range strings.Split(accept, ",") {
		mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		q := 1.0
		if rawQ, ok := params["q"]; ok {
			if parsed, err := strconv.ParseFloat(rawQ, 64); err == nil {
				q = parsed
			}
		}
		switch mediaType {
		case "text/html", "application/xhtml+xml":
			if q > htmlQ {
				htmlQ = q
			}
		case "application/atom+xml":
			if q > atomQ {
				atomQ = q
			}
		}
	}
	return htmlQ > 0 && htmlQ > atomQ
}

// Handler serves the content of a book file or
// returns an Acquisition Feed when the entries are documents or
// returns a Navigation Feed when the entries are other folders
func (s OPDS) Handler(w http.ResponseWriter, req *http.Request) error {
	var err error
	// net/http has already decoded the path
	urlPath := req.URL.Path

	if s.hasMountRoot() && (urlPath == "/" || urlPath == "") {
		s = s.withRequestOptions(req)
		catalog, err := s.scanMountRoot(parsePage(req.URL.Query().Get("page")))
		if err != nil {
			slog.Error("error scanning mounts", "error", err)
			return err
		}
		return s.serveCatalog(w, req, catalog)
	}

	mount, relPath, ok := s.resolveMount(urlPath)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	fPath := filepath.Join(mount.Root, filepath.FromSlash(relPath))

	// verifyPath avoid the http transversal by checking the path is under the mount root
	_, err = verifyPath(fPath, mount.Root)
	if err != nil {
		slog.Debug("verify path error", "error", err)
		w.WriteHeader(http.StatusNotFound)
		return nil
	}

	if _, err := os.Stat(fPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			slog.Debug("file not found", "path", fPath)
		} else {
			slog.Error("file system stat error", "error", err)
		}
		w.WriteHeader(http.StatusNotFound)
		return nil
	}

	pathType := s.pathType(fPath)

	// it's a file just serve the file
	if pathType == pathTypeFile {
		http.ServeFile(w, req, fPath)
		return nil
	}

	s = s.withRequestOptions(req)
	catalog, err := s.Scan(fPath, urlPath, parsePage(req.URL.Query().Get("page")))
	if err != nil {
		slog.Error("error scanning path", "error", err)
		return err
	}
	return s.serveCatalog(w, req, catalog)
}

func (s OPDS) withRequestOptions(req *http.Request) OPDS {
	sortBy := getSortFromQuery(req)
	if sortBy != "" {
		s.SortBy = sortBy
	}
	if req.URL.Query().Get("complete") == "true" {
		s.NoPagination = true
	}
	return s
}

func (s OPDS) serveCatalog(w http.ResponseWriter, req *http.Request, catalog *Catalog) error {
	var err error
	urlPath := req.URL.Path

	slog.Debug("request",
		"urlPath", urlPath,
		"page", catalog.Page,
		"pageSize", catalog.PageSize,
		"total", catalog.Total,
		"totalPages", (catalog.Total+catalog.PageSize-1)/catalog.PageSize,
	)

	modTime := effectiveModTime(catalog.ModTime)
	lastModified := httpModTime(modTime).UTC()
	if s.NoCache {
		lastModified = time.Time{}
	}
	html := s.EnableHTML && isBrowser(req)

	if s.cacheHeaders(w, req, feedKey(req, urlPath, html), modTime) {
		return nil
	}

	if html {
		return s.renderHTML(w, req, catalog)
	}

	navFeed := s.makeFeed(catalog, req)

	var content []byte
	// it is an acquisition feed
	if catalog.Type == pathTypeDirOfFiles {
		navFeed.Opds = "http://opds-spec.org/2010/catalog"
		acFeed := &opds.AcquisitionFeed{Feed: &navFeed, Dc: "http://purl.org/dc/terms/"}
		content, err = xml.MarshalIndent(acFeed, "  ", "    ")
		w.Header().Add("Content-Type", "application/atom+xml;profile=opds-catalog;kind=acquisition")
	} else { // it is a navigation feed
		navFeed.Opds = "http://opds-spec.org/2010/catalog"
		content, err = xml.MarshalIndent(navFeed, "  ", "    ")
		w.Header().Add("Content-Type", "application/atom+xml;profile=opds-catalog;kind=navigation")
	}
	if err != nil {
		slog.Error("error marshaling feed", "error", err)
		return err
	}

	content = append([]byte(xml.Header), content...)
	http.ServeContent(w, req, "feed.xml", lastModified, bytes.NewReader(content))

	return nil
}

// SearchHandler performs a basic filename search
func (s OPDS) SearchHandler(w http.ResponseWriter, req *http.Request) error {
	query := req.URL.Query().Get("q")
	if query == "" {
		http.Redirect(w, req, s.joinURL("/"), http.StatusFound)
		return nil
	}

	page := parsePage(req.URL.Query().Get("page"))

	sortBy := getSortFromQuery(req)
	if sortBy != "" {
		s.SortBy = sortBy
	}

	catalog := &Catalog{
		ID:    "search:" + query,
		Title: "Search results for: " + query,
		Type:  pathTypeDirOfFiles,
	}

	for _, mount := range s.mounts() {
		err := filepath.Walk(mount.Root, func(fp string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if ctxErr := req.Context().Err(); ctxErr != nil {
				return ctxErr
			}
			if fp != mount.Root && fileShouldBeIgnored(info.Name(), s.HideCalibreFiles, s.HideDotFiles) {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if fp != mount.Root && s.ShowCovers && !info.IsDir() && isFolderCoverName(info.Name()) {
				return nil
			}

			if !info.IsDir() && strings.Contains(strings.ToLower(info.Name()), strings.ToLower(query)) {
				relPath, err := filepath.Rel(mount.Root, fp)
				if err != nil {
					return err
				}
				relPath = filepath.ToSlash(relPath)
				if mount.Name != "" {
					relPath = mount.Name + "/" + relPath
				}
				catalog.Entries = append(catalog.Entries, CatalogEntry{
					Name:    relPath,
					Type:    pathTypeFile,
					ModTime: info.ModTime(),
					Size:    info.Size(),
				})
			}
			return nil
		})
		if err != nil {
			return err
		}
	}

	s.sortEntries(catalog.Entries)
	s.paginateCatalog(catalog, page)

	if s.NoCache {
		w.Header().Add("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Add("Expires", "0")
	}

	if s.EnableHTML {
		w.Header().Add("Vary", "Accept")
	}

	if s.EnableHTML && isBrowser(req) {
		return s.renderHTML(w, req, catalog)
	}

	navFeed := s.makeFeed(catalog, req)
	navFeed.Opds = "http://opds-spec.org/2010/catalog"
	acFeed := &opds.AcquisitionFeed{Feed: &navFeed, Dc: "http://purl.org/dc/terms/"}
	content, err := xml.MarshalIndent(acFeed, "  ", "    ")
	if err != nil {
		return err
	}

	w.Header().Add("Content-Type", "application/atom+xml;profile=opds-catalog;kind=acquisition")
	content = append([]byte(xml.Header), content...)
	http.ServeContent(w, req, "feed.xml", time.Time{}, bytes.NewReader(content))
	return nil
}

// OpenSearchHandler serves the OpenSearch description document
func (s OPDS) OpenSearchHandler(w http.ResponseWriter, req *http.Request) {
	searchURL := s.joinURL("/search?q={searchTerms}")
	name := s.libraryTitle()
	shortName := truncateRunes(name, 16)
	xmlStr := `<?xml version="1.0" encoding="UTF-8"?>
<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/">
  <ShortName>` + escapeXML(shortName) + `</ShortName>
  <Description>Search books in ` + escapeXML(name) + `</Description>
  <InputEncoding>UTF-8</InputEncoding>
  <OutputEncoding>UTF-8</OutputEncoding>
  <Url type="application/atom+xml;profile=opds-catalog;kind=acquisition" template="` + escapeXML(searchURL) + `"/>
</OpenSearchDescription>`
	w.Header().Set("Content-Type", "application/opensearchdescription+xml")
	w.Write([]byte(xmlStr))
}

// truncateRunes limits value to at most limit Unicode code points.
func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return strings.TrimSpace(string(runes[:limit]))
}

// escapeXML escapes value for use in XML text or attribute values.
func escapeXML(value string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}

func (s OPDS) joinURL(p string) string {
	if s.BaseURL == "" {
		return p
	}
	return strings.TrimSuffix(s.BaseURL, "/") + "/" + strings.TrimPrefix(p, "/")
}

// CoverHandler extracts and serves cover images from EPUB files
func (s OPDS) CoverHandler(w http.ResponseWriter, req *http.Request) error {
	filePath := req.URL.Query().Get("file")
	if filePath == "" {
		return fmt.Errorf("missing file parameter")
	}

	// Query().Get has already decoded the value
	mount, relPath, ok := s.resolveMount(filePath)
	if !ok {
		slog.Debug("cover mount not found", "file", filePath)
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	fPath := filepath.Join(mount.Root, filepath.FromSlash(relPath))

	// verifyPath avoid the http transversal by checking the path is under the mount root
	_, err := verifyPath(fPath, mount.Root)
	if err != nil {
		slog.Debug("verify path error for cover", "error", err)
		w.WriteHeader(http.StatusNotFound)
		return nil
	}

	info, err := os.Stat(fPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			slog.Debug("cover file not found", "path", fPath)
		} else {
			slog.Error("file stat error for cover", "error", err)
		}
		w.WriteHeader(http.StatusNotFound)
		return nil
	}

	coverData, contentType, err := extractEpubCover(fPath)
	if err != nil {
		slog.Error("error extracting cover", "path", fPath, "error", err)
		return err
	}

	if coverData == nil {
		w.WriteHeader(http.StatusNotFound)
		return nil
	}

	w.Header().Set("Content-Type", contentType)
	var serveModTime time.Time
	if s.NoCache {
		w.Header().Add("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Add("Expires", "0")
	} else {
		w.Header().Set("Cache-Control", "max-age=86400")
		serveModTime = httpModTime(effectiveModTime(info.ModTime())).UTC()
	}
	http.ServeContent(w, req, "cover", serveModTime, bytes.NewReader(coverData))
	return nil
}

// extractEpubCover extracts the cover image from an EPUB file
func extractEpubCover(epubPath string) ([]byte, string, error) {
	r, err := zip.OpenReader(epubPath)
	if err != nil {
		return nil, "", fmt.Errorf("opening epub: %w", err)
	}
	defer r.Close()

	var opfPath string
	for _, f := range r.File {
		if strings.HasSuffix(f.Name, ".opf") {
			opfPath = f.Name
			break
		}
	}

	if opfPath == "" {
		return nil, "", fmt.Errorf("no OPF file found")
	}

	f, err := r.Open(opfPath)
	if err != nil {
		return nil, "", fmt.Errorf("opening OPF: %w", err)
	}
	defer f.Close()

	opfContent, err := io.ReadAll(f)
	if err != nil {
		return nil, "", fmt.Errorf("reading OPF: %w", err)
	}

	var opf struct {
		Manifest struct {
			Items []struct {
				ID        string `xml:"id,attr"`
				Href      string `xml:"href,attr"`
				MediaType string `xml:"media-type,attr"`
			} `xml:"item"`
		} `xml:"manifest"`
	}

	decoder := xml.NewDecoder(bytes.NewReader(opfContent))
	if err := decoder.Decode(&opf); err != nil {
		return nil, "", fmt.Errorf("parsing OPF: %w", err)
	}

	coverPath := findEpubCover(r, opf.Manifest.Items, opfPath)
	if coverPath == "" {
		return nil, "", nil
	}

	coverFile, err := r.Open(coverPath)
	if err != nil {
		return nil, "", fmt.Errorf("opening cover: %w", err)
	}
	defer coverFile.Close()

	coverData, err := io.ReadAll(coverFile)
	if err != nil {
		return nil, "", fmt.Errorf("reading cover: %w", err)
	}

	ext := strings.ToLower(filepath.Ext(coverPath))
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	return coverData, contentType, nil
}

func (s OPDS) makeFeed(catalog *Catalog, req *http.Request) opds.Feed {
	feedType := navigationType
	if catalog.Type == pathTypeDirOfFiles {
		feedType = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	}

	feedBuilder := opds.FeedBuilder.
		ID(catalog.ID).
		Title(catalog.Title).
		Updated(feedUpdated(catalog)).
		AddLink(opds.LinkBuilder.Rel("start").Href(s.joinURL("/")).Type(navigationType).Build()).
		AddLink(opds.LinkBuilder.Rel("self").Href(s.joinURL(req.URL.EscapedPath())).Type(feedType).Build())

	if req.URL.Path != "/" && req.URL.Path != "" {
		parentPath := (&url.URL{Path: path.Dir(req.URL.Path)}).EscapedPath()
		if parentPath == "." {
			parentPath = "/"
		}
		feedBuilder = feedBuilder.AddLink(opds.LinkBuilder.
			Rel("up").
			Href(s.joinURL(parentPath)).
			Type(navigationType).
			Build())
	}

	if s.EnableSearch {
		feedBuilder = feedBuilder.AddLink(opds.LinkBuilder.
			Rel("search").
			Href(s.joinURL("/opensearch.xml")).
			Type("application/opensearchdescription+xml").
			Build())
	}

	if catalog.Cover != "" {
		coverHref := s.joinURL((&url.URL{Path: catalog.Cover}).String())
		feedBuilder = feedBuilder.AddLink(opds.LinkBuilder.
			Rel("http://opds-spec.org/image").
			Href(coverHref).
			Type(mime.TypeByExtension(filepath.Ext(catalog.Cover))).
			Build())
		feedBuilder = feedBuilder.AddLink(opds.LinkBuilder.
			Rel("http://opds-spec.org/image/thumbnail").
			Href(coverHref).
			Type(mime.TypeByExtension(filepath.Ext(catalog.Cover))).
			Build())
	}

	if !s.NoPagination && catalog.Total > catalog.PageSize {
		totalPages := (catalog.Total + catalog.PageSize - 1) / catalog.PageSize
		basePath := req.URL.EscapedPath()
		query := req.URL.Query()

		if catalog.Page > 1 {
			feedBuilder = feedBuilder.AddLink(opds.LinkBuilder.
				Rel("first").
				Href(s.joinURL(buildPageURL(basePath, query, 1))).
				Type(feedType).
				Build())
			feedBuilder = feedBuilder.AddLink(opds.LinkBuilder.
				Rel("previous").
				Href(s.joinURL(buildPageURL(basePath, query, catalog.Page-1))).
				Type(feedType).
				Build())
		}
		if catalog.Page < totalPages {
			feedBuilder = feedBuilder.AddLink(opds.LinkBuilder.
				Rel("next").
				Href(s.joinURL(buildPageURL(basePath, query, catalog.Page+1))).
				Type(feedType).
				Build())
			feedBuilder = feedBuilder.AddLink(opds.LinkBuilder.
				Rel("last").
				Href(s.joinURL(buildPageURL(basePath, query, totalPages))).
				Type(feedType).
				Build())
		}
	}

	if !s.NoPagination && catalog.Total > catalog.PageSize {
		crawlableQuery := cloneURLValues(req.URL.Query())
		crawlableQuery.Set("complete", "true")
		crawlableURL := req.URL.EscapedPath() + "?" + crawlableQuery.Encode()
		feedBuilder = feedBuilder.AddLink(opds.LinkBuilder.
			Rel("http://opds-spec.org/crawlable").
			Href(s.joinURL(crawlableURL)).
			Type(feedType).
			Build())
	}

	if catalog.Total > 1 {
		sortOptions := []struct{ label, value string }{
			{"Name", "name"},
			{"Date", "date"},
			{"Size", "size"},
		}
		basePath := req.URL.EscapedPath()
		query := req.URL.Query()
		for _, opt := range sortOptions {
			facetQuery := cloneURLValues(query)
			facetQuery.Set("sort", opt.value)
			facetURL := basePath + "?" + facetQuery.Encode()
			facetBuilder := opds.LinkBuilder.
				Rel("http://opds-spec.org/facet").
				Href(s.joinURL(facetURL)).
				Title(opt.label).
				Type(feedType).
				FacetGroup("Sort By")
			if opt.value == s.SortBy || (s.SortBy == "" && opt.value == "name") {
				facetBuilder = facetBuilder.ActiveFacet("true")
			}
			feedBuilder = feedBuilder.AddLink(facetBuilder.Build())
		}
	}

	for _, entry := range catalog.Entries {
		title := entry.Name
		if entry.Title != "" {
			title = entry.Title
		}

		var entryPath string
		if strings.HasPrefix(catalog.ID, "search:") {
			entryPath = "/" + entry.Name
		} else {
			entryPath = path.Join(req.URL.Path, entry.Name)
		}

		href := s.joinURL((&url.URL{Path: entryPath}).String())

		linkBuilder := opds.LinkBuilder.
			Rel(getRel(entry.Name, entry.Type)).
			Href(href).
			Type(s.getType(entry.Name, entry.Type))
		if entry.Type == pathTypeFile {
			linkBuilder = linkBuilder.Title(entry.Name)
		}

		entryBuilder := opds.EntryBuilder.
			ID(entryPath).
			Title(title).
			Published(entry.ModTime.UTC()).
			Updated(entry.ModTime.UTC()).
			AddLink(linkBuilder.Build())

		if entry.Author != "" {
			entryBuilder = entryBuilder.Author(&opds.Person{Name: entry.Author})
		}

		if s.ExtractMetadata && entry.Description != "" {
			text := opds.TextBuilder.Body(entry.Description).Build()
			entryBuilder = entryBuilder.Summary(&text)
		}

		if s.ExtractMetadata && entry.Series != "" {
			entryBuilder = entryBuilder.Series(entry.Series)
		}
		if s.ExtractMetadata && entry.SeriesIndex != "" {
			entryBuilder = entryBuilder.SeriesPosition(entry.SeriesIndex)
		}

		if s.ExtractMetadata && entry.CoverPath != "" && entry.Type == pathTypeFile {
			coverURL := s.joinURL("/cover?file=" + url.QueryEscape(entryPath))
			ext := strings.ToLower(filepath.Ext(entry.CoverPath))
			contentType := mime.TypeByExtension(ext)
			if contentType == "" {
				contentType = "image/jpeg"
			}
			entryBuilder = entryBuilder.AddLink(opds.LinkBuilder.
				Rel("http://opds-spec.org/image").
				Href(coverURL).
				Type(contentType).
				Build())
			entryBuilder = entryBuilder.AddLink(opds.LinkBuilder.
				Rel("http://opds-spec.org/image/thumbnail").
				Href(coverURL).
				Type(contentType).
				Build())
		}

		for _, subject := range entry.Subjects {
			entryBuilder = entryBuilder.AddCategory(opds.Category{
				Term:  subject,
				Label: subject,
			})
		}

		feedBuilder = feedBuilder.AddEntry(entryBuilder.Build())
	}
	return feedBuilder.Build()
}

func buildPageURL(basePath string, query url.Values, page int) string {
	query.Set("page", strconv.Itoa(page))
	return basePath + "?" + query.Encode()
}

var folderCoverBaseRank = map[string]int{
	"cover":  0,
	"folder": 1,
}

var folderCoverExtensionRank = map[string]int{
	".jpg":  0,
	".jpeg": 1,
	".png":  2,
	".webp": 3,
}

// folderCoverRank reports whether name is a folder cover image such as
// cover.jpg, Cover.PNG, folder.webp, or FOLDER.JPEG, and returns a rank where
// lower values win: cover beats folder, then .jpg, .jpeg, .png, .webp.
func folderCoverRank(name string) (int, bool) {
	ext := filepath.Ext(name)
	extRank, ok := folderCoverExtensionRank[strings.ToLower(ext)]
	if !ok {
		return 0, false
	}
	baseRank, ok := folderCoverBaseRank[strings.ToLower(strings.TrimSuffix(name, ext))]
	if !ok {
		return 0, false
	}
	return baseRank*len(folderCoverExtensionRank) + extRank, true
}

func isFolderCoverName(name string) bool {
	_, ok := folderCoverRank(name)
	return ok
}

func isCalibreFile(filename string) bool {
	return strings.HasSuffix(filename, ".opf") ||
		strings.HasPrefix(filename, "cover.") ||
		strings.HasPrefix(filename, "metadata.db") || // includes -journal/-wal
		filename == "metadata_db_prefs_backup.json" ||
		filename == ".caltrash" ||
		filename == ".calnotes"
}

func fileShouldBeIgnored(filename string, hideCalibreFiles, hideDotFiles bool) bool {
	// not ignore those directories
	if filename == currentDirectory || filename == parentDirectory {
		return includeFile
	}

	if hideDotFiles && strings.HasPrefix(filename, hiddenFilePrefix) {
		return ignoreFile
	}

	if hideCalibreFiles && isCalibreFile(filename) {
		return ignoreFile
	}

	return false
}

func getRel(name string, pathType int) string {
	if pathType == pathTypeDirOfFiles || pathType == pathTypeDirOfDirs {
		return "subsection"
	}

	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return "http://opds-spec.org/image/thumbnail"
	}

	// mobi, epub, etc
	return "http://opds-spec.org/acquisition/open-access"
}

func (s OPDS) getType(name string, pathType int) string {
	switch pathType {
	case pathTypeFile:
		ext := strings.ToLower(filepath.Ext(name))
		if s.MimeMap != nil {
			if mType, ok := s.MimeMap[ext]; ok {
				return mType
			}
		}
		return mime.TypeByExtension(ext)
	case pathTypeDirOfFiles:
		return "application/atom+xml;profile=opds-catalog;kind=acquisition"
	case pathTypeDirOfDirs:
		return "application/atom+xml;profile=opds-catalog;kind=navigation"
	default:
		return mime.TypeByExtension("xml")
	}
}

// pathType classifies a path using the same filters as directory listings,
// so ignored files (dotfiles, Calibre files, folder covers) do not turn a
// navigation folder into an acquisition feed.
func (s OPDS) pathType(dirpath string) int {
	fi, err := os.Stat(dirpath)
	if err != nil {
		slog.Error("getPathType os.Stat error", "error", err)
		return pathTypeFile
	}

	if isFile(fi) {
		return pathTypeFile
	}

	dirEntries, err := os.ReadDir(dirpath)
	if err != nil {
		slog.Error("getPathType: readDir error", "error", err)
	}

	for _, entry := range dirEntries {
		if !isFile(entry) {
			continue
		}
		name := entry.Name()
		if s.HideDotFiles && strings.HasPrefix(name, hiddenFilePrefix) {
			continue
		}
		if s.HideCalibreFiles && isCalibreFile(name) {
			continue
		}
		if s.ShowCovers && isFolderCoverName(name) {
			continue
		}
		return pathTypeDirOfFiles
	}
	return pathTypeDirOfDirs
}

func timeNowFunc() func() time.Time {
	t := time.Now()
	return func() time.Time { return t }
}

// verifyPath uses trustedRoot to avoid http path traversal
// from https://www.stackhawk.com/blog/golang-path-traversal-guide-examples-and-prevention/
func verifyPath(path, trustedRoot string) (string, error) {
	// clean is already used upstream but leaving this
	// to keep the functionality of the function as close as possible to the blog.
	c := filepath.Clean(path)

	// get the canonical path
	r, err := filepath.EvalSymlinks(c)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			slog.Debug("verifyPath path not found", "error", err)
		} else {
			slog.Error("verifyPath error", "error", err)
		}
		return c, errors.New("unsafe or invalid path specified")
	}

	if !inTrustedRoot(r, trustedRoot) {
		return r, errors.New("unsafe or invalid path specified")
	}

	return r, nil
}

func inTrustedRoot(path string, trustedRoot string) bool {
	path = filepath.Clean(path)
	trustedRoot = filepath.Clean(trustedRoot)
	if path == trustedRoot {
		return true
	}
	sep := string(filepath.Separator)
	return strings.HasPrefix(path, trustedRoot+sep)
}
