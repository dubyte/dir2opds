package service_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dubyte/dir2opds/internal/service"
	"github.com/dubyte/dir2opds/opds"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func touchTestData(t *testing.T, root string, modTime time.Time) {
	t.Helper()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, modTime, modTime)
	})
	require.NoError(t, err)
}

func TestHandler(t *testing.T) {
	// pre-setup
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	touchTestData(t, "testdata", time.Date(2020, 5, 25, 0, 0, 0, 0, time.UTC))

	tests := map[string]struct {
		input             string
		want              string
		WantedContentType string
		wantedStatusCode  int
	}{
		"feed (dir of dirs )":                 {input: "/", want: feed, WantedContentType: "application/atom+xml;profile=opds-catalog;kind=navigation", wantedStatusCode: 200},
		"acquisitionFeed(dir of files)":       {input: "/mybook", want: acquisitionFeed, WantedContentType: "application/atom+xml;profile=opds-catalog;kind=acquisition", wantedStatusCode: 200},
		"servingAFile":                        {input: "/mybook/mybook.txt", want: "Fixture", WantedContentType: "text/plain; charset=utf-8", wantedStatusCode: 200},
		"serving file with spaces":            {input: "/mybook/mybook%20copy.txt", want: "Fixture", WantedContentType: "text/plain; charset=utf-8", wantedStatusCode: 200},
		"http trasversal vulnerability check": {input: "/../../../../mybook", want: feed, WantedContentType: "application/atom+xml;profile=opds-catalog;kind=navigation", wantedStatusCode: 404},
		"browser request (HTML)":              {input: "/", want: "dir2opds", WantedContentType: "text/html; charset=utf-8", wantedStatusCode: 200},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// setup
			s := service.OPDS{
				TrustedRoot:      "testdata",
				HideCalibreFiles: true,
				HideDotFiles:     true,
				NoCache:          true,
				EnableHTML:       strings.Contains(name, "browser request"),
			}
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.input, nil)
			if strings.Contains(name, "browser request") {
				req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8")
			}
			service.TimeNow = func() time.Time {
				return time.Date(2020, 05, 25, 00, 00, 00, 0, time.UTC)
			}

			// act
			err := s.Handler(w, req)
			require.NoError(t, err)

			// post act
			resp := w.Result()
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			// verify
			require.Equal(t, tc.wantedStatusCode, resp.StatusCode)
			if tc.wantedStatusCode != http.StatusOK {
				return
			}
			assert.Equal(t, tc.WantedContentType, resp.Header.Get("Content-Type"))
			if name == "browser request (HTML)" {
				assert.Contains(t, string(body), tc.want)
			} else {
				assert.Equal(t, tc.want, string(body))
			}
		})
	}

}

func decodeFeed(t *testing.T, body string) opds.Feed {
	t.Helper()
	var feed opds.Feed
	require.NoError(t, xml.Unmarshal([]byte(body), &feed))
	return feed
}

func findLinkByHref(t *testing.T, feed opds.Feed, href string) opds.Link {
	t.Helper()
	for _, entry := range feed.Entry {
		for _, link := range entry.Link {
			if link.Href == href {
				return link
			}
		}
	}
	t.Fatalf("link with href %q not found in feed", href)
	return opds.Link{}
}

func TestSubsectionLinksOmitTitle(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "empty"), 0o755))
	require.NoError(t, os.Mkdir(filepath.Join(root, "pdf"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pdf", "book.pdf"), []byte("%PDF-1.4"), 0o644))

	s := service.OPDS{
		TrustedRoot:      root,
		HideCalibreFiles: true,
		HideDotFiles:     true,
		EnableSearch:     true,
	}

	t.Run("navigation and acquisition folder subsection links omit title", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		require.NoError(t, s.Handler(w, req))
		require.Equal(t, http.StatusOK, w.Result().StatusCode)

		feed := decodeFeed(t, w.Body.String())
		emptyLink := findLinkByHref(t, feed, "/empty")
		assert.Equal(t, "subsection", emptyLink.Rel)
		assert.Equal(t, "application/atom+xml;profile=opds-catalog;kind=navigation", emptyLink.Type)
		assert.Empty(t, emptyLink.Title)

		pdfLink := findLinkByHref(t, feed, "/pdf")
		assert.Equal(t, "subsection", pdfLink.Rel)
		assert.Equal(t, "application/atom+xml;profile=opds-catalog;kind=acquisition", pdfLink.Type)
		assert.Empty(t, pdfLink.Title)
	})

	t.Run("acquisition link keeps its file-name title", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/pdf", nil)
		require.NoError(t, s.Handler(w, req))
		require.Equal(t, http.StatusOK, w.Result().StatusCode)

		link := findLinkByHref(t, decodeFeed(t, w.Body.String()), "/pdf/book.pdf")
		assert.Equal(t, "http://opds-spec.org/acquisition/open-access", link.Rel)
		assert.Equal(t, "application/pdf", link.Type)
		assert.Equal(t, "book.pdf", link.Title)
	})

	t.Run("search result link keeps its file-name title", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=book", nil)
		require.NoError(t, s.SearchHandler(w, req))
		require.Equal(t, http.StatusOK, w.Result().StatusCode)

		link := findLinkByHref(t, decodeFeed(t, w.Body.String()), "/pdf/book.pdf")
		assert.Equal(t, "http://opds-spec.org/acquisition/open-access", link.Rel)
		assert.Equal(t, "application/pdf", link.Type)
		assert.Equal(t, "pdf/book.pdf", link.Title)
	})
}

func TestScan(t *testing.T) {
	s := service.OPDS{TrustedRoot: "testdata", HideCalibreFiles: true, HideDotFiles: true}

	t.Run("Scan root (dir of dirs)", func(t *testing.T) {
		catalog, err := s.Scan("testdata", "/", 1)
		require.NoError(t, err)
		assert.Equal(t, "/", catalog.ID)
		// testdata has 3 folders: emptyFolder, mybook, new folder
		assert.Len(t, catalog.Entries, 3)
	})

	t.Run("Scan mybook (dir of files)", func(t *testing.T) {
		catalog, err := s.Scan("testdata/mybook", "/mybook", 1)
		require.NoError(t, err)
		assert.Equal(t, "/mybook", catalog.ID)
		// mybook has 8 files but mybook.opf should be ignored
		assert.Len(t, catalog.Entries, 7)
		for _, entry := range catalog.Entries {
			assert.NotContains(t, entry.Name, ".opf")
		}
	})

	t.Run("Scan keeps books named like a cover and shows the folder cover", func(t *testing.T) {
		root := t.TempDir()
		for _, name := range []string{"Undercover.epub", "Discover.pdf", "cover.jpg"} {
			require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644))
		}
		s := service.OPDS{TrustedRoot: root, HideCalibreFiles: true, HideDotFiles: true, ShowCovers: true}
		catalog, err := s.Scan(root, "/", 1)
		require.NoError(t, err)
		names := []string{}
		for _, entry := range catalog.Entries {
			names = append(names, entry.Name)
		}
		assert.ElementsMatch(t, []string{"Undercover.epub", "Discover.pdf"}, names)
		assert.Equal(t, "/cover.jpg", catalog.Cover)
	})

	t.Run("Scan empty folder", func(t *testing.T) {
		catalog, err := s.Scan("testdata/emptyFolder", "/emptyFolder", 1)
		require.NoError(t, err)
		assert.Empty(t, catalog.Entries)
	})
}

