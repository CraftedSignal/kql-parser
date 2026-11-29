package main

import (
	"crypto/sha256"
	"sync"
	"time"
)

// Commit in ID order, with at most 2*workers uncommitted results. Both fixed
// and unique output are reproducible across worker counts for nonnegative seeds.
func runGeneratedOrdered(seed, target int64, workers, failLimit int, progress int64, stopOnFirst, unique bool, cw *corpusWriter, fw *failureWriter, start time.Time) (summary, int) {
	if workers < 1 {
		workers = 1
	}
	jobs := make(chan int64, workers*2)
	results := make(chan runResult, workers*2)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				results <- processID(seed, id)
			}
		}()
	}
	pending := map[int64]runResult{}
	seen := map[[32]byte]bool{}
	var s summary
	var records int
	var scheduled, committed int64
	active := 0
	stopped := false
	schedule := func() {
		for !stopped && scheduled-committed < int64(workers*2) {
			if !unique && scheduled >= target || unique && s.Passed+scheduled-committed >= target {
				break
			}
			jobs <- scheduled
			scheduled++
			active++
		}
	}
	schedule()
	for active > 0 {
		result := <-results
		active--
		pending[result.ID] = result
		for {
			next, ok := pending[committed]
			if !ok {
				break
			}
			delete(pending, committed)
			committed++
			if stopped {
				continue
			}
			if unique && next.Failure == nil {
				hash := sha256.Sum256([]byte(next.Query))
				if seen[hash] {
					s.Total++
					s.DuplicateQueries++
				} else {
					seen[hash] = true
					acceptResult(next, &s, &records, failLimit, cw, fw)
				}
			} else {
				acceptResult(next, &s, &records, failLimit, cw, fw)
			}
			if stopOnFirst && next.Failure != nil || unique && s.Passed >= target {
				stopped = true
			}
			if progress > 0 && s.Total%progress == 0 {
				printProgress(s, target, start)
			}
		}
		schedule()
	}
	close(jobs)
	wg.Wait()
	s.Duration = time.Since(start)
	return s, records
}
