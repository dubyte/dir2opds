package service

import (
	"archive/zip"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVerifyPath(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)

	trustedRoot := filepath.Join(wd, "testdata")

	tests := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{"valid path", filepath.Join(trustedRoot, "mybook"), false},
		{"valid path with dots", filepath.Join(trustedRoot, "mybook", ".", "mybook.txt"), false},
		{"traversal attack", filepath.Join(trustedRoot, "..", "..", "etc", "passwd"), true},
		{"path outside root (prefix match)", filepath.Join(wd, "testdata_extra"), true},
		{"path is root", trustedRoot, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := verifyPath(tt.path, trustedRoot)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestInTrustedRoot(t *testing.T) {
	root := "/home/books"

	assert.True(t, inTrustedRoot("/home/books", root))
	assert.True(t, inTrustedRoot("/home/books/folder", root))
	assert.False(t, inTrustedRoot("/home/bookkeeping", root))
	assert.False(t, inTrustedRoot("/etc/passwd", root))
}

func TestFileShouldBeIgnored(t *testing.T) {
	assert.False(t, fileShouldBeIgnored("book.epub", true, true))
	assert.True(t, fileShouldBeIgnored(".hidden", true, true))
	assert.False(t, fileShouldBeIgnored(".hidden", true, false))
	assert.True(t, fileShouldBeIgnored("metadata.opf", true, true))
	assert.False(t, fileShouldBeIgnored("metadata.opf", false, true))
	assert.False(t, fileShouldBeIgnored(".", true, true))
	assert.False(t, fileShouldBeIgnored("..", true, true))
	assert.True(t, fileShouldBeIgnored("cover.jpg", true, true))
	assert.False(t, fileShouldBeIgnored("Undercover.epub", true, true))
	assert.False(t, fileShouldBeIgnored("Discover.pdf", true, true))
	assert.True(t, fileShouldBeIgnored("metadata.db", true, false))
	assert.True(t, fileShouldBeIgnored("metadata.db-journal", true, false))
	assert.True(t, fileShouldBeIgnored("metadata_db_prefs_backup.json", true, false))
	assert.True(t, fileShouldBeIgnored(".caltrash", true, false))
	assert.True(t, fileShouldBeIgnored(".calnotes", true, false))
	assert.False(t, fileShouldBeIgnored("Using metadata.db.pdf", true, false))
	assert.False(t, fileShouldBeIgnored("my.calnotes.epub", true, false))
}

func TestFolderCoverNames(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"cover.jpg", true},
		{"cover.jpeg", true},
		{"folder.png", true},
		{"Folder.WebP", true},
		{"COVER.PNG", true},
		{".jpg", false},
		{".cover.jpg", false},
		{"cover.jpg.bak", false},
		{"COVER.GIF", false},
		{"cover.epub", false},
		{"notcover.jpg", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isFolderCoverName(tt.name))
		})
	}

	requireRank := func(name string, want int) {
		t.Helper()
		rank, ok := folderCoverRank(name)
		require.True(t, ok, name)
		assert.Equal(t, want, rank, name)
	}
	requireRank("cover.jpg", 0)
	requireRank("folder.jpg", 4)
	requireRank("cover.webp", 3)
	requireRank("COVER.PNG", 2)
}

func TestGetRelForImageExtensions(t *testing.T) {
	for _, name := range []string{"a.jpg", "A.PNG", "b.jpeg", "c.gif", "d.webp", "D.WebP"} {
		assert.Equal(t, "http://opds-spec.org/image/thumbnail", getRel(name, pathTypeFile), name)
	}
	assert.Equal(t, "http://opds-spec.org/acquisition/open-access", getRel("book.epub", pathTypeFile))
}

func TestSortEntries(t *testing.T) {
	now := time.Now()
	entries := []CatalogEntry{
		{Name: "B", Size: 100, ModTime: now.Add(-time.Hour)},
		{Name: "A", Size: 200, ModTime: now},
		{Name: "C", Size: 50, ModTime: now.Add(-2 * time.Hour)},
	}

	s := OPDS{SortBy: "name"}
	s.sortEntries(entries)
	assert.Equal(t, "A", entries[0].Name)

	s.SortBy = "size"
	s.sortEntries(entries)
	assert.Equal(t, "A", entries[0].Name) // Size 200

	s.SortBy = "date"
	s.sortEntries(entries)
	assert.Equal(t, "A", entries[0].Name) // Most recent
}

// writeEpubWithOPF builds a minimal EPUB around the given package document,
// which is all extractEpubMetadata reads.
func writeEpubWithOPF(t *testing.T, opf string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "book.epub")
	writeEpubWithOPFAt(t, path, opf)
	return path
}