func TestFlexibleFolderCovers(t *testing.T) {
	tests := []struct {
		name  string
		cover string
		mime  string
	}{
		{"lowercase jpg", "cover.jpg", "image/jpeg"},
		{"lowercase jpeg", "folder.jpeg", "image/jpeg"},
		{"uppercase png", "COVER.PNG", "image/png"},
		{"mixed-case webp", "Folder.WebP", "image/webp"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, tt.cover), []byte("image"), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(root, "book.epub"), []byte("x"), 0o644))

			s := service.OPDS{TrustedRoot: root, HideCalibreFiles: true, HideDotFiles: true, ShowCovers: true, NoCache: true}
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			require.NoError(t, s.Handler(w, req))
			require.Equal(t, http.StatusOK, w.Result().StatusCode)

			body := w.Body.String()
			assert.NotContains(t, body, "<title>"+tt.cover+"</title>", "cover image should not be listed as an entry")
			assert.Contains(t, body, `href="/`+tt.cover+`"`)
			assert.Contains(t, body, `rel="http://opds-spec.org/image"`)
			assert.Contains(t, body, `type="`+tt.mime+`"`)
		})
	}

	t.Run("cover preference beats folder and extension order", func(t *testing.T) {
		root := t.TempDir()
		for _, name := range []string{"folder.jpg", "cover.png", "Cover.JPG"} {
			require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644))
		}
		s := service.OPDS{TrustedRoot: root, HideCalibreFiles: false, HideDotFiles: true, ShowCovers: true}
		catalog, err := s.Scan(root, "/", 1)
		require.NoError(t, err)
		assert.Equal(t, "/Cover.JPG", catalog.Cover)
		assert.Empty(t, catalog.Entries)
	})

	t.Run("directory named like a cover is not treated as a cover", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, "cover.jpg"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "book.txt"), []byte("x"), 0o644))
		s := service.OPDS{TrustedRoot: root, HideCalibreFiles: false, HideDotFiles: true, ShowCovers: true}
		catalog, err := s.Scan(root, "/", 1)
		require.NoError(t, err)
		assert.Empty(t, catalog.Cover)
		names := make([]string, 0, len(catalog.Entries))
		for _, entry := range catalog.Entries {
			names = append(names, entry.Name)
		}
		assert.ElementsMatch(t, []string{"cover.jpg", "book.txt"}, names)
	})

	t.Run("books whose names resemble covers are still listed", func(t *testing.T) {
		root := t.TempDir()
		for _, name := range []string{"cover.epub", "folder.png.epub", "folder.png"} {
			require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644))
		}
		s := service.OPDS{TrustedRoot: root, HideCalibreFiles: false, HideDotFiles: true, ShowCovers: true}
		catalog, err := s.Scan(root, "/", 1)
		require.NoError(t, err)
		names := make([]string, 0, len(catalog.Entries))
		for _, entry := range catalog.Entries {
			names = append(names, entry.Name)
		}
		assert.ElementsMatch(t, []string{"cover.epub", "folder.png.epub"}, names)
		assert.Equal(t, "/folder.png", catalog.Cover)
	})

	t.Run("covers are listed normally when show-covers is disabled", func(t *testing.T) {
		root := t.TempDir()
		// The Calibre cover.* filter is case-sensitive, so uppercase names are listed here.
		require.NoError(t, os.WriteFile(filepath.Join(root, "Cover.PNG"), []byte("x"), 0o644))
		s := service.OPDS{TrustedRoot: root, HideCalibreFiles: true, HideDotFiles: true, ShowCovers: false}
		catalog, err := s.Scan(root, "/", 1)
		require.NoError(t, err)
		assert.Empty(t, catalog.Cover)
		require.Len(t, catalog.Entries, 1)
		assert.Equal(t, "Cover.PNG", catalog.Entries[0].Name)
	})
}

func TestBaseURL(t *testing.T) {
	s := service.OPDS{
		TrustedRoot: "testdata",
		BaseURL:     "https://opds.example.com",
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)

	err := s.Handler(w, req)
	require.NoError(t, err)

	resp := w.Result()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Contains(t, string(body), `href="https://opds.example.com/"`)
	assert.Contains(t, string(body), `href="https://opds.example.com/mybook"`)

	t.Run("Search with BaseURL", func(t *testing.T) {
		s.EnableSearch = true
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=mybook", nil)

		err := s.SearchHandler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		assert.Contains(t, string(body), `href="https://opds.example.com/mybook/mybook.epub"`)
	})

	t.Run("Search browser support", func(t *testing.T) {
		s.EnableSearch = true
		s.EnableHTML = true
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=mybook", nil)
		req.Header.Set("Accept", "text/html")

		err := s.SearchHandler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
		assert.Contains(t, string(body), "Search results for: mybook")
	})

	t.Run("OpenSearch with BaseURL", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/opensearch.xml", nil)

		s.OpenSearchHandler(w, req)

		resp := w.Result()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		assert.Contains(t, string(body), `template="https://opds.example.com/search?q={searchTerms}"`)
	})
}

func TestETagAndLastModified(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	s := service.OPDS{
		TrustedRoot:      "testdata",
		HideCalibreFiles: true,
		HideDotFiles:     true,
		EnableCache:      true,
	}

	t.Run("ETag header is set", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		service.TimeNow = func() time.Time {
			return time.Date(2020, 05, 25, 00, 00, 00, 0, time.UTC)
		}

		err := s.Handler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		assert.NotEmpty(t, resp.Header.Get("ETag"), "ETag header should be set")
		assert.Contains(t, resp.Header.Get("ETag"), `"`, "ETag should be quoted")
	})

	t.Run("Last-Modified header is set", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)

		err := s.Handler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		assert.NotEmpty(t, resp.Header.Get("Last-Modified"), "Last-Modified header should be set")
	})

	t.Run("304 Not Modified with If-None-Match", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		service.TimeNow = func() time.Time {
			return time.Date(2020, 05, 25, 00, 00, 00, 0, time.UTC)
		}

		err := s.Handler(w, req)
		require.NoError(t, err)

		etag := w.Result().Header.Get("ETag")

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/", nil)
		req2.Header.Set("If-None-Match", etag)

		err = s.Handler(w2, req2)
		require.NoError(t, err)

		assert.Equal(t, http.StatusNotModified, w2.Result().StatusCode)
	})

	t.Run("304 Not Modified with If-Modified-Since", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)

		err := s.Handler(w, req)
		require.NoError(t, err)

		lastModified := w.Result().Header.Get("Last-Modified")

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/", nil)
		req2.Header.Set("If-Modified-Since", lastModified)

		err = s.Handler(w2, req2)
		require.NoError(t, err)

		assert.Equal(t, http.StatusNotModified, w2.Result().StatusCode)
	})
}

