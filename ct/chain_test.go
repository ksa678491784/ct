package ct

import (
	"fmt"
	"sync"
	"testing"
)

func TestExtendChainDoesNotAliasSource(t *testing.T) {
	base := make([]node, 3, 8)
	for i := range base {
		base[i] = node{line: fmt.Sprintf("b%d", i)}
	}

	a := extendChain(base, node{line: "A"})
	b := extendChain(base, node{line: "B"})

	if len(a) != 4 || a[3].line != "A" {
		t.Fatalf("extendChain result a = %v", a)
	}
	if len(b) != 4 || b[3].line != "B" {
		t.Fatalf("extendChain result b = %v", b)
	}
	if a[3].line == b[3].line {
		t.Fatal("extendChain results share backing storage")
	}
	if len(base) != 3 || base[2].line != "b2" {
		t.Fatalf("source slice mutated: %v", base)
	}
}

func TestExtendChainConcurrent(t *testing.T) {
	base := make([]node, 2, 8)
	base[0] = node{line: "b0"}
	base[1] = node{line: "b1"}

	const n = 32
	results := make([][]node, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = extendChain(base, node{line: fmt.Sprintf("x%d", i)})
		}(i)
	}
	wg.Wait()

	for i := 0; i < n; i++ {
		if len(results[i]) != 3 || results[i][2].line != fmt.Sprintf("x%d", i) {
			t.Fatalf("goroutine %d produced %v", i, results[i])
		}
	}
	if len(base) != 2 {
		t.Fatalf("base mutated: %v", base)
	}
}