func writeEpubWithOPFAt(t *testing.T, path string, opf string) {
	t.Helper()
	out, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(out)
	w, err := zw.Create("OEBPS/content.opf")
	require.NoError(t, err)
	_, err = w.Write([]byte(opf))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, out.Close())
}

func TestNaturalSort(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want int
	}{
		{"numbers sort numerically", "Vol 2", "Vol 10", -1},
		{"numbers sort numerically reverse", "Vol 10", "Vol 2", 1},
		{"case insensitive order", "apple", "Banana", -1},
		{"case insensitive order reverse", "Banana", "apple", 1},
		{"uppercase tie breaks before lowercase", "Alpha", "alpha", -1},
		{"leading zero breaks final tie", "file02", "file2", -1},
		{"leading zero tie break is last", "file02b", "file2a", 1},
		{"leading zero breaks tie after equal suffix", "file02a", "file2a", -1},
		{"natural compares remaining chars", "file2a", "file2b", -1},
		{"shorter prefix first", "chapter", "chapter 1", -1},
		{"unicode lowercasing", "Äpfel", "ärger", -1},
		{"digit vs punctuation", "file1", "file-1", 1},
		{"digit vs dot", "a1", "a.", 1},
		{"digits outside both sides fall back to chars", "a100", "b1", -1},
		{"equal strings compare equal", "same", "same", 0},
		{"empty strings compare equal", "", "", 0},
		{"empty string sorts first", "", "a", -1},
		{"very long digit runs do not overflow", "9007199254740993", "9007199254740992", 1},
		{"invalid utf8 is handled", string([]byte{0xff}), "a", 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, compareNatural(tt.a, tt.b))
			assert.Equal(t, tt.want < 0, naturalLess(tt.a, tt.b))
		})
	}
}

func TestSortEntriesByNameNatural(t *testing.T) {
	entries := []CatalogEntry{
		{Name: "Vol 10"},
		{Name: "apple"},
		{Name: "Vol 2"},
		{Name: "Banana"},
	}
	s := OPDS{}
	s.sortEntries(entries)
	got := make([]string, len(entries))
	for i, entry := range entries {
		got[i] = entry.Name
	}
	assert.Equal(t, []string{"apple", "Banana", "Vol 2", "Vol 10"}, got)
}