var feed = `<?xml version="1.0" encoding="UTF-8"?>
  <feed xmlns="http://www.w3.org/2005/Atom" xmlns:opds="http://opds-spec.org/2010/catalog">
      <title>dir2opds</title>
      <id>/</id>
      <link rel="start" href="/" type="application/atom+xml;profile=opds-catalog;kind=navigation"></link>
      <link rel="self" href="/" type="application/atom+xml;profile=opds-catalog;kind=navigation"></link>
      <link rel="http://opds-spec.org/facet" href="/?sort=name" type="application/atom+xml;profile=opds-catalog;kind=navigation" title="Name" xmlns:catalog="http://opds-spec.org/2010/catalog" catalog:facetGroup="Sort By" catalog:activeFacet="true"></link>
      <link rel="http://opds-spec.org/facet" href="/?sort=date" type="application/atom+xml;profile=opds-catalog;kind=navigation" title="Date" xmlns:catalog="http://opds-spec.org/2010/catalog" catalog:facetGroup="Sort By"></link>
      <link rel="http://opds-spec.org/facet" href="/?sort=size" type="application/atom+xml;profile=opds-catalog;kind=navigation" title="Size" xmlns:catalog="http://opds-spec.org/2010/catalog" catalog:facetGroup="Sort By"></link>
      <updated>2020-05-25T00:00:00+00:00</updated>
      <entry>
          <title>emptyFolder</title>
          <id>/emptyFolder</id>
          <link rel="subsection" href="/emptyFolder" type="application/atom+xml;profile=opds-catalog;kind=navigation"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
      <entry>
          <title>mybook</title>
          <id>/mybook</id>
          <link rel="subsection" href="/mybook" type="application/atom+xml;profile=opds-catalog;kind=acquisition"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
      <entry>
          <title>new folder</title>
          <id>/new folder</id>
          <link rel="subsection" href="/new%20folder" type="application/atom+xml;profile=opds-catalog;kind=acquisition"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
  </feed>`

var acquisitionFeed = `<?xml version="1.0" encoding="UTF-8"?>
  <feed xmlns="http://www.w3.org/2005/Atom" xmlns:opds="http://opds-spec.org/2010/catalog" xmlns:dc="http://purl.org/dc/terms/">
      <title>mybook</title>
      <id>/mybook</id>
      <link rel="start" href="/" type="application/atom+xml;profile=opds-catalog;kind=navigation"></link>
      <link rel="self" href="/mybook" type="application/atom+xml;profile=opds-catalog;kind=acquisition"></link>
      <link rel="up" href="/" type="application/atom+xml;profile=opds-catalog;kind=navigation"></link>
      <link rel="http://opds-spec.org/facet" href="/mybook?sort=name" type="application/atom+xml;profile=opds-catalog;kind=acquisition" title="Name" xmlns:catalog="http://opds-spec.org/2010/catalog" catalog:facetGroup="Sort By" catalog:activeFacet="true"></link>
      <link rel="http://opds-spec.org/facet" href="/mybook?sort=date" type="application/atom+xml;profile=opds-catalog;kind=acquisition" title="Date" xmlns:catalog="http://opds-spec.org/2010/catalog" catalog:facetGroup="Sort By"></link>
      <link rel="http://opds-spec.org/facet" href="/mybook?sort=size" type="application/atom+xml;profile=opds-catalog;kind=acquisition" title="Size" xmlns:catalog="http://opds-spec.org/2010/catalog" catalog:facetGroup="Sort By"></link>
      <updated>2020-05-25T00:00:00+00:00</updated>
      <entry>
          <title>mybook copy.epub</title>
          <id>/mybook/mybook copy.epub</id>
          <link rel="http://opds-spec.org/acquisition/open-access" href="/mybook/mybook%20copy.epub" type="application/epub+zip" title="mybook copy.epub"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
      <entry>
          <title>mybook copy.txt</title>
          <id>/mybook/mybook copy.txt</id>
          <link rel="http://opds-spec.org/acquisition/open-access" href="/mybook/mybook%20copy.txt" type="text/plain; charset=utf-8" title="mybook copy.txt"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
      <entry>
          <title>mybook-win1251.fb2</title>
          <id>/mybook/mybook-win1251.fb2</id>
          <link rel="http://opds-spec.org/acquisition/open-access" href="/mybook/mybook-win1251.fb2" type="text/fb2+xml; charset=utf-8" title="mybook-win1251.fb2"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
      <entry>
          <title>mybook.epub</title>
          <id>/mybook/mybook.epub</id>
          <link rel="http://opds-spec.org/acquisition/open-access" href="/mybook/mybook.epub" type="application/epub+zip" title="mybook.epub"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
      <entry>
          <title>mybook.fb2</title>
          <id>/mybook/mybook.fb2</id>
          <link rel="http://opds-spec.org/acquisition/open-access" href="/mybook/mybook.fb2" type="text/fb2+xml; charset=utf-8" title="mybook.fb2"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
      <entry>
          <title>mybook.pdf</title>
          <id>/mybook/mybook.pdf</id>
          <link rel="http://opds-spec.org/acquisition/open-access" href="/mybook/mybook.pdf" type="application/pdf" title="mybook.pdf"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
      <entry>
          <title>mybook.txt</title>
          <id>/mybook/mybook.txt</id>
          <link rel="http://opds-spec.org/acquisition/open-access" href="/mybook/mybook.txt" type="text/plain; charset=utf-8" title="mybook.txt"></link>
          <published>2020-05-25T00:00:00+00:00</published>
          <updated>2020-05-25T00:00:00+00:00</updated>
      </entry>
  </feed>`

func TestContentRange(t *testing.T) {
	s := service.OPDS{
		TrustedRoot:      "testdata",
		HideCalibreFiles: true,
		HideDotFiles:     true,
	}

	t.Run("Range request returns 206 Partial Content", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/mybook/mybook.txt", nil)
		req.Header.Set("Range", "bytes=0-3")

		err := s.Handler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		assert.Equal(t, http.StatusPartialContent, resp.StatusCode)
		assert.Contains(t, resp.Header.Get("Content-Range"), "bytes 0-3/")
		assert.Equal(t, "Fixt", string(body))
	})

	t.Run("Range request with offset", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/mybook/mybook.txt", nil)
		req.Header.Set("Range", "bytes=4-")

		err := s.Handler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		assert.Equal(t, http.StatusPartialContent, resp.StatusCode)
		assert.Contains(t, resp.Header.Get("Content-Range"), "bytes 4-")
		assert.Equal(t, "ure", string(body))
	})

	t.Run("Accept-Ranges header is set for files", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/mybook/mybook.txt", nil)

		err := s.Handler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		assert.Equal(t, "bytes", resp.Header.Get("Accept-Ranges"))
	})

	t.Run("Invalid range returns 416 Requested Range Not Satisfiable", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/mybook/mybook.txt", nil)
		req.Header.Set("Range", "bytes=invalid")

		err := s.Handler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		assert.Equal(t, http.StatusRequestedRangeNotSatisfiable, resp.StatusCode)
	})
}

func TestCrawlableFeed(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	s := service.OPDS{
		TrustedRoot:      "testdata",
		HideCalibreFiles: true,
		HideDotFiles:     true,
		PageSize:         2,
	}

	t.Run("crawlable link appears in paginated feed", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		service.TimeNow = func() time.Time {
			return time.Date(2020, 05, 25, 00, 00, 00, 0, time.UTC)
		}

		err := s.Handler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		assert.Contains(t, string(body), `rel="http://opds-spec.org/crawlable"`)
		assert.Contains(t, string(body), `complete=true`)
	})

	t.Run("complete=true returns all entries unpaginated", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/?complete=true", nil)
		service.TimeNow = func() time.Time {
			return time.Date(2020, 05, 25, 00, 00, 00, 0, time.UTC)
		}

		err := s.Handler(w, req)
		require.NoError(t, err)

		resp := w.Result()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		assert.NotContains(t, string(body), `rel="first"`)
		assert.NotContains(t, string(body), `rel="next"`)
		assert.NotContains(t, string(body), `rel="http://opds-spec.org/crawlable"`)
		assert.Contains(t, string(body), "<title>emptyFolder</title>")
		assert.Contains(t, string(body), "<title>mybook</title>")
		assert.Contains(t, string(body), "<title>new folder</title>")
	})
}

