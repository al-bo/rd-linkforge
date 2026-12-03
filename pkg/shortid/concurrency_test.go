package shortid_test

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/al-bo/rd-linkforge/pkg/shortid"
)

func TestCodeGeneratorConcurrentNext(t *testing.T) {
	const workers, perWorker = 32, 64
	const total = workers * perWorker // Stay below the uint16 counter's wrap point.
	// Every read supplies the same bytes, so uniqueness depends on the counter.
	// bytes.Reader also has mutable state, which Next must protect with its lock.
	reader := bytes.NewReader(make([]byte, 3*total))
	generator := shortid.NewCodeGenerator(reader)
	results := make([]struct {
		code string
		err  error
	}, total)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := range perWorker {
				index := worker*perWorker + i
				results[index].code, results[index].err = generator.Next()
			}
		}()
	}
	close(start)
	wg.Wait()

	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	seen := make(map[string]bool, total)
	for i, result := range results {
		if result.err != nil {
			t.Fatalf("call %d: Next: %v", i, result.err)
		}
		if len(result.code) != 6 || strings.Trim(result.code, alphabet) != "" {
			t.Fatalf("call %d: code = %q, want six base62 characters", i, result.code)
		}
		if seen[result.code] {
			t.Fatalf("call %d: duplicate code %q", i, result.code)
		}
		seen[result.code] = true
	}
	if reader.Len() != 0 {
		t.Errorf("reader has %d unread bytes, want 0", reader.Len())
	}
}