func TestExtractMetadata(t *testing.T) {
	t.Run("Extract EPUB", func(t *testing.T) {
		path := filepath.Join("testdata", "mybook", "mybook.epub")
		title, author, coverPath, description, series, seriesIndex, subjects := extractEpubMetadata(path)
		t.Logf("EPUB Title: %q, Author: %q, CoverPath: %q, Description: %q, Series: %q, SeriesIndex: %q, Subjects: %v", title, author, coverPath, description, series, seriesIndex, subjects)
		assert.Equal(t, "Unknown Title", title)
		assert.Equal(t, "Unknown Author", author)
	})

	t.Run("Extract EPUB with several titles and authors", func(t *testing.T) {
		path := writeEpubWithOPF(t, `<package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Good Omens</dc:title><dc:title>The Nice and Accurate Prophecies of Agnes Nutter</dc:title>
<dc:creator>Terry Pratchett</dc:creator><dc:creator>Neil Gaiman</dc:creator>
</metadata></package>`)

		title, author, _, _, _, _, _ := extractEpubMetadata(path)
		assert.Equal(t, "Good Omens", title)
		assert.Equal(t, "Terry Pratchett, Neil Gaiman", author)
	})

	t.Run("Extract EPUB with pretty-printed metadata", func(t *testing.T) {
		// Pretty-printed OPFs put the value on its own line; the surrounding
		// whitespace must not reach the author line, subjects, or description,
		// and a blank first title or blank subject must be skipped.
		path := writeEpubWithOPF(t, `<package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title></dc:title>
<dc:title>
  Good Omens
</dc:title>
<dc:creator>
  Terry Pratchett
</dc:creator>
<dc:creator>
  Neil Gaiman
</dc:creator>
<dc:description>
  First paragraph.

  Second paragraph.
</dc:description>
<dc:subject>   </dc:subject>
<dc:subject>
  Fantasy
</dc:subject>
<dc:subject>
  Humour   Fiction
</dc:subject>
</metadata></package>`)

		title, author, _, description, _, _, subjects := extractEpubMetadata(path)
		assert.Equal(t, "Good Omens", title)
		assert.Equal(t, "Terry Pratchett, Neil Gaiman", author)
		assert.Equal(t, "First paragraph.\n\n  Second paragraph.", description)
		assert.Equal(t, []string{"Fantasy", "Humour Fiction"}, subjects)
	})

	t.Run("Extract EPUB drops whitespace-only description and subjects", func(t *testing.T) {
		path := writeEpubWithOPF(t, `<package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Minimal</dc:title>
<dc:description>
   
</dc:description>
<dc:subject></dc:subject>
<dc:subject>   </dc:subject>
</metadata></package>`)

		_, _, _, description, _, _, subjects := extractEpubMetadata(path)
		assert.Empty(t, description)
		assert.Nil(t, subjects)
	})

	t.Run("Extract EPUB keeps only the authors among roled creators", func(t *testing.T) {
		path := writeEpubWithOPF(t, `<package xmlns="http://www.idpf.org/2007/opf" xmlns:opf="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Anthology</dc:title>
<dc:creator opf:role="edt">An Editor</dc:creator>
<dc:creator opf:role="aut">Real Author</dc:creator>
<dc:creator opf:role="trl">A Translator</dc:creator>
</metadata></package>`)

		_, author, _, _, _, _, _ := extractEpubMetadata(path)
		assert.Equal(t, "Real Author", author)
	})

	t.Run("Extract EPUB normalizes opf:role case and whitespace", func(t *testing.T) {
		path := writeEpubWithOPF(t, `<package xmlns="http://www.idpf.org/2007/opf" xmlns:opf="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Anthology</dc:title>
<dc:creator opf:role=" AUT ">First Author</dc:creator>
<dc:creator opf:role=" ">Second Author</dc:creator>
<dc:creator opf:role="EDT">An Editor</dc:creator>
</metadata></package>`)

		_, author, _, _, _, _, _ := extractEpubMetadata(path)
		assert.Equal(t, "First Author, Second Author", author)
	})

	t.Run("Extract EPUB with mixed unroled and non-author creators", func(t *testing.T) {
		path := writeEpubWithOPF(t, `<package xmlns="http://www.idpf.org/2007/opf" xmlns:opf="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Novel</dc:title>
<dc:creator>Real Author</dc:creator>
<dc:creator opf:role="trl">A Translator</dc:creator>
</metadata></package>`)

		_, author, _, _, _, _, _ := extractEpubMetadata(path)
		assert.Equal(t, "Real Author", author)
	})

	t.Run("Extract EPUB skips blank creators before role fallback", func(t *testing.T) {
		path := writeEpubWithOPF(t, `<package xmlns="http://www.idpf.org/2007/opf" xmlns:opf="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Anthology</dc:title>
<dc:creator>   </dc:creator>
<dc:creator opf:role="aut">   </dc:creator>
<dc:creator opf:role="edt">An Editor</dc:creator>
<dc:creator opf:role="trl">A Translator</dc:creator>
</metadata></package>`)

		_, author, _, _, _, _, _ := extractEpubMetadata(path)
		assert.Equal(t, "An Editor, A Translator", author)
	})

	t.Run("Extract EPUB with no author role keeps every creator", func(t *testing.T) {
		// Better a slightly wrong author line than none at all.
		path := writeEpubWithOPF(t, `<package xmlns="http://www.idpf.org/2007/opf" xmlns:opf="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Anthology</dc:title>
<dc:creator opf:role="edt">An Editor</dc:creator>
<dc:creator opf:role="trl">A Translator</dc:creator>
</metadata></package>`)

		_, author, _, _, _, _, _ := extractEpubMetadata(path)
		assert.Equal(t, "An Editor, A Translator", author)
	})

	t.Run("Extract FB2", func(t *testing.T) {
		path := filepath.Join("testdata", "mybook", "mybook.fb2")
		title, author, coverPath, description, series, seriesIndex, subjects := extractFb2Metadata(path)
		t.Logf("FB2 Title: %q, Author: %q, CoverPath: %q, Description: %q, Series: %q, SeriesIndex: %q, Subjects: %v", title, author, coverPath, description, series, seriesIndex, subjects)
		assert.Equal(t, "Unknown Title", title)
		// Multiple <author> elements are all captured, in document order;
		// nickname-only authors (e.g. pseudonyms) are kept too.
		assert.Equal(t, "Unknown Author, Jane Q Doe, Penn", author)
		// <annotation> text lives in <p> elements; both paragraphs are joined
		// and inline markup such as <emphasis> contributes its text.
		assert.Equal(t, "First paragraph of the annotation. Second paragraph of the annotation with markup inside.", description)
		assert.Equal(t, []string{"unrecognised"}, subjects)
	})

	t.Run("Extract FB2 with non-UTF-8 encoding", func(t *testing.T) {
		path := filepath.Join("testdata", "mybook", "mybook-win1251.fb2")
		title, author, coverPath, description, series, seriesIndex, subjects := extractFb2Metadata(path)
		t.Logf("FB2 Title: %q, Author: %q, CoverPath: %q, Description: %q, Series: %q, SeriesIndex: %q, Subjects: %v", title, author, coverPath, description, series, seriesIndex, subjects)
		assert.Equal(t, "Война и мир", title)
		assert.Equal(t, "Лев Николаевич Толстой", author)
		assert.Empty(t, description)
	})

	t.Run("Extract FB2 from malformed file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "broken.fb2")
		require.NoError(t, os.WriteFile(path, []byte("<FictionBook><description><title-info><book-title>Broken"), 0o644))
		title, author, coverPath, description, series, seriesIndex, subjects := extractFb2Metadata(path)
		t.Logf("FB2 Title: %q, Author: %q, CoverPath: %q, Description: %q, Series: %q, SeriesIndex: %q, Subjects: %v", title, author, coverPath, description, series, seriesIndex, subjects)
		assert.Empty(t, title)
		assert.Empty(t, author)
		assert.Empty(t, coverPath)
		assert.Empty(t, description)
		assert.Empty(t, series)
		assert.Empty(t, seriesIndex)
		assert.Nil(t, subjects)
	})

	t.Run("Extract PDF", func(t *testing.T) {
		path := filepath.Join("testdata", "mybook", "mybook.pdf")
		title, author, description, subjects := extractPdfMetadata(path)
		t.Logf("PDF Title: %q, Author: %q, Description: %q, Subjects: %v", title, author, description, subjects)
	})

	t.Run("Extract PDF with AES-128 encryption", func(t *testing.T) {
		dir := t.TempDir()
		pdfData, err := base64.StdEncoding.DecodeString(aes128PDF)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "secured.pdf"), pdfData, 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "other.txt"), []byte("text"), 0o644))

		s := OPDS{TrustedRoot: dir, ExtractMetadata: true}
		catalog, err := s.Scan(dir, "/", 1)
		require.NoError(t, err)
		require.Len(t, catalog.Entries, 2)
		for _, entry := range catalog.Entries {
			if entry.Name == "secured.pdf" {
				assert.Empty(t, entry.Title)
			}
		}

		var title, author, description string
		var subjects []string
		assert.NotPanics(t, func() {
			title, author, description, subjects = extractPdfMetadata(filepath.Join(dir, "secured.pdf"))
		})
		assert.Empty(t, title)
		assert.Empty(t, author)
		assert.Empty(t, description)
		assert.Nil(t, subjects)
	})

	t.Run("Extract PDF closes the file", func(t *testing.T) {
		fdDir := "/proc/self/fd"
		if _, err := os.Stat(fdDir); err != nil {
			t.Skip("needs /proc/self/fd")
		}
		countFDs := func() int {
			fds, err := os.ReadDir(fdDir)
			require.NoError(t, err)
			return len(fds)
		}

		path := filepath.Join("testdata", "mybook", "mybook.pdf")
		before := countFDs()
		for range 50 {
			extractPdfMetadata(path)
		}
		// Allow a little slack for descriptors opened by the runtime.
		assert.Less(t, countFDs()-before, 10)
	})
}