func TestLastModifiedTracksChanges(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	processStart := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	t1 := time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	service.TimeNow = func() time.Time {
		return processStart
	}

	for name, enableCache := range map[string]bool{
		"default mode": false,
		"enable-cache": true,
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			book1 := filepath.Join(root, "book1.epub")
			require.NoError(t, os.WriteFile(book1, []byte("epub1"), 0o644))
			require.NoError(t, os.Chtimes(book1, t1, t1))
			require.NoError(t, os.Chtimes(root, t1, t1))

			s := service.OPDS{
				TrustedRoot:      root,
				HideCalibreFiles: true,
				HideDotFiles:     true,
				EnableCache:      enableCache,
			}

			w1 := httptest.NewRecorder()
			req1 := httptest.NewRequest(http.MethodGet, "/", nil)
			require.NoError(t, s.Handler(w1, req1))

			resp1 := w1.Result()
			assert.Equal(t, http.StatusOK, resp1.StatusCode)
			lm1 := resp1.Header.Get("Last-Modified")
			etag1 := resp1.Header.Get("ETag")
			assert.Equal(t, t1.Format(http.TimeFormat), lm1)

			// Add a newer book with mtime after both processStart and t1
			book2 := filepath.Join(root, "book2.epub")
			require.NoError(t, os.WriteFile(book2, []byte("epub2"), 0o644))
			require.NoError(t, os.Chtimes(book2, t2, t2))
			require.NoError(t, os.Chtimes(root, t2, t2))

			w2 := httptest.NewRecorder()
			req2 := httptest.NewRequest(http.MethodGet, "/", nil)
			req2.Header.Set("If-Modified-Since", lm1)
			require.NoError(t, s.Handler(w2, req2))

			resp2 := w2.Result()
			body2, err := io.ReadAll(resp2.Body)
			require.NoError(t, err)

			assert.Equal(t, http.StatusOK, resp2.StatusCode)
			assert.Equal(t, t2.Format(http.TimeFormat), resp2.Header.Get("Last-Modified"))
			if enableCache {
				assert.NotEqual(t, etag1, resp2.Header.Get("ETag"))
			}
			assert.Contains(t, string(body2), "book1.epub")
			assert.Contains(t, string(body2), "book2.epub")
			assert.Contains(t, string(body2), "<updated>2026-01-01T12:00:00+00:00</updated>")
		})
	}
}

func TestLastModifiedFloorsAtProcessStart(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	oldFileTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	processStart := time.Date(2026, 2, 1, 8, 30, 0, 0, time.UTC)

	service.TimeNow = func() time.Time {
		return processStart
	}

	root := t.TempDir()
	book := filepath.Join(root, "book.epub")
	require.NoError(t, os.WriteFile(book, []byte("epub"), 0o644))
	require.NoError(t, os.Chtimes(book, oldFileTime, oldFileTime))
	require.NoError(t, os.Chtimes(root, oldFileTime, oldFileTime))

	s := service.OPDS{
		TrustedRoot:      root,
		HideCalibreFiles: true,
		HideDotFiles:     true,
		EnableCache:      true,
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	require.NoError(t, s.Handler(w, req))

	resp := w.Result()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, processStart.Format(http.TimeFormat), resp.Header.Get("Last-Modified"))
	assert.Contains(t, string(body), "<updated>2025-01-01T00:00:00+00:00</updated>")
}

func TestLibraryTitle(t *testing.T) {
	s := service.OPDS{
		TrustedRoot:      "testdata",
		HideCalibreFiles: true,
		HideDotFiles:     true,
		EnableHTML:       true,
		EnableSearch:     true,
		Title:            "My & Library",
		NoCache:          true,
	}

	t.Run("root feed uses library title", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		require.NoError(t, s.Handler(w, req))
		body := w.Body.String()
		assert.Contains(t, body, "<title>My &amp; Library</title>")
		assert.NotContains(t, body, "Catalog in /")
	})

	t.Run("subfolder feed uses folder name", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/mybook", nil)
		require.NoError(t, s.Handler(w, req))
		body := w.Body.String()
		assert.Contains(t, body, "<title>mybook</title>")
		assert.NotContains(t, body, "Catalog in /mybook")
	})

	t.Run("OpenSearch uses escaped library title", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/opensearch.xml", nil)
		s.OpenSearchHandler(w, req)
		body := w.Body.String()
		assert.Contains(t, body, "<ShortName>My &amp; Library</ShortName>")
		assert.Contains(t, body, "<Description>Search books in My &amp; Library</Description>")
	})

	t.Run("HTML header and title use library title", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept", "text/html")
		require.NoError(t, s.Handler(w, req))
		body := w.Body.String()
		assert.Contains(t, body, "<h1>My &amp; Library</h1>")
		assert.Contains(t, body, "<title>My &amp; Library</title>")
		assert.NotContains(t, body, "My &amp; Library - My &amp; Library")

		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/mybook", nil)
		req.Header.Set("Accept", "text/html")
		require.NoError(t, s.Handler(w, req))
		body = w.Body.String()
		assert.Contains(t, body, "<h1>My &amp; Library</h1>")
		assert.Contains(t, body, "<title>mybook - My &amp; Library</title>")
	})

	t.Run("whitespace-only title falls back to defaults", func(t *testing.T) {
		s := service.OPDS{TrustedRoot: "testdata", HideCalibreFiles: true, HideDotFiles: true, EnableHTML: true, EnableSearch: true, Title: "   ", NoCache: true}

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		require.NoError(t, s.Handler(w, req))
		assert.Contains(t, w.Body.String(), "<title>dir2opds</title>")
		assert.NotContains(t, w.Body.String(), "Catalog in /")

		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept", "text/html")
		require.NoError(t, s.Handler(w, req))
		body := w.Body.String()
		assert.Contains(t, body, "<h1>dir2opds</h1>")
		assert.Contains(t, body, "<title>dir2opds</title>")

		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/opensearch.xml", nil)
		s.OpenSearchHandler(w, req)
		body = w.Body.String()
		assert.Contains(t, body, "<ShortName>dir2opds</ShortName>")
		assert.Contains(t, body, "<Description>Search books in dir2opds</Description>")
	})

	t.Run("long library title is truncated for OpenSearch ShortName", func(t *testing.T) {
		s := service.OPDS{Title: "A Very Long Library Name"}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/opensearch.xml", nil)
		s.OpenSearchHandler(w, req)
		body := w.Body.String()
		assert.Contains(t, body, "<ShortName>A Very Long Libr</ShortName>")
		assert.Contains(t, body, "<Description>Search books in A Very Long Library Name</Description>")
	})

	t.Run("OpenSearch escapes base URL ampersands", func(t *testing.T) {
		s := service.OPDS{Title: "Library", BaseURL: "https://opds.example.com/?x=1&y=2"}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/opensearch.xml", nil)
		s.OpenSearchHandler(w, req)
		body := w.Body.String()
		assert.Contains(t, body, `template="https://opds.example.com/?x=1&amp;y=2/search?q={searchTerms}"`)
		assert.NotContains(t, body, "x=1&y=2")
	})

	t.Run("named mounts use library title at root and mount name below", func(t *testing.T) {
		base := t.TempDir()
		books := filepath.Join(base, "books")
		comics := filepath.Join(base, "comics")
		require.NoError(t, os.MkdirAll(books, 0o755))
		require.NoError(t, os.MkdirAll(comics, 0o755))
		s := service.OPDS{
			Mounts: []service.Mount{
				{Name: "books", Root: books},
				{Name: "comics", Root: comics},
			},
			HideCalibreFiles: true,
			HideDotFiles:     true,
			Title:            "Mount Library",
			NoCache:          true,
		}

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		require.NoError(t, s.Handler(w, req))
		assert.Contains(t, w.Body.String(), "<title>Mount Library</title>")

		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/comics", nil)
		require.NoError(t, s.Handler(w, req))
		assert.Contains(t, w.Body.String(), "<title>comics</title>")
	})

	t.Run("nested folder feed uses its folder name", func(t *testing.T) {
		root := t.TempDir()
		nested := filepath.Join(root, "a", "b")
		require.NoError(t, os.MkdirAll(nested, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(nested, "book.txt"), []byte("x"), 0o644))
		s := service.OPDS{TrustedRoot: root, HideCalibreFiles: true, HideDotFiles: true, Title: "Library", NoCache: true}

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/a/b", nil)
		require.NoError(t, s.Handler(w, req))
		assert.Contains(t, w.Body.String(), "<title>b</title>")
	})
}

