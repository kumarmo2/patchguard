package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v74/github"
)

const (
	jobQueueSize  = 10
	maxPatchBytes = 10 << 20
	maxPageBytes  = 16 << 20
)

type prJob struct {
	delivery, owner, repo string
	number                int
	installation          int64
}

type fileLister interface {
	ListFiles(context.Context, string, string, int, *github.ListOptions) ([]*github.CommitFile, *github.Response, error)
}

type prWorker struct {
	jobs chan prJob
	mu   sync.Mutex
	seen map[string]time.Time
}

func newPRWorker(run func(prJob)) *prWorker {
	w := &prWorker{jobs: make(chan prJob, jobQueueSize), seen: make(map[string]time.Time)}
	go func() {
		for job := range w.jobs {
			run(job)
		}
	}()
	return w
}

func (w *prWorker) enqueue(event *GitHubPullRequestRequest, delivery string) (int, string) {
	if !reviewTriggered(event) {
		return 0, ""
	}
	if event.Repository == nil || event.Installation == nil || event.Installation.ID <= 0 || event.Number <= 0 || int64(int(event.Number)) != event.Number || delivery == "" {
		return http.StatusBadRequest, "missing PR job identifiers"
	}
	parts := strings.Split(event.Repository.FullName, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return http.StatusBadRequest, "invalid repository"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	for id, expiry := range w.seen {
		if now.After(expiry) {
			delete(w.seen, id)
		}
	}
	if _, ok := w.seen[delivery]; ok {
		return 0, ""
	}
	if len(w.seen) >= 10000 {
		return http.StatusServiceUnavailable, "delivery cache full"
	}
	job := prJob{delivery: delivery, owner: parts[0], repo: parts[1], number: int(event.Number), installation: event.Installation.ID}
	select {
	case w.jobs <- job:
		w.seen[delivery] = now.Add(24 * time.Hour)
		return 0, ""
	default:
		return http.StatusServiceUnavailable, "PR job queue full"
	}
}

func reviewTriggered(e *GitHubPullRequestRequest) bool {
	if e.Action == "opened" {
		return true
	}
	if e.Action != "edited" || e.Changes == nil || e.Changes.Body == nil || e.PullRequest == nil || e.PullRequest.Body == nil {
		return false
	}
	old := ""
	if e.Changes.Body.From != nil {
		old = *e.Changes.Body.From
	}
	return strings.Contains(*e.PullRequest.Body, "@patchguard-bot") && !strings.Contains(old, "@patchguard-bot")
}

// limitTransport bounds response bodies before go-github decodes them.
type limitTransport struct{ base http.RoundTripper }

func (t limitTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = &limitedBody{ReadCloser: resp.Body, remaining: maxPageBytes}
	return resp, nil
}

type limitedBody struct {
	io.ReadCloser
	remaining int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		var one [1]byte
		n, err := b.ReadCloser.Read(one[:])
		if n > 0 {
			return 0, fmt.Errorf("GitHub response exceeds %d bytes", maxPageBytes)
		}
		return 0, err
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= int64(n)
	return n, err
}

func printPRFiles(ctx context.Context, lister fileLister, job prJob, out io.Writer) error {
	enc := json.NewEncoder(out)
	write := func(v any) error { return enc.Encode(v) }
	if err := write(map[string]any{"type": "start", "delivery": job.delivery, "repository": job.owner + "/" + job.repo, "pr": job.number}); err != nil {
		return err
	}
	opts := &github.ListOptions{PerPage: 100}
	count, patchBytes, missing, skipped := 0, 0, 0, 0
	for {
		files, resp, err := lister.ListFiles(ctx, job.owner, job.repo, job.number, opts)
		if err != nil {
			return fmt.Errorf("list PR files: %w", err)
		}
		for _, f := range files {
			count++
			var patch *string
			if f.Patch == nil {
				missing++
			} else if patchBytes+len(*f.Patch) > maxPatchBytes {
				skipped++
			} else {
				patch = f.Patch
				patchBytes += len(*patch)
			}
			if err := write(map[string]any{"type": "file", "filename": f.GetFilename(), "status": f.GetStatus(), "previous_filename": f.PreviousFilename, "patch": patch, "patch_skipped": f.Patch != nil && patch == nil}); err != nil {
				return err
			}
		}
		if resp == nil || resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	return write(map[string]any{"type": "end", "files": count, "missing_patches": missing, "skipped_patches": skipped, "file_limit_may_apply": count >= 3000})
}

func validateAppKey(appID int64, privateKey []byte) error {
	_, err := ghinstallation.New(http.DefaultTransport, appID, 1, privateKey)
	return err
}

func githubJobRunner(appID int64, privateKey []byte, out io.Writer) func(prJob) {
	return func(job prJob) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		transport, err := ghinstallation.New(http.DefaultTransport, appID, job.installation, privateKey)
		if err == nil {
			client := github.NewClient(&http.Client{Transport: limitTransport{base: transport}, Timeout: 30 * time.Second})
			err = printPRFiles(ctx, client.PullRequests, job, out)
		}
		if err != nil {
			log.Printf("PR file job failed delivery=%q repository=%q number=%d: %v", job.delivery, job.owner+"/"+job.repo, job.number, err)
		}
	}
}
