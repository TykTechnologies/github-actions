// Package gocache is a small module with one dependency, so the go-cache
// test workflow has a module cache and a build cache to restore and save.
package gocache

import (
	"testing"

	"golang.org/x/sync/errgroup"
)

func TestSum(t *testing.T) {
	var g errgroup.Group
	results := make([]int, 4)
	for i := range results {
		g.Go(func() error {
			results[i] = i * i
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	if got := results[0] + results[1] + results[2] + results[3]; got != 14 {
		t.Fatalf("sum of squares = %d, want 14", got)
	}
}