func TestSearchFeedHasNoLastModified(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	fixedStart := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	service.TimeNow = func() time.Time {
		return fixedStart
	}

	s := service.OPDS{
		TrustedRoot:      "testdata",
		HideCalibreFiles: true,
		HideDotFiles:     true,
		EnableSearch:     true,
		EnableCache:      true,
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/search?q=mybook", nil)
	require.NoError(t, s.SearchHandler(w, req))

	resp := w.Result()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("Last-Modified"))
	assert.Empty(t, resp.Header.Get("ETag"))
	assert.Contains(t, string(body), "<updated>2026-03-01T09:00:00+00:00</updated>")
}

func TestETagVariesByRequest(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	service.TimeNow = func() time.Time {
		return time.Date(2020, 5, 25, 0, 0, 0, 0, time.UTC)
	}

	s := service.OPDS{
		TrustedRoot:      "testdata",
		HideCalibreFiles: true,
		HideDotFiles:     true,
		EnableCache:      true,
		EnableHTML:       true,
	}

	tests := map[string]struct {
		targetA, acceptA string
		targetB, acceptB string
	}{
		"sort": {
			targetA: "/?sort=name",
			targetB: "/?sort=date",
		},
		"html vs xml": {
			targetA: "/",
			targetB: "/",
			acceptB: "text/html",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			get := func(target, accept, ifNoneMatch string) *http.Response {
				w := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, target, nil)
				if accept != "" {
					req.Header.Set("Accept", accept)
				}
				if ifNoneMatch != "" {
					req.Header.Set("If-None-Match", ifNoneMatch)
				}
				require.NoError(t, s.Handler(w, req))
				return w.Result()
			}

			respA := get(tc.targetA, tc.acceptA, "")
			etagA := respA.Header.Get("ETag")
			require.NotEmpty(t, etagA)
			assert.Contains(t, respA.Header.Values("Vary"), "Accept")

			etagB := get(tc.targetB, tc.acceptB, "").Header.Get("ETag")
			require.NotEmpty(t, etagB)
			assert.NotEqual(t, etagA, etagB, "variants must have distinct ETags")

			// Cross-variant If-None-Match must return 200, not 304
			assert.Equal(t, http.StatusOK, get(tc.targetB, tc.acceptB, etagA).StatusCode)
		})
	}
}

func TestSubSecondEditInvalidatesETag(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	processStart := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	t1 := time.Date(2026, 1, 1, 11, 0, 0, 100_000_000, time.UTC)
	t2 := time.Date(2026, 1, 1, 11, 0, 0, 500_000_000, time.UTC)

	service.TimeNow = func() time.Time {
		return processStart
	}

	root := t.TempDir()
	book1 := filepath.Join(root, "book1.epub")
	require.NoError(t, os.WriteFile(book1, []byte("epub1"), 0o644))
	require.NoError(t, os.Chtimes(book1, t1, t1))
	require.NoError(t, os.Chtimes(root, t1, t1))

	s := service.OPDS{
		TrustedRoot:      root,
		HideCalibreFiles: true,
		HideDotFiles:     true,
		EnableCache:      true,
	}

	w1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	require.NoError(t, s.Handler(w1, req1))
	etag1 := w1.Result().Header.Get("ETag")
	lm1 := w1.Result().Header.Get("Last-Modified")

	// Sub-second update within the same second
	require.NoError(t, os.Chtimes(book1, t2, t2))
	require.NoError(t, os.Chtimes(root, t2, t2))

	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.Header.Set("If-None-Match", etag1)
	req2.Header.Set("If-Modified-Since", lm1)
	require.NoError(t, s.Handler(w2, req2))

	resp2 := w2.Result()
	assert.Equal(t, http.StatusOK, resp2.StatusCode, "new ETag must win over same-second If-Modified-Since")
	assert.NotEqual(t, etag1, resp2.Header.Get("ETag"))
}

func TestNoCacheSuppresses304(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	fixedStart := time.Date(2020, 5, 25, 0, 0, 0, 0, time.UTC)
	service.TimeNow = func() time.Time {
		return fixedStart
	}

	s := service.OPDS{
		TrustedRoot:      "testdata",
		HideCalibreFiles: true,
		HideDotFiles:     true,
		NoCache:          true,
		EnableCache:      true,
		EnableSearch:     true,
	}

	t.Run("feed with NoCache and EnableCache emits no validators and never returns 304", func(t *testing.T) {
		w1 := httptest.NewRecorder()
		req1 := httptest.NewRequest(http.MethodGet, "/", nil)
		require.NoError(t, s.Handler(w1, req1))

		resp1 := w1.Result()
		assert.Equal(t, http.StatusOK, resp1.StatusCode)
		assert.Equal(t, "no-cache, no-store, must-revalidate", resp1.Header.Get("Cache-Control"))
		assert.Equal(t, "0", resp1.Header.Get("Expires"))
		assert.Empty(t, resp1.Header.Get("ETag"))
		assert.Empty(t, resp1.Header.Get("Last-Modified"))

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/", nil)
		req2.Header.Set("If-Modified-Since", fixedStart.Format(http.TimeFormat))
		req2.Header.Set("If-None-Match", `W/"deadbeefdeadbeef"`)
		require.NoError(t, s.Handler(w2, req2))

		assert.Equal(t, http.StatusOK, w2.Result().StatusCode)
	})

	t.Run("search with NoCache sets Cache-Control headers", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=mybook", nil)
		require.NoError(t, s.SearchHandler(w, req))

		resp := w.Result()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "no-cache, no-store, must-revalidate", resp.Header.Get("Cache-Control"))
		assert.Equal(t, "0", resp.Header.Get("Expires"))
		assert.Empty(t, resp.Header.Get("Last-Modified"))
	})
}