// aes128PDF is a one-page PDF with a Title and an Author, encrypted with
// AES-128, an empty user password and an owner password, like a
// permission-restricted PDF. Made with pypdf:
// PdfWriter.encrypt("", "owner", algorithm="AES-128").
const aes128PDF = "" +
	"JVBERi0xLjMKJeLjz9MKMSAwIG9iago8PAovUHJvZHVjZXIgPDU0NmUyNTE0MDJlNjI4ZTg5NGRl" +
	"ZmUxNWQ2MjFjNDY5MTExYzNjNDNjNWRhYWZjNWMyOTg3MzViMGM2YjFjNzQ+Ci9UaXRsZSA8YzU3" +
	"OWE3NzkzNzgyYzEyYTE2Njk5Mzk4OTU5MjJhOGIxODBiZGVlNTBlOWUyZTM0MzQwNjRlMTI0YTIx" +
	"Nzc4MT4KL0F1dGhvciA8ODBmZDc4ZmI5ZTMyZWY2MGM0Y2YwMGU3Y2JlMDIxZGYzMmQ5MzgyZjRl" +
	"ZDRkYmNhOTJmODNjYzg3ZDE4OWE0Zj4KPj4KZW5kb2JqCjIgMCBvYmoKPDwKL1R5cGUgL1BhZ2Vz" +
	"Ci9Db3VudCAxCi9LaWRzIFsgNCAwIFIgXQo+PgplbmRvYmoKMyAwIG9iago8PAovVHlwZSAvQ2F0" +
	"YWxvZwovUGFnZXMgMiAwIFIKPj4KZW5kb2JqCjQgMCBvYmoKPDwKL1R5cGUgL1BhZ2UKL1Jlc291" +
	"cmNlcyA8PAo+PgovTWVkaWFCb3ggWyAwLjAgMC4wIDIwMCAyMDAgXQovUGFyZW50IDIgMCBSCj4+" +
	"CmVuZG9iago1IDAgb2JqCjw8Ci9WIDQKL1IgNAovTGVuZ3RoIDEyOAovUCA0Mjk0OTY3MjkyCi9G" +
	"aWx0ZXIgL1N0YW5kYXJkCi9PIDw1NjZmYTg3M2VlMzNjNzk3Y2QzYjkwNGZkYWRmODE0YWZhMzRk" +
	"ZjlhMzhmNmVkNDFiOTg0ZTJjNmRhMmFhNmY1PgovVSA8ZGMxNDQ1MmJiZTE1NzgwZGYyOGQ3MTAw" +
	"MmY2NjUxODgyOGJmNGU1ZTRlNzU4YTQxNjQwMDRlNTZmZmZhMDEwOD4KL0NGIDw8Ci9TdGRDRiA8" +
	"PAovQXV0aEV2ZW50IC9Eb2NPcGVuCi9DRk0gL0FFU1YyCi9MZW5ndGggMTYKPj4KPj4KL1N0bUYg" +
	"L1N0ZENGCi9TdHJGIC9TdGRDRgo+PgplbmRvYmoKeHJlZgowIDYKMDAwMDAwMDAwMCA2NTUzNSBm" +
	"IAowMDAwMDAwMDE1IDAwMDAwIG4gCjAwMDAwMDAyNjIgMDAwMDAgbiAKMDAwMDAwMDMyMSAwMDAw" +
	"MCBuIAowMDAwMDAwMzcwIDAwMDAwIG4gCjAwMDAwMDA0NjQgMDAwMDAgbiAKdHJhaWxlcgo8PAov" +
	"U2l6ZSA2Ci9Sb290IDMgMCBSCi9JbmZvIDEgMCBSCi9JRCBbIDw5Y2UyZDIyNDgzNDQ0MTczMzY0" +
	"Y2M5M2MwMzNiNjcxZT4gPDljZTJkMjI0ODM0NDQxNzMzNjRjYzkzYzAzM2I2NzFlPiBdCi9FbmNy" +
	"eXB0IDUgMCBSCj4+CnN0YXJ0eHJlZgo3NzEKJSVFT0YK"

