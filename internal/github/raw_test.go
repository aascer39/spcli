package github

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchRawFile(t *testing.T) {
	ref, err := ParseRepoRef("ScoopInstaller/Extras")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ScoopInstaller/Extras/HEAD/bucket/demo.json":
			_, _ = w.Write([]byte(`{"version":"1.0"}`))
		case "/ScoopInstaller/Extras/main/bucket/demo.json":
			_, _ = w.Write([]byte(`{"version":"2.0"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	data, err := fetchRawFile(srv.URL, "", ref, "", "bucket/demo.json")
	if err != nil || string(data) != `{"version":"1.0"}` {
		t.Fatalf("default branch fetch: data=%q err=%v", data, err)
	}
	data, err = fetchRawFile(srv.URL, "", ref, "main", "bucket/demo.json")
	if err != nil || string(data) != `{"version":"2.0"}` {
		t.Fatalf("explicit branch fetch: data=%q err=%v", data, err)
	}
	if _, err := fetchRawFile(srv.URL, "", ref, "HEAD", "bucket/missing.json"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