func writeTestEpubWithCover(t *testing.T, epubPath string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	opf := `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>Test Book</dc:title>
  </metadata>
  <manifest>
    <item id="cover-image" href="cover.jpg" media-type="image/jpeg"/>
  </manifest>
</package>`
	fw, err := zw.Create("content.opf")
	require.NoError(t, err)
	_, err = fw.Write([]byte(opf))
	require.NoError(t, err)

	cw, err := zw.Create("cover.jpg")
	require.NoError(t, err)
	_, err = cw.Write([]byte("\xff\xd8\xff\xe0fakejpeg"))
	require.NoError(t, err)

	require.NoError(t, zw.Close())
	require.NoError(t, os.WriteFile(epubPath, buf.Bytes(), 0o644))
}

func TestCoverHandlerCaching(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	processStart := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	fileTime := time.Date(2026, 1, 2, 15, 30, 45, 789_000_000, time.UTC)
	expectedLM := time.Date(2026, 1, 2, 15, 30, 45, 0, time.UTC).Format(http.TimeFormat)

	service.TimeNow = func() time.Time {
		return processStart
	}

	root := t.TempDir()
	epubPath := filepath.Join(root, "book.epub")
	writeTestEpubWithCover(t, epubPath)
	require.NoError(t, os.Chtimes(epubPath, fileTime, fileTime))

	t.Run("default mode sets truthful Last-Modified and answers 304", func(t *testing.T) {
		s := service.OPDS{TrustedRoot: root}

		w1 := httptest.NewRecorder()
		req1 := httptest.NewRequest(http.MethodGet, "/cover?file=/book.epub", nil)
		require.NoError(t, s.CoverHandler(w1, req1))

		resp1 := w1.Result()
		assert.Equal(t, http.StatusOK, resp1.StatusCode)
		assert.Equal(t, "max-age=86400", resp1.Header.Get("Cache-Control"))
		assert.Equal(t, expectedLM, resp1.Header.Get("Last-Modified"))

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/cover?file=/book.epub", nil)
		req2.Header.Set("If-Modified-Since", expectedLM)
		require.NoError(t, s.CoverHandler(w2, req2))

		assert.Equal(t, http.StatusNotModified, w2.Result().StatusCode)
	})

	t.Run("NoCache suppresses max-age, Last-Modified and 304", func(t *testing.T) {
		s := service.OPDS{TrustedRoot: root, NoCache: true}

		w1 := httptest.NewRecorder()
		req1 := httptest.NewRequest(http.MethodGet, "/cover?file=/book.epub", nil)
		require.NoError(t, s.CoverHandler(w1, req1))

		resp1 := w1.Result()
		assert.Equal(t, http.StatusOK, resp1.StatusCode)
		assert.Equal(t, "no-cache, no-store, must-revalidate", resp1.Header.Get("Cache-Control"))
		assert.Empty(t, resp1.Header.Get("Last-Modified"))

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/cover?file=/book.epub", nil)
		req2.Header.Set("If-Modified-Since", expectedLM)
		require.NoError(t, s.CoverHandler(w2, req2))

		assert.Equal(t, http.StatusOK, w2.Result().StatusCode)
	})
}

func TestHTMLCaching(t *testing.T) {
	nowFn := service.TimeNow
	defer func() {
		service.TimeNow = nowFn
	}()

	processStart := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	fileTime := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	expectedLM := fileTime.Format(http.TimeFormat)

	service.TimeNow = func() time.Time {
		return processStart
	}

	root := t.TempDir()
	book := filepath.Join(root, "book.epub")
	require.NoError(t, os.WriteFile(book, []byte("epub"), 0o644))
	require.NoError(t, os.Chtimes(book, fileTime, fileTime))
	require.NoError(t, os.Chtimes(root, fileTime, fileTime))

	t.Run("default mode HTML emits Last-Modified and answers 304", func(t *testing.T) {
		s := service.OPDS{
			TrustedRoot:      root,
			HideCalibreFiles: true,
			HideDotFiles:     true,
			EnableHTML:       true,
		}

		w1 := httptest.NewRecorder()
		req1 := httptest.NewRequest(http.MethodGet, "/", nil)
		req1.Header.Set("Accept", "text/html")
		require.NoError(t, s.Handler(w1, req1))

		resp1 := w1.Result()
		assert.Equal(t, http.StatusOK, resp1.StatusCode)
		assert.Equal(t, expectedLM, resp1.Header.Get("Last-Modified"))

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/", nil)
		req2.Header.Set("Accept", "text/html")
		req2.Header.Set("If-Modified-Since", expectedLM)
		require.NoError(t, s.Handler(w2, req2))

		assert.Equal(t, http.StatusNotModified, w2.Result().StatusCode)
	})

	t.Run("NoCache HTML suppresses Last-Modified and 304", func(t *testing.T) {
		s := service.OPDS{
			TrustedRoot:      root,
			HideCalibreFiles: true,
			HideDotFiles:     true,
			EnableHTML:       true,
			NoCache:          true,
		}

		w1 := httptest.NewRecorder()
		req1 := httptest.NewRequest(http.MethodGet, "/", nil)
		req1.Header.Set("Accept", "text/html")
		require.NoError(t, s.Handler(w1, req1))

		resp1 := w1.Result()
		assert.Equal(t, http.StatusOK, resp1.StatusCode)
		assert.Empty(t, resp1.Header.Get("Last-Modified"))

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/", nil)
		req2.Header.Set("Accept", "text/html")
		req2.Header.Set("If-Modified-Since", expectedLM)
		require.NoError(t, s.Handler(w2, req2))

		assert.Equal(t, http.StatusOK, w2.Result().StatusCode)
	})
}

func TestHandlerServesNamesWithPercent(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "Top 10% Tips.txt"), []byte("tips"), 0o644))
	writeTestEpubWithCover(t, filepath.Join(root, "Top 10% Tips.epub"))
	s := service.OPDS{TrustedRoot: root, NoCache: true}

	t.Run("Handler serves file with percent in name", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/Top%2010%25%20Tips.txt", nil)

		require.NoError(t, s.Handler(w, req))

		require.Equal(t, http.StatusOK, w.Result().StatusCode)
		assert.Equal(t, "tips", w.Body.String())
	})

	t.Run("CoverHandler serves cover for file with percent in name", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/cover?file=%2FTop+10%25+Tips.epub", nil)

		require.NoError(t, s.CoverHandler(w, req))

		require.Equal(t, http.StatusOK, w.Result().StatusCode)
		assert.Equal(t, "image/jpeg", w.Result().Header.Get("Content-Type"))
	})
}

func TestFeedLinksEscapeFolderName(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "C# Programming")
	subDir := filepath.Join(dir, "Part 1")
	require.NoError(t, os.MkdirAll(subDir, 0o755))
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(subDir, name), []byte(name), 0o644))
	}
	s := service.OPDS{TrustedRoot: root, NoCache: true, PageSize: 2}

	t.Run("self, pagination, crawlable and facet links are escaped", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/C%23%20Programming", nil)

		require.NoError(t, s.Handler(w, req))

		body := w.Body.String()
		assert.Contains(t, body, `rel="self" href="/C%23%20Programming"`)
		assert.Contains(t, body, `href="/C%23%20Programming?page=2"`)
		assert.Contains(t, body, `href="/C%23%20Programming?complete=true"`)
		assert.Contains(t, body, `href="/C%23%20Programming?sort=name"`)
		assert.NotContains(t, body, `href="/C# Programming`)
	})

	t.Run("up link escapes parent folder name", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/C%23%20Programming/Part%201", nil)

		require.NoError(t, s.Handler(w, req))

		body := w.Body.String()
		assert.Contains(t, body, `rel="up" href="/C%23%20Programming"`)
		assert.NotContains(t, body, `href="/C# Programming`)
	})
}

