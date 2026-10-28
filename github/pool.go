package github

import (
	"context"
	"sync"
)

const defaultWorkerCount = 8

// fetchCommitsConcurrently fetches commit details in parallel using a worker pool,
// while strictly preserving the original chronological slice ordering.
func fetchCommitsConcurrently(
	ctx context.Context,
	items []CommitItem,
	workerCount int,
	fetchFunc func(ctx context.Context, sha string) (*CommitDetail, error),
) ([]CommitDetail, error) {
	if len(items) == 0 {
		return nil, nil
	}

	if workerCount <= 0 {
		workerCount = defaultWorkerCount
	}
	if workerCount > len(items) {
		workerCount = len(items)
	}

	type job struct {
		index int
		sha   string
	}

	jobs := make(chan job, len(items))
	for i, it := range items {
		jobs <- job{index: i, sha: it.SHA}
	}
	close(jobs)

	details := make([]CommitDetail, len(items))
	cCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		firstErr error
		errOnce  sync.Once
	)

	for w := 0; w < workerCount; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				select {
				case <-cCtx.Done():
					return
				default:
				}

				detail, err := fetchFunc(cCtx, j.sha)
				if err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
				if detail != nil {
					details[j.index] = *detail
				}
			}
		}()
	}

	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	return details, nil
}