func TestParsePage(t *testing.T) {
	assert.Equal(t, 1, parsePage(""))
	assert.Equal(t, 1, parsePage("invalid"))
	assert.Equal(t, 1, parsePage("0"))
	assert.Equal(t, 1, parsePage("-1"))
	assert.Equal(t, 1, parsePage("1"))
	assert.Equal(t, 5, parsePage("5"))
	assert.Equal(t, 100, parsePage("100"))
}

func TestPageSize(t *testing.T) {
	s := OPDS{}
	assert.Equal(t, defaultPageSize, s.pageSize())

	s.PageSize = 10
	assert.Equal(t, 10, s.pageSize())

	s.PageSize = 500
	assert.Equal(t, maxPageSize, s.pageSize())

	s.PageSize = 0
	assert.Equal(t, defaultPageSize, s.pageSize())
}

func TestFb2Text(t *testing.T) {
	tests := []struct {
		name     string
		fragment string
		want     string
	}{
		{"plain text", "First paragraph.", "First paragraph."},
		{"mid-word markup keeps adjacency", "anti<emphasis>hero</emphasis> story", "antihero story"},
		{"markup between words", "one <a>link</a> two", "one link two"},
		{"whitespace collapsed", "  spaced\n\t out  ", "spaced out"},
		{"empty fragment", "", ""},
		{"whitespace only", "   ", ""},
		{"entity unescaping", "AT&amp;T &lt;tag&gt;", "AT&T <tag>"},
		{"malformed fragment is dropped", "<b>unclosed", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, fb2Text(tt.fragment))
		})
	}
}

func TestFb2Name(t *testing.T) {
	assert.Equal(t, "Lev Nikolayevich Tolstoy", fb2Name(fb2Author{FirstName: "Lev", MiddleName: "Nikolayevich", LastName: "Tolstoy"}))
	assert.Equal(t, "Lev Tolstoy", fb2Name(fb2Author{FirstName: "Lev", LastName: "Tolstoy", Nickname: "LNT"}), "name parts take precedence over nickname")
	assert.Equal(t, "Penn", fb2Name(fb2Author{Nickname: "Penn"}), "nickname-only author")
	assert.Equal(t, "Penn", fb2Name(fb2Author{Nickname: "  Penn  "}), "nickname is trimmed")
	assert.Equal(t, "", fb2Name(fb2Author{Nickname: "   "}), "whitespace-only nickname")
	assert.Equal(t, "", fb2Name(fb2Author{}), "empty author")
}

