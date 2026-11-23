package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v74/github"
)

type fakeFileLister struct {
	pages []int
	fail  bool
}

func (f *fakeFileLister) ListFiles(_ context.Context, owner, repo string, number int, opts *github.ListOptions) ([]*github.CommitFile, *github.Response, error) {
	f.pages = append(f.pages, opts.Page)
	if f.fail {
		return nil, nil, errors.New("unavailable")
	}
	if opts.Page == 0 {
		return []*github.CommitFile{{Filename: github.Ptr("one.go"), Patch: github.Ptr("+change")}}, &github.Response{NextPage: 2}, nil
	}
	return []*github.CommitFile{{Filename: github.Ptr("two.bin")}}, &github.Response{}, nil
}
func TestPrintPRFiles(t *testing.T) {
	lister := &fakeFileLister{}
	var out bytes.Buffer
	err := printPRFiles(context.Background(), lister, prJob{delivery: "d", owner: "o", repo: "r", number: 1}, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"filename":"one.go"`, `"patch":"+change"`, `"filename":"two.bin"`, `"patch":null`, `"missing_patches":1`, `"files":2`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %s in %s", want, out.String())
		}
	}
	if len(lister.pages) != 2 || lister.pages[1] != 2 {
		t.Fatalf("pages: %v", lister.pages)
	}
}
func TestPrintPRFilesError(t *testing.T) {
	var out bytes.Buffer
	if err := printPRFiles(context.Background(), &fakeFileLister{fail: true}, prJob{}, &out); err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(out.String(), `"type":"end"`) {
		t.Fatal("failed job marked complete")
	}
}
func TestQueueAndWebhook(t *testing.T) {
	w := &prWorker{jobs: make(chan prJob, 1), seen: make(map[string]time.Time)}
	payload := `{"action":"opened","number":42,"repository":{"full_name":"owner/repo"},"installation":{"id":123}}`
	send := func(delivery, signature string) int {
		req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(payload))
		req.Header.Set("X-GitHub-Event", "pull_request")
		req.Header.Set("X-GitHub-Delivery", delivery)
		req.Header.Set(githubSignatureHeader, signature)
		res := httptest.NewRecorder()
		handler(testWebhookSecret, w).ServeHTTP(res, req)
		return res.Code
	}
	if got := send("a", "wrong"); got != 403 {
		t.Fatal(got)
	}
	sig := signWebhook(testWebhookSecret, payload)
	if got := send("a", sig); got != 200 {
		t.Fatal(got)
	}
	if got := send("a", sig); got != 200 {
		t.Fatal(got)
	}
	if got := send("b", sig); got != 503 {
		t.Fatal(got)
	}
	if len(w.jobs) != 1 {
		t.Fatal("duplicate job")
	}
}
