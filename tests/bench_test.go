package tests

// GO-9 R9 micro-measurements: SQLite write contention + context-cache reuse
// (unit-timed on the real services; reported in docs/GO-9.md R10).

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"app/internal/pixel/office"
	"app/internal/pixel/orgcontext"
)

func TestBenchSQLiteContention(t *testing.T) {
	db := econDB(t)
	policy := map[string]any{"resource_budgets": map[string]any{}, "local_token_budget": 200}
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			office.Charge(db, "company", "local", 1, fmt.Sprintf("bench-%d", n), policy)
		}(i)
	}
	wg.Wait()
	fmt.Printf("BM contention (32 concurrent refs): %s\n", time.Since(start))
}

func TestBenchContextReuse(t *testing.T) {
	db := econDB(t)
	adapters := map[string]any{"office": map[string]any{
		"retrieve_context": func(map[string]any) map[string]any {
			return map[string]any{"revision": "r1", "records": []any{"x"}}
		}}}
	req := orgcontext.MakeContextRequest("bench-task", "company", "bench", "cho", "bench",
		nil, []map[string]any{{"name": "taskstore_evidence"}},
		nil, nil, nil, "latest", 20, 20000, nil, "")
	t0 := time.Now()
	pkg := orgcontext.ResolveContext(db, adapters, req)
	first := time.Since(t0)
	orgcontext.PersistResolution(db, req, pkg, nil)
	t1 := time.Now()
	orgcontext.ResolveContext(db, adapters, req)
	fmt.Printf("BM context cold=%s warm(cache)=%s\n", first, time.Since(t1))
}