func TestPagination(t *testing.T) {
	s := OPDS{TrustedRoot: "testdata", HideCalibreFiles: true, HideDotFiles: true}

	t.Run("First page", func(t *testing.T) {
		catalog, err := s.Scan("testdata/mybook", "/mybook", 1)
		require.NoError(t, err)
		assert.Equal(t, 1, catalog.Page)
		assert.Equal(t, defaultPageSize, catalog.PageSize)
		assert.Equal(t, 7, catalog.Total)
	})

	t.Run("Page with small page size", func(t *testing.T) {
		s.PageSize = 2
		catalog, err := s.Scan("testdata/mybook", "/mybook", 1)
		require.NoError(t, err)
		assert.Equal(t, 1, catalog.Page)
		assert.Equal(t, 2, catalog.PageSize)
		assert.Equal(t, 7, catalog.Total)
		assert.Len(t, catalog.Entries, 2)
	})

	t.Run("Second page", func(t *testing.T) {
		s.PageSize = 2
		catalog, err := s.Scan("testdata/mybook", "/mybook", 2)
		require.NoError(t, err)
		assert.Equal(t, 2, catalog.Page)
		assert.Equal(t, 7, catalog.Total)
		assert.Len(t, catalog.Entries, 2)
	})

	t.Run("Last page with partial entries", func(t *testing.T) {
		s.PageSize = 2
		catalog, err := s.Scan("testdata/mybook", "/mybook", 3)
		require.NoError(t, err)
		assert.Equal(t, 3, catalog.Page)
		assert.Equal(t, 7, catalog.Total)
		assert.Len(t, catalog.Entries, 2)
	})

	t.Run("Page beyond total", func(t *testing.T) {
		s.PageSize = 2
		catalog, err := s.Scan("testdata/mybook", "/mybook", 100)
		require.NoError(t, err)
		assert.Equal(t, 100, catalog.Page)
		assert.Empty(t, catalog.Entries)
	})
}

func TestScanExtractsMetadataOnlyForRequestedPage(t *testing.T) {
	root := t.TempDir()
	for _, book := range []struct{ name, title string }{
		{"01.epub", "First"},
		{"02.epub", "Second"},
		{"03.epub", "Third"},
	} {
		writeEpubWithOPFAt(t, filepath.Join(root, book.name), `<package><metadata><dc:title>`+book.title+`</dc:title></metadata></package>`)
	}
	require.NoError(t, os.Mkdir(filepath.Join(root, "04.epub"), 0o755))

	var extracted []string
	origExtract := extractMetadataFunc
	extractMetadataFunc = func(path string) (string, string, string, string, string, string, []string) {
		extracted = append(extracted, filepath.Base(path))
		return origExtract(path)
	}
	t.Cleanup(func() { extractMetadataFunc = origExtract })

	s := OPDS{TrustedRoot: root, ExtractMetadata: true, PageSize: 2}

	t.Run("first page extracts only its entries", func(t *testing.T) {
		extracted = nil
		catalog, err := s.Scan(root, "/", 1)
		require.NoError(t, err)
		require.Len(t, catalog.Entries, 2)
		assert.Equal(t, []string{"01.epub", "02.epub"}, extracted)
		assert.Equal(t, "First", catalog.Entries[0].Title)
		assert.Equal(t, "Second", catalog.Entries[1].Title)
	})

	t.Run("second page extracts only its file entry", func(t *testing.T) {
		extracted = nil
		catalog, err := s.Scan(root, "/", 2)
		require.NoError(t, err)
		require.Len(t, catalog.Entries, 2)
		assert.Equal(t, []string{"03.epub"}, extracted, "directories must not be passed to metadata extraction")
		assert.Equal(t, "Third", catalog.Entries[0].Title)
	})

	t.Run("page beyond total extracts nothing", func(t *testing.T) {
		extracted = nil
		catalog, err := s.Scan(root, "/", 100)
		require.NoError(t, err)
		assert.Empty(t, catalog.Entries)
		assert.Empty(t, extracted)
	})

	t.Run("unpaginated feed extracts every file", func(t *testing.T) {
		extracted = nil
		s := s
		s.NoPagination = true
		catalog, err := s.Scan(root, "/", 1)
		require.NoError(t, err)
		require.Len(t, catalog.Entries, 4)
		assert.Equal(t, []string{"01.epub", "02.epub", "03.epub"}, extracted)
	})

	t.Run("metadata is extracted from the sorted page", func(t *testing.T) {
		extracted = nil
		dateRoot := t.TempDir()
		writeEpubWithOPFAt(t, filepath.Join(dateRoot, "old.epub"), `<package><metadata><dc:title>Old</dc:title></metadata></package>`)
		writeEpubWithOPFAt(t, filepath.Join(dateRoot, "new.epub"), `<package><metadata><dc:title>New</dc:title></metadata></package>`)
		oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		newTime := oldTime.Add(24 * time.Hour)
		require.NoError(t, os.Chtimes(filepath.Join(dateRoot, "old.epub"), oldTime, oldTime))
		require.NoError(t, os.Chtimes(filepath.Join(dateRoot, "new.epub"), newTime, newTime))

		ss := OPDS{TrustedRoot: dateRoot, ExtractMetadata: true, PageSize: 1, SortBy: "date"}
		catalog, err := ss.Scan(dateRoot, "/", 1)
		require.NoError(t, err)
		require.Len(t, catalog.Entries, 1)
		assert.Equal(t, []string{"new.epub"}, extracted)
		assert.Equal(t, "New", catalog.Entries[0].Title)
	})
}

