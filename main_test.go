package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dubyte/dir2opds/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartValues(t *testing.T) {
	// pre-setup
	oldHost, oldPort := *host, *port
	defer func() {
		*host = oldHost
		*port = oldPort
	}()

	// setup
	*host = "wow.com"
	*port = "42"

	// act
	res := startValues()

	// assert
	assert.Equal(t, "listening on: wow.com:42", res)

}

func TestErrorHandler(t *testing.T) {
	// setup
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	oldLogger := slog.Default()
	slog.SetDefault(logger)
	defer slog.SetDefault(oldLogger)

	f := func(http.ResponseWriter, *http.Request) error {
		return errors.New("scary error")
	}
	h := errorHandler(f)
	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)

	// act
	h(res, req)

	// assert
	assert.Contains(t, buf.String(), `"level":"ERROR"`)
	assert.Contains(t, buf.String(), `"msg":"request error"`)
	assert.Contains(t, buf.String(), `"uri":"/"`)
	assert.Contains(t, buf.String(), `"error":"scary error"`)
}

func TestBuildMounts(t *testing.T) {
	base := t.TempDir()
	books := filepath.Join(base, "books")
	pdfs := filepath.Join(base, "pdfs")
	require.NoError(t, os.MkdirAll(books, 0o755))
	require.NoError(t, os.MkdirAll(pdfs, 0o755))

	canonical := func(path string) string {
		out, err := absoluteCanonicalPath(path)
		require.NoError(t, err)
		return out
	}

	t.Run("single unaliased dir keeps root behavior", func(t *testing.T) {
		mounts, err := buildMounts([]string{books})
		require.NoError(t, err)
		assert.Equal(t, []service.Mount{{Root: canonical(books)}}, mounts)
	})

	t.Run("single named dir creates a mount", func(t *testing.T) {
		mounts, err := buildMounts([]string{"library=" + books})
		require.NoError(t, err)
		assert.Equal(t, []service.Mount{{Name: "library", Root: canonical(books)}}, mounts)
	})

	t.Run("multiple dirs use basenames", func(t *testing.T) {
		mounts, err := buildMounts([]string{books, pdfs})
		require.NoError(t, err)
		assert.Equal(t, []service.Mount{
			{Name: "books", Root: canonical(books)},
			{Name: "pdfs", Root: canonical(pdfs)},
		}, mounts)
	})

	t.Run("explicit names override basenames", func(t *testing.T) {
		mounts, err := buildMounts([]string{"ebooks=" + books, "comics=" + pdfs})
		require.NoError(t, err)
		assert.Equal(t, []service.Mount{
			{Name: "ebooks", Root: canonical(books)},
			{Name: "comics", Root: canonical(pdfs)},
		}, mounts)
	})

	t.Run("mixed unnamed and named entries use basenames and explicit names", func(t *testing.T) {
		mounts, err := buildMounts([]string{books, "comics=" + pdfs})
		require.NoError(t, err)
		assert.Equal(t, []service.Mount{
			{Name: "books", Root: canonical(books)},
			{Name: "comics", Root: canonical(pdfs)},
		}, mounts)
	})

	t.Run("path containing equals is accepted unaliased", func(t *testing.T) {
		weird := filepath.Join(base, "a=b")
		require.NoError(t, os.MkdirAll(weird, 0o755))
		mounts, err := buildMounts([]string{weird})
		require.NoError(t, err)
		assert.Equal(t, []service.Mount{{Root: canonical(weird)}}, mounts)
	})

	t.Run("relative path containing equals can use leading dot slash", func(t *testing.T) {
		weird := filepath.Join(base, "relative=a=b")
		require.NoError(t, os.MkdirAll(weird, 0o755))
		t.Chdir(base)

		mounts, err := buildMounts([]string{"./relative=a=b"})
		require.NoError(t, err)
		assert.Equal(t, []service.Mount{{Root: canonical(weird)}}, mounts)
	})

	t.Run("derived invalid mount names suggest explicit syntax", func(t *testing.T) {
		reserved := filepath.Join(base, "reserved", "search")
		require.NoError(t, os.MkdirAll(reserved, 0o755))

		_, err := buildMounts([]string{books, reserved})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "reserved")
		assert.Contains(t, err.Error(), "use -dir name=path")
	})

	t.Run("empty dir value is rejected", func(t *testing.T) {
		_, err := buildMounts([]string{""})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "empty -dir value")
	})

	t.Run("duplicate default names are rejected", func(t *testing.T) {
		first := filepath.Join(base, "one", "books")
		second := filepath.Join(base, "two", "books")
		require.NoError(t, os.MkdirAll(first, 0o755))
		require.NoError(t, os.MkdirAll(second, 0o755))

		_, err := buildMounts([]string{first, second})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "duplicate mount name")
	})

	t.Run("reserved mount names are rejected", func(t *testing.T) {
		_, err := buildMounts([]string{"search=" + books})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "reserved")
	})

	t.Run("empty mount name is rejected", func(t *testing.T) {
		_, err := buildMounts([]string{"=" + books})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "name cannot be empty")
	})

	t.Run("missing path after mount name is rejected", func(t *testing.T) {
		_, err := buildMounts([]string{"books="})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing directory")
	})
}

func TestMountRootsOverlap(t *testing.T) {
	base := t.TempDir()
	books := filepath.Join(base, "books")
	nested := filepath.Join(books, "nested")
	other := filepath.Join(base, "other")
	require.NoError(t, os.MkdirAll(nested, 0o755))
	require.NoError(t, os.MkdirAll(other, 0o755))

	assert.True(t, mountRootsOverlap(books, books))
	assert.True(t, mountRootsOverlap(books, nested))
	assert.True(t, mountRootsOverlap(nested, books))
	assert.False(t, mountRootsOverlap(books, other))
	assert.False(t, mountRootsOverlap(filepath.Join(base, "book"), books))
}