func TestNamedMounts(t *testing.T) {
	base := t.TempDir()
	booksDir := filepath.Join(base, "books")
	pdfsDir := filepath.Join(base, "pdfs")
	seriesDir := filepath.Join(booksDir, "series")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))
	require.NoError(t, os.MkdirAll(pdfsDir, 0o755))
	writeTestEpubWithCover(t, filepath.Join(booksDir, "book.epub"))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "sequel.epub"), []byte("sequel"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(booksDir, ".secret"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(booksDir, ".secret", "hidden.epub"), []byte("hidden"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(pdfsDir, "paper.pdf"), []byte("%PDF-1.4"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(base, "secret.txt"), []byte("secret"), 0o644))

	s := service.OPDS{
		Mounts: []service.Mount{
			{Name: "books", Root: booksDir},
			{Name: "pdfs", Root: pdfsDir},
		},
		HideCalibreFiles: true,
		HideDotFiles:     true,
		ExtractMetadata:  true,
		NoCache:          true,
	}

	t.Run("root navigation lists mounts", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		require.NoError(t, s.Handler(w, req))

		resp := w.Result()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "application/atom+xml;profile=opds-catalog;kind=navigation", resp.Header.Get("Content-Type"))
		body := w.Body.String()
		assert.Contains(t, body, `<title>books</title>`)
		assert.Contains(t, body, `rel="subsection" href="/books" type="application/atom+xml;profile=opds-catalog;kind=acquisition"`)
		assert.Contains(t, body, `<title>pdfs</title>`)
		assert.Contains(t, body, `rel="subsection" href="/pdfs" type="application/atom+xml;profile=opds-catalog;kind=acquisition"`)
		assert.NotContains(t, body, "paper.pdf")
	})

	t.Run("mount root serves its directory", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/books", nil)
		require.NoError(t, s.Handler(w, req))

		resp := w.Result()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "application/atom+xml;profile=opds-catalog;kind=acquisition", resp.Header.Get("Content-Type"))
		body := w.Body.String()
		assert.Contains(t, body, `href="/books/book.epub"`)
		assert.Contains(t, body, `<id>/books/book.epub</id>`)
		assert.Contains(t, body, `rel="subsection" href="/books/series"`)
		assert.NotContains(t, body, "secret.txt")
	})

	t.Run("nested file under mount is served", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/books/series/sequel.epub", nil)
		require.NoError(t, s.Handler(w, req))

		assert.Equal(t, http.StatusOK, w.Result().StatusCode)
		assert.Equal(t, "sequel", w.Body.String())
	})

	t.Run("cover resolves under mount", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/cover?file=/books/book.epub", nil)
		require.NoError(t, s.CoverHandler(w, req))

		assert.Equal(t, http.StatusOK, w.Result().StatusCode)
		assert.Equal(t, "image/jpeg", w.Result().Header.Get("Content-Type"))
	})

	t.Run("paths cannot escape a mount", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/books/../secret.txt", nil)
		req.URL.Path = "/books/../secret.txt"
		require.NoError(t, s.Handler(w, req))

		assert.Equal(t, http.StatusNotFound, w.Result().StatusCode)
		assert.NotContains(t, w.Body.String(), "secret")
	})

	t.Run("unknown mount returns 404", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/missing/file.epub", nil)
		require.NoError(t, s.Handler(w, req))

		assert.Equal(t, http.StatusNotFound, w.Result().StatusCode)
	})

	t.Run("search walks every mount with URL prefixes", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=sequel", nil)
		require.NoError(t, s.SearchHandler(w, req))
		assert.Contains(t, w.Body.String(), `href="/books/series/sequel.epub"`)
		assert.Contains(t, w.Body.String(), `<id>/books/series/sequel.epub</id>`)

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/search?q=paper", nil)
		require.NoError(t, s.SearchHandler(w2, req2))
		assert.Contains(t, w2.Body.String(), `href="/pdfs/paper.pdf"`)
	})

	t.Run("search covers dot-named mount roots but still skips hidden nested paths", func(t *testing.T) {
		hiddenRoot := filepath.Join(base, ".hidden")
		require.NoError(t, os.MkdirAll(hiddenRoot, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(hiddenRoot, "hiddenbook.epub"), []byte("x"), 0o644))

		withHiddenMount := s
		withHiddenMount.Mounts = append([]service.Mount{{Name: ".hidden", Root: hiddenRoot}}, s.Mounts...)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=hidden", nil)
		require.NoError(t, withHiddenMount.SearchHandler(w, req))

		body := w.Body.String()
		assert.Contains(t, body, `href="/.hidden/hiddenbook.epub"`)
		assert.NotContains(t, body, "hidden.epub")
	})

	t.Run("HTML search links stay under the mount prefix", func(t *testing.T) {
		html := s
		html.EnableHTML = true
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=sequel", nil)
		req.Header.Set("Accept", "text/html")
		require.NoError(t, html.SearchHandler(w, req))

		body := w.Body.String()
		assert.Contains(t, body, `href="/books/series/sequel.epub"`)
		assert.NotContains(t, body, `href="/series/sequel.epub"`)
	})

	t.Run("HTML mount view keeps cover and entry links under mount prefix", func(t *testing.T) {
		html := s
		html.EnableHTML = true
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/books", nil)
		req.Header.Set("Accept", "text/html")
		require.NoError(t, html.Handler(w, req))

		body := w.Body.String()
		assert.Contains(t, body, `href="/books/book.epub"`)
		assert.Contains(t, body, `src="/cover?file=%2Fbooks%2Fbook.epub"`)
	})

	t.Run("mount root paginates", func(t *testing.T) {
		paged := s
		paged.PageSize = 1

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/?page=1", nil)
		require.NoError(t, paged.Handler(w, req))
		assert.Contains(t, w.Body.String(), `href="/books"`)
		assert.NotContains(t, w.Body.String(), `href="/pdfs"`)

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/?page=2", nil)
		require.NoError(t, paged.Handler(w2, req2))
		assert.Contains(t, w2.Body.String(), `href="/pdfs"`)
		assert.NotContains(t, w2.Body.String(), `href="/books"`)
	})

	t.Run("HTML root links mounts", func(t *testing.T) {
		html := s
		html.EnableHTML = true
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept", "text/html")
		require.NoError(t, html.Handler(w, req))

		assert.Equal(t, http.StatusOK, w.Result().StatusCode)
		assert.Contains(t, w.Body.String(), `href="/books"`)
		assert.Contains(t, w.Body.String(), `href="/pdfs"`)
	})

	t.Run("single unnamed mount serves directly at root", func(t *testing.T) {
		direct := service.OPDS{
			Mounts:           []service.Mount{{Root: booksDir}},
			HideCalibreFiles: true,
			HideDotFiles:     true,
			NoCache:          true,
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		require.NoError(t, direct.Handler(w, req))

		resp := w.Result()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "application/atom+xml;profile=opds-catalog;kind=acquisition", resp.Header.Get("Content-Type"))
		assert.Contains(t, w.Body.String(), `href="/book.epub"`)
	})

	t.Run("single named mount still gets a root listing", func(t *testing.T) {
		single := service.OPDS{
			Mounts:           []service.Mount{{Name: "books", Root: booksDir}},
			HideCalibreFiles: true,
			HideDotFiles:     true,
			NoCache:          true,
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		require.NoError(t, single.Handler(w, req))
		assert.Contains(t, w.Body.String(), `href="/books"`)

		w2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/books", nil)
		require.NoError(t, single.Handler(w2, req2))
		assert.Contains(t, w2.Body.String(), `href="/books/book.epub"`)
	})
}