func TestBuildPageURL(t *testing.T) {
	tests := []struct {
		name     string
		basePath string
		query    map[string]string
		page     int
		want     string
	}{
		{
			name:     "simple path",
			basePath: "/",
			query:    map[string]string{},
			page:     1,
			want:     "/?page=1",
		},
		{
			name:     "path with existing query",
			basePath: "/mybook",
			query:    map[string]string{"q": "test"},
			page:     2,
			want:     "/mybook?page=2&q=test",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values := make(url.Values)
			for k, v := range tt.query {
				values.Set(k, v)
			}
			result := buildPageURL(tt.basePath, values, tt.page)
			assert.Equal(t, tt.want, result)
		})
	}
}

func TestEtag(t *testing.T) {
	t1 := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)

	etag1 := etag("/path?page=1#xml", t1)
	etag2 := etag("/path?page=1#xml", t1)
	assert.Equal(t, etag1, etag2, "same inputs should produce same etag")

	etag3 := etag("/path?page=1#xml", t2)
	assert.NotEqual(t, etag1, etag3, "different time should produce different etag")

	etag4 := etag("/path?page=2#xml", t1)
	assert.NotEqual(t, etag1, etag4, "different query should produce different etag")

	etag5 := etag("/other?page=1#xml", t1)
	assert.NotEqual(t, etag1, etag5, "different path should produce different etag")

	etag6 := etag("/path?page=1#html", t1)
	assert.NotEqual(t, etag1, etag6, "html vs xml should produce different etag")

	assert.True(t, strings.HasPrefix(etag1, `W/"`), "etag should have weak prefix")
	assert.True(t, strings.HasSuffix(etag1, `"`), "etag should be quoted")
}

func TestCatalogModTime(t *testing.T) {
	s := OPDS{TrustedRoot: "testdata", HideCalibreFiles: true, HideDotFiles: true}

	catalog, err := s.Scan("testdata/mybook", "/mybook", 1)
	require.NoError(t, err)
	assert.False(t, catalog.ModTime.IsZero(), "ModTime should be set")
}

func TestHTTPModTimeClampsFuture(t *testing.T) {
	origWall := wallClock
	defer func() { wallClock = origWall }()

	fixedNow := time.Date(2026, 6, 15, 12, 0, 5, 500_000_000, time.UTC)
	wallClock = func() time.Time { return fixedNow }

	assert.True(t, httpModTime(time.Time{}).IsZero(), "zero time stays zero")

	past := time.Date(2026, 6, 15, 10, 0, 3, 750_000_000, time.UTC)
	assert.Equal(t, time.Date(2026, 6, 15, 10, 0, 3, 0, time.UTC), httpModTime(past), "sub-second precision dropped")

	future := fixedNow.Add(10 * time.Minute)
	assert.Equal(t, time.Date(2026, 6, 15, 12, 0, 5, 0, time.UTC), httpModTime(future), "future time clamped to truncated wallClock")
}

func TestFeedUpdatedFallsBackToTimeNow(t *testing.T) {
	origNow := TimeNow
	defer func() { TimeNow = origNow }()

	fixedStart := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("EST", -5*3600))
	TimeNow = func() time.Time { return fixedStart }

	assert.Equal(t, fixedStart.UTC(), feedUpdated(&Catalog{}), "zero ModTime falls back to TimeNow().UTC()")

	catTime := time.Date(2025, 12, 31, 23, 59, 59, 0, time.FixedZone("EST", -5*3600))
	assert.Equal(t, catTime.UTC(), feedUpdated(&Catalog{ModTime: catTime}), "non-zero ModTime returned in UTC without process-start floor")
}

