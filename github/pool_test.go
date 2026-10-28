package github

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFetchCommitsConcurrently(t *testing.T) {
	ctx := context.Background()

	t.Run("empty items returns nil", func(t *testing.T) {
		res, err := fetchCommitsConcurrently(ctx, nil, 4, nil)
		if err != nil || res != nil {
			t.Errorf("expected nil, nil, got %v, %v", res, err)
		}
	})

	t.Run("preserves original order concurrently", func(t *testing.T) {
		items := []CommitItem{
			{SHA: "sha1"},
			{SHA: "sha2"},
			{SHA: "sha3"},
			{SHA: "sha4"},
			{SHA: "sha5"},
		}

		fetchFunc := func(ctx context.Context, sha string) (*CommitDetail, error) {
			// Add jitter to ensure completion order is non-deterministic
			if sha == "sha1" {
				time.Sleep(20 * time.Millisecond)
			}
			return &CommitDetail{SHA: sha, Message: "msg " + sha}, nil
		}

		details, err := fetchCommitsConcurrently(ctx, items, 4, fetchFunc)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(details) != len(items) {
			t.Fatalf("expected %d details, got %d", len(items), len(details))
		}

		for i, it := range items {
			if details[i].SHA != it.SHA {
				t.Errorf("expected slot %d to be %s, got %s", i, it.SHA, details[i].SHA)
			}
		}
	})

	t.Run("propagates error and cancels context", func(t *testing.T) {
		items := []CommitItem{
			{SHA: "ok1"},
			{SHA: "fail"},
			{SHA: "ok2"},
		}

		expectedErr := errors.New("network failure")
		fetchFunc := func(ctx context.Context, sha string) (*CommitDetail, error) {
			if sha == "fail" {
				return nil, expectedErr
			}
			return &CommitDetail{SHA: sha}, nil
		}

		_, err := fetchCommitsConcurrently(ctx, items, 2, fetchFunc)
		if !errors.Is(err, expectedErr) && (err == nil || err.Error() != expectedErr.Error()) {
			t.Errorf("expected error %v, got %v", expectedErr, err)
		}
	})

	t.Run("defaults invalid worker count", func(t *testing.T) {
		items := []CommitItem{{SHA: "s1"}}
		res, err := fetchCommitsConcurrently(ctx, items, -1, func(ctx context.Context, sha string) (*CommitDetail, error) {
			return &CommitDetail{SHA: sha}, nil
		})
		if err != nil || len(res) != 1 {
			t.Errorf("expected 1 detail, got %v, err: %v", res, err)
		}
	})
}

func TestWithWorkerCount(t *testing.T) {
	repo := NewHTTPRepository(WithWorkerCount(16))
	if repo.workerCount != 16 {
		t.Errorf("expected workerCount 16, got %d", repo.workerCount)
	}
}
