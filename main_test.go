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
	assert.Equal(t, "listening in: wow.com:42", res)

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
	assert.Positive(t, srv.ReadHeaderTimeout)
	assert.Positive(t, srv.IdleTimeout)
	assert.Zero(t, srv.WriteTimeout, "large downloads must not be cut off by a write timeout")
}

func TestServeGracefulShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	started := make(chan struct{})
	release := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte("done"))
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, listener, handler) }()

	client := &http.Client{Timeout: 5 * time.Second}
	type response struct {
		body string
		err  error
	}
	respCh := make(chan response, 1)
	go func() {
		resp, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			respCh <- response{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		respCh <- response{body: string(body), err: err}
	}()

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

	close(release)

	resp := <-respCh
	require.NoError(t, resp.err)
	assert.Equal(t, "done", resp.body)

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not return after in-flight request finished")
	}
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