func TestNewHTTPServer(t *testing.T) {
	handler := http.NewServeMux()
	srv := newHTTPServer(handler)

	assert.Equal(t, handler, srv.Handler)
	assert.Equal(t, readHeaderTimeout, srv.ReadHeaderTimeout)
	assert.Equal(t, idleTimeout, srv.IdleTimeout)
	assert.Zero(t, srv.ReadTimeout, "requests are GET/HEAD only; ReadHeaderTimeout is enough")
	assert.Zero(t, srv.WriteTimeout, "large downloads must not be cut off by a write timeout")
}

type clientResponse struct {
	body string
	err  error
}

func getAsync(client *http.Client, url string) <-chan clientResponse {
	respCh := make(chan clientResponse, 1)
	go func() {
		resp, err := client.Get(url)
		if err != nil {
			respCh <- clientResponse{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		respCh <- clientResponse{body: string(body), err: err}
	}()
	return respCh
}

func TestServeGracefulShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseHandler)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte("done"))
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, listener, handler) }()

	client := &http.Client{Timeout: 5 * time.Second}
	respCh := getAsync(client, "http://"+listener.Addr().String())

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach handler")
	}

	cancel()

	select {
	case err := <-done:
		t.Fatalf("serve returned before in-flight request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	releaseHandler()

	resp := <-respCh
	require.NoError(t, resp.err)
	assert.Equal(t, "done", resp.body)

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not return after in-flight request finished")
	}

	conn, err := net.DialTimeout("tcp", listener.Addr().String(), 100*time.Millisecond)
	if err == nil {
		_ = conn.Close()
	}
	assert.Error(t, err, "listener should be closed after shutdown")
}

func TestServeShutdownTimeout(t *testing.T) {
	origTimeout := shutdownTimeout
	shutdownTimeout = 50 * time.Millisecond
	t.Cleanup(func() { shutdownTimeout = origTimeout })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseHandler)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte("late"))
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, listener, handler) }()

	client := &http.Client{Timeout: 5 * time.Second}
	respCh := getAsync(client, "http://"+listener.Addr().String())

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach handler")
	}

	cancel()

	select {
	case err := <-done:
		require.NoError(t, err, "forced close after a signal is an expected shutdown, not a server error")
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not return after shutdown timeout")
	}

	select {
	case <-respCh:
	case <-time.After(2 * time.Second):
		t.Fatal("client request did not finish after forced close")
	}
}

func TestServeReturnsListenerError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, listener.Close())

	err = serve(context.Background(), listener, http.NewServeMux())
	require.Error(t, err)
	assert.False(t, errors.Is(err, http.ErrServerClosed))
}

func Test_absoluteCanonicalPath(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Errorf("not possible to get current dir")
	}
	type args struct {
		aPath string
	}
	tests := []struct {
		name    string
		args    args
		want    string
		wantErr bool
	}{
		{name: "dir relative path", args: args{aPath: "./opds"}, want: filepath.Join(wd, "opds"), wantErr: false},
		{name: "dir not exists", args: args{aPath: "books"}, want: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := absoluteCanonicalPath(tt.args.aPath)
			if (err != nil) != tt.wantErr {
				t.Errorf("absoluteCanonicalPath() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if got != tt.want {
				t.Errorf("absoluteCanonicalPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDefaultFlagValues(t *testing.T) {
	assert.True(t, *enableHTML, "HTML browser view should be enabled by default")
	assert.True(t, *enableCache, "ETag/early 304 caching should be enabled by default")
	assert.True(t, *searchEnable, "filename search should be enabled by default")
	assert.True(t, *extractMeta, "metadata extraction should be enabled by default")
	assert.True(t, *showCovers, "folder covers should be enabled by default")
	assert.True(t, *hideCalibreFiles, "Calibre files should be hidden by default")
	assert.True(t, *hideDotFiles, "dotfiles should be hidden by default")
	assert.False(t, *noCache)
	assert.False(t, *gzip, "gzip middleware is not safe to enable by default yet")
	assert.Equal(t, "name", *sortBy)
	assert.Equal(t, 50, *pageSize)
	assert.False(t, *noPagination)
	assert.Equal(t, "", *libraryTitle)
	assert.Equal(t, "", *baseURL)
	assert.Equal(t, "8080", *port)
	assert.Equal(t, "0.0.0.0", *host)
	assert.Equal(t, "json", *logFormat)
}

func TestLogLevel(t *testing.T) {
	assert.Equal(t, slog.LevelInfo, logLevel(false))
	assert.Equal(t, slog.LevelDebug, logLevel(true))
}

func TestParseMimeMap(t *testing.T) {
	m := parseMimeMap(".MOBI: application/x-mobi, .AZW3:application/x-azw3, bad")
	assert.Equal(t, map[string]string{
		".mobi": "application/x-mobi",
		".azw3": "application/x-azw3",
	}, m)
}

func TestBuildMountsMissingDirectoryHasHint(t *testing.T) {
	_, err := buildMounts([]string{filepath.Join(t.TempDir(), "missing")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
	assert.Contains(t, err.Error(), "-dir")
}

func TestErrorHandlerIgnoresContextCanceled(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	oldLogger := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(oldLogger) })

	h := errorHandler(func(http.ResponseWriter, *http.Request) error {
		return context.Canceled
	})
	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/search?q=book", nil)
	h(res, req)
	assert.Equal(t, http.StatusOK, res.Code)
	assert.NotContains(t, buf.String(), `"level":"ERROR"`)
	assert.Contains(t, buf.String(), `"level":"DEBUG"`)
}