func TestHTMLLinksEscapeFolderName(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "C# Programming")
	subDir := filepath.Join(dir, "Part 1")
	require.NoError(t, os.MkdirAll(subDir, 0o755))
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(subDir, name), []byte(name), 0o644))
	}
	s := service.OPDS{TrustedRoot: root, NoCache: true, PageSize: 2, EnableHTML: true}

	t.Run("pagination and breadcrumb links are escaped", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/C%23%20Programming/Part%201", nil)
		req.Header.Set("Accept", "text/html")

		require.NoError(t, s.Handler(w, req))

		body := w.Body.String()
		assert.Contains(t, body, `<a href="/C%23%20Programming">C# Programming</a>`)
		assert.Contains(t, body, `<a href="/C%23%20Programming/Part%201">Part 1</a>`)
		assert.Contains(t, body, `href="/C%23%20Programming/Part%201?page=2"`)
		assert.NotContains(t, body, `href="/C#`)
	})
}

func TestFolderClassificationIgnoresFilteredFiles(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "sub"), 0o755))
	for _, name := range []string{"cover.jpg", "folder.png", "metadata.opf", ".hidden"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644))
	}
	s := service.OPDS{
		TrustedRoot:      root,
		HideCalibreFiles: true,
		HideDotFiles:     true,
		ShowCovers:       true,
		NoCache:          true,
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	require.NoError(t, s.Handler(w, req))
	resp := w.Result()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/atom+xml;profile=opds-catalog;kind=navigation", resp.Header.Get("Content-Type"))
	body := w.Body.String()
	assert.Contains(t, body, `href="/sub"`)
	assert.Contains(t, body, `rel="http://opds-spec.org/image" href="/cover.jpg"`)
	assert.NotContains(t, body, `href="/metadata.opf"`)
	assert.NotContains(t, body, `href="/folder.png"`)
	assert.NotContains(t, body, `href="/.hidden"`)

	t.Run("disabled filters count those files as content", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, "sub"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "folder.png"), []byte("x"), 0o644))
		open := service.OPDS{TrustedRoot: root, HideCalibreFiles: false, HideDotFiles: false, ShowCovers: false, NoCache: true}
		w := httptest.NewRecorder()
		require.NoError(t, open.Handler(w, httptest.NewRequest(http.MethodGet, "/", nil)))
		assert.Equal(t, "application/atom+xml;profile=opds-catalog;kind=acquisition", w.Result().Header.Get("Content-Type"))
	})
}

func TestHTMLUsesBaseURL(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	writeTestEpubWithCover(t, filepath.Join(sub, "a.epub"))
	writeTestEpubWithCover(t, filepath.Join(sub, "b.epub"))

	s := service.OPDS{
		TrustedRoot:      root,
		HideCalibreFiles: true,
		HideDotFiles:     true,
		EnableHTML:       true,
		EnableSearch:     true,
		ExtractMetadata:  true,
		BaseURL:          "https://example.com/opds",
		PageSize:         1,
		NoCache:          true,
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	require.NoError(t, s.Handler(w, req))
	body := w.Body.String()
	assert.Contains(t, body, `action="https://example.com/opds/search"`)
	assert.Contains(t, body, `<a href="https://example.com/opds/">Home</a>`)
	assert.Contains(t, body, `href="https://example.com/opds/sub"`)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/sub", nil)
	req.Header.Set("Accept", "text/html")
	require.NoError(t, s.Handler(w, req))
	body = w.Body.String()
	assert.Contains(t, body, `<a href="https://example.com/opds/sub">sub</a>`)
	assert.Contains(t, body, `href="https://example.com/opds/sub/a.epub"`)
	assert.Contains(t, body, `src="https://example.com/opds/cover?file=%2Fsub%2Fa.epub"`)
	assert.Contains(t, body, `href="https://example.com/opds/sub?page=2"`)
}

func TestSearchHandlerEmptyQueryRedirects(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		want    string
	}{
		{"relative", "", "/"},
		{"base URL", "https://example.com/opds", "https://example.com/opds/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := service.OPDS{TrustedRoot: "testdata", EnableSearch: true, BaseURL: tt.baseURL}
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/search", nil)
			require.NoError(t, s.SearchHandler(w, req))
			assert.Equal(t, http.StatusFound, w.Result().StatusCode)
			assert.Equal(t, tt.want, w.Result().Header.Get("Location"))
		})
	}
}

func TestSearchHandlerEdgeCases(t *testing.T) {
	t.Run("folder covers are excluded when show-covers is enabled", func(t *testing.T) {
		root := t.TempDir()
		for _, name := range []string{"cover.jpg", "cover-story.txt"} {
			require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644))
		}
		s := service.OPDS{TrustedRoot: root, HideCalibreFiles: false, HideDotFiles: true, ShowCovers: true, EnableSearch: true, NoCache: true}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=cover", nil)
		require.NoError(t, s.SearchHandler(w, req))
		feed := decodeFeed(t, w.Body.String())
		require.Len(t, feed.Entry, 1)
		assert.Contains(t, feed.Entry[0].Title, "cover-story.txt")
	})

	t.Run("no-pagination returns all search results", func(t *testing.T) {
		root := t.TempDir()
		for _, name := range []string{"book-1.txt", "book-2.txt", "book-3.txt"} {
			require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644))
		}
		s := service.OPDS{TrustedRoot: root, HideCalibreFiles: true, HideDotFiles: true, EnableSearch: true, PageSize: 1, NoPagination: true, NoCache: true}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=book", nil)
		require.NoError(t, s.SearchHandler(w, req))
		feed := decodeFeed(t, w.Body.String())
		assert.Len(t, feed.Entry, 3)
	})

	t.Run("complete=true returns all search results", func(t *testing.T) {
		root := t.TempDir()
		for _, name := range []string{"book-1.txt", "book-2.txt", "book-3.txt"} {
			require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644))
		}
		s := service.OPDS{TrustedRoot: root, HideCalibreFiles: true, HideDotFiles: true, EnableSearch: true, PageSize: 1, NoCache: true}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=book&complete=true", nil)
		require.NoError(t, s.SearchHandler(w, req))
		feed := decodeFeed(t, w.Body.String())
		assert.Len(t, feed.Entry, 3)
	})

	t.Run("cancelled request stops the walk", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		s := service.OPDS{TrustedRoot: "testdata", EnableSearch: true}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/search?q=book", nil).WithContext(ctx)
		err := s.SearchHandler(w, req)
		require.ErrorIs(t, err, context.Canceled)
	})
}

func TestMissingFileDoesNotLogErrorAtInfo(t *testing.T) {
	var buf bytes.Buffer
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(oldLogger) })

	s := service.OPDS{TrustedRoot: t.TempDir(), NoCache: true}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/missing.epub", nil)
	require.NoError(t, s.Handler(w, req))
	assert.Equal(t, http.StatusNotFound, w.Result().StatusCode)
	assert.NotContains(t, buf.String(), `"level":"ERROR"`)
}