func TestFeedUpdatedClampsFutureModTime(t *testing.T) {
	origClock := wallClock
	defer func() { wallClock = origClock }()

	fixedNow := time.Date(2026, 6, 15, 12, 0, 5, 0, time.UTC)
	wallClock = func() time.Time { return fixedNow }

	assert.Equal(t, fixedNow, feedUpdated(&Catalog{ModTime: fixedNow.Add(time.Hour)}), "future ModTime clamped to wallClock")
}

func TestExtractEpubCover(t *testing.T) {
	t.Run("Valid EPUB", func(t *testing.T) {
		path := filepath.Join("testdata", "mybook", "mybook.epub")
		data, contentType, err := extractEpubCover(path)
		require.NoError(t, err)
		t.Logf("Cover content-type: %s, size: %d bytes", contentType, len(data))
	})

	t.Run("Non-existent file", func(t *testing.T) {
		_, _, err := extractEpubCover(filepath.Join("testdata", "nonexistent.epub"))
		assert.Error(t, err)
	})
}

func TestFindEpubCover(t *testing.T) {
	t.Run("EPUB with cover", func(t *testing.T) {
		path := filepath.Join("testdata", "mybook", "mybook.epub")
		r, err := zip.OpenReader(path)
		require.NoError(t, err)
		defer r.Close()

		var opfPath string
		for _, f := range r.File {
			if strings.HasSuffix(f.Name, ".opf") {
				opfPath = f.Name
				break
			}
		}
		require.NotEmpty(t, opfPath, "should find OPF file")

		coverPath := findEpubCover(r, nil, opfPath)
		t.Logf("Found cover path: %q", coverPath)
	})
}

func TestIsBrowser(t *testing.T) {
	tests := []struct {
		name   string
		accept string
		want   bool
	}{
		{"standard browser", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", true},
		{"html client", "text/html", true},
		{"xhtml client", "application/xhtml+xml", true},
		{"opds reader wildcard", "*/*", false},
		{"empty accept", "", false},
		{"html rejected", "text/html;q=0, */*", false},
		{"explicit atom preference", "application/atom+xml, text/html;q=0.1", false},
		{"html preferred over atom", "text/html;q=0.9, application/atom+xml;q=0.1", true},
		{"explicit atom wins tie", "application/atom+xml, text/html", false},
		{"parameterized OPDS atom", "application/atom+xml;profile=opds-catalog, text/html", false},
		{"invalid q skipped", "text/html;q=bogus", false},
		{"out of range q skipped", "text/html;q=2", false},
		{"nan q skipped", "text/html;q=NaN", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.accept != "" {
				req.Header.Set("Accept", tt.accept)
			}
			assert.Equal(t, tt.want, isBrowser(req))
		})
	}

	t.Run("multiple Accept headers", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Add("Accept", "application/json")
		req.Header.Add("Accept", "text/html")
		assert.True(t, isBrowser(req))
	})
}

func TestPathTypeRespectsFilters(t *testing.T) {
	cases := []struct {
		name  string
		file  string
		flags OPDS
		want  int
	}{
		{"cover image ignored", "cover.jpg", OPDS{HideCalibreFiles: true, HideDotFiles: true, ShowCovers: true}, pathTypeDirOfDirs},
		{"folder cover ignored", "Folder.PNG", OPDS{HideCalibreFiles: true, HideDotFiles: true, ShowCovers: true}, pathTypeDirOfDirs},
		{"folder cover counted when disabled", "folder.png", OPDS{HideCalibreFiles: true, HideDotFiles: true, ShowCovers: false}, pathTypeDirOfFiles},
		{"calibre sidecar ignored", "metadata.opf", OPDS{HideCalibreFiles: true, HideDotFiles: true, ShowCovers: true}, pathTypeDirOfDirs},
		{"calibre sidecar counted when disabled", "metadata.opf", OPDS{HideCalibreFiles: false, HideDotFiles: true, ShowCovers: true}, pathTypeDirOfFiles},
		{"dotfile ignored", ".hidden", OPDS{HideCalibreFiles: true, HideDotFiles: true, ShowCovers: true}, pathTypeDirOfDirs},
		{"dotfile counted when disabled", ".hidden", OPDS{HideCalibreFiles: true, HideDotFiles: false, ShowCovers: true}, pathTypeDirOfFiles},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(root, "sub"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(root, tt.file), []byte("x"), 0o644))
			assert.Equal(t, tt.want, tt.flags.pathType(root))
		})
	}
}

func TestGetTypeHandlesMimeMapCase(t *testing.T) {
	s := OPDS{MimeMap: map[string]string{".foo": "application/x-foo"}}
	assert.Equal(t, "application/x-foo", s.getType("book.FOO", pathTypeFile))
	assert.Equal(t, "application/vnd.amazon.ebook", s.getType("book.AZW3", pathTypeFile))
	assert.Equal(t, "text/plain; charset=utf-8", s.getType("book.TXT", pathTypeFile))
}
