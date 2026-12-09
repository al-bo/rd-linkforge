package link

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

type generatorResult struct {
	code string
	err  error
}

// scriptedGenerator protects both its sequence and its call count.
type scriptedGenerator struct {
	mu      sync.Mutex
	results []generatorResult
	calls   int
}

func (g *scriptedGenerator) Next() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	index := g.calls
	g.calls++
	if index >= len(g.results) {
		return "", fmt.Errorf("test generator: unexpected call %d", g.calls)
	}
	result := g.results[index]
	return result.code, result.err
}

// generatorStore models database-assigned IDs and unique codes. Tests inspect
// its fields only after all calls have completed.
type generatorStore struct {
	NoopStore
	mu        sync.Mutex
	nextID    uint64
	byCode    map[string]Link
	received  []Link
	createdAt time.Time
	failWith  error
}

func newGeneratorStore() *generatorStore {
	return &generatorStore{nextID: 41, byCode: make(map[string]Link)}
}

func (s *generatorStore) Create(ctx context.Context, l Link) (Link, error) {
	if err := ctx.Err(); err != nil {
		return Link{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.received = append(s.received, l)
	if s.failWith != nil {
		return Link{}, s.failWith
	}
	if _, exists := s.byCode[l.Code]; exists {
		return Link{}, fmt.Errorf("test store: %w", ErrAliasTaken)
	}
	s.nextID++
	l.ID = s.nextID
	if !s.createdAt.IsZero() {
		l.CreatedAt = s.createdAt
	}
	s.byCode[l.Code] = l
	return l, nil
}

func TestServiceWithCodeGeneratorReturnsStoreLink(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	store := newGeneratorStore()
	store.createdAt = now.Add(time.Second)
	generator := &scriptedGenerator{results: []generatorResult{{code: "abc123"}}}
	service := NewService(store, WithCodeGenerator(generator), WithFirstID(99), WithClock(func() time.Time { return now }))
	req := ShortenRequest{Target: "https://example.com", OwnerID: "u1", ExpiresAt: now.Add(time.Hour)}

	got, err := service.Shorten(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if generator.calls != 1 || len(store.received) != 1 {
		t.Fatalf("Next calls = %d, Create calls = %d; want 1 each", generator.calls, len(store.received))
	}
	wantInput := Link{Code: "abc123", Target: req.Target, OwnerID: req.OwnerID, CreatedAt: now, ExpiresAt: req.ExpiresAt}
	if store.received[0] != wantInput {
		t.Errorf("Create input = %+v, want %+v", store.received[0], wantInput)
	}
	want := wantInput
	want.ID = 42
	want.CreatedAt = store.createdAt
	if got != want {
		t.Errorf("Shorten = %+v, want store result %+v", got, want)
	}
	if service.nextID != 99 {
		t.Errorf("legacy ID counter = %d, want unchanged 99", service.nextID)
	}
}

func TestServiceWithCodeGeneratorRetriesCollisions(t *testing.T) {
	for collisions := 1; collisions <= 3; collisions++ {
		t.Run(fmt.Sprintf("%d collisions", collisions), func(t *testing.T) {
			codes := []string{"code01", "code02", "code03", "code04"}
			store := newGeneratorStore()
			generator := &scriptedGenerator{}
			for i, code := range codes {
				generator.results = append(generator.results, generatorResult{code: code})
				if i < collisions {
					store.byCode[code] = Link{ID: uint64(i + 1), Code: code}
				}
			}
			service := NewService(store, WithCodeGenerator(generator), WithFirstID(99))

			got, err := service.Shorten(context.Background(), ShortenRequest{Target: "https://example.com", OwnerID: "u1"})
			wantCalls := collisions + 1
			if collisions == 3 {
				wantCalls = 3
				if !errors.Is(err, ErrAliasTaken) || errors.Unwrap(err) == nil {
					t.Fatalf("error = %v, want wrapped ErrAliasTaken after three attempts", err)
				}
				if got != (Link{}) {
					t.Errorf("failed Shorten returned %+v, want zero Link", got)
				}
			} else if err != nil || got.ID != 42 || got.Code != codes[collisions] {
				t.Fatalf("Shorten = %+v, %v; want ID 42 and code %q", got, err, codes[collisions])
			}
			if generator.calls != wantCalls || len(store.received) != wantCalls {
				t.Fatalf("Next calls = %d, Create calls = %d; want %d each", generator.calls, len(store.received), wantCalls)
			}
			for i, input := range store.received {
				if input.ID != 0 || input.Code != codes[i] {
					t.Errorf("attempt %d: Create input = %+v, want ID 0 and code %q", i+1, input, codes[i])
				}
			}
			if service.nextID != 99 {
				t.Errorf("legacy ID counter = %d, want unchanged 99", service.nextID)
			}
		})
	}
}

func TestServiceWithCodeGeneratorExplicitAlias(t *testing.T) {
	for _, taken := range []bool{false, true} {
		t.Run(fmt.Sprintf("taken=%t", taken), func(t *testing.T) {
			const alias = "my-link_1"
			store := newGeneratorStore()
			if taken {
				store.byCode[alias] = Link{ID: 1, Code: alias}
			}
			generator := &scriptedGenerator{}
			service := NewService(store, WithCodeGenerator(generator), WithFirstID(99))

			got, err := service.Shorten(context.Background(), ShortenRequest{Target: "https://example.com", OwnerID: "u1", Alias: alias})
			if taken {
				var aliasErr *AliasError
				if !errors.Is(err, ErrAliasTaken) || !errors.As(err, &aliasErr) || aliasErr.Alias != alias {
					t.Fatalf("error = %v, want *AliasError for %q wrapping ErrAliasTaken", err, alias)
				}
				if got != (Link{}) {
					t.Errorf("failed Shorten returned %+v, want zero Link", got)
				}
			} else if err != nil || got.ID != 42 || got.Code != alias {
				t.Fatalf("Shorten = %+v, %v; want ID 42 and alias %q", got, err, alias)
			}
			if generator.calls != 0 || len(store.received) != 1 {
				t.Fatalf("Next calls = %d, Create calls = %d; want 0 and 1", generator.calls, len(store.received))
			}
			if input := store.received[0]; input.ID != 0 || input.Code != alias {
				t.Errorf("Create input = %+v, want ID 0 and alias %q", input, alias)
			}
			if service.nextID != 99 {
				t.Errorf("legacy ID counter = %d, want unchanged 99", service.nextID)
			}
		})
	}
}

func TestServiceWithCodeGeneratorWrapsGeneratorError(t *testing.T) {
	for collisions := 0; collisions <= 2; collisions++ {
		t.Run(fmt.Sprintf("after %d collisions", collisions), func(t *testing.T) {
			cause := errors.New("random source failed")
			store := newGeneratorStore()
			generator := &scriptedGenerator{}
			for i := range collisions {
				code := fmt.Sprintf("code%02d", i)
				store.byCode[code] = Link{ID: uint64(i + 1), Code: code}
				generator.results = append(generator.results, generatorResult{code: code})
			}
			generator.results = append(generator.results, generatorResult{code: "unused", err: cause})
			service := NewService(store, WithCodeGenerator(generator), WithFirstID(99))

			got, err := service.Shorten(context.Background(), ShortenRequest{Target: "https://example.com", OwnerID: "u1"})
			if !errors.Is(err, cause) || errors.Unwrap(err) == nil {
				t.Fatalf("error = %v, want wrapped generator error %v", err, cause)
			}
			if got != (Link{}) {
				t.Errorf("failed Shorten returned %+v, want zero Link", got)
			}
			if generator.calls != collisions+1 || len(store.received) != collisions {
				t.Errorf("Next calls = %d, Create calls = %d; want %d and %d", generator.calls, len(store.received), collisions+1, collisions)
			}
			if service.nextID != 99 {
				t.Errorf("legacy ID counter = %d, want unchanged 99", service.nextID)
			}
		})
	}
}

func TestServiceWithCodeGeneratorDoesNotRetryStoreError(t *testing.T) {
	cause := errors.New("store unavailable")
	store := newGeneratorStore()
	store.failWith = cause
	generator := &scriptedGenerator{results: []generatorResult{{code: "abc123"}, {code: "def456"}}}
	service := NewService(store, WithCodeGenerator(generator))

	got, err := service.Shorten(context.Background(), ShortenRequest{Target: "https://example.com", OwnerID: "u1"})
	if !errors.Is(err, cause) || errors.Unwrap(err) == nil {
		t.Fatalf("error = %v, want wrapped store error %v", err, cause)
	}
	if got != (Link{}) {
		t.Errorf("failed Shorten returned %+v, want zero Link", got)
	}
	if generator.calls != 1 || len(store.received) != 1 {
		t.Errorf("Next calls = %d, Create calls = %d; want 1 each", generator.calls, len(store.received))
	}
}

func TestServiceWithCodeGeneratorValidatesBeforeGenerating(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	deadline, cancelDeadline := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer cancelDeadline()
	valid := ShortenRequest{Target: "https://example.com", OwnerID: "u1"}
	cases := []struct {
		name string
		ctx  context.Context
		req  ShortenRequest
		want error
	}{
		{"empty owner", context.Background(), ShortenRequest{Target: valid.Target}, ErrEmptyOwner},
		{"empty target", context.Background(), ShortenRequest{OwnerID: valid.OwnerID}, ErrEmptyTarget},
		{"unsupported scheme", context.Background(), ShortenRequest{Target: "ftp://example.com", OwnerID: valid.OwnerID}, ErrUnsupportedScheme},
		{"missing host", context.Background(), ShortenRequest{Target: "https://", OwnerID: valid.OwnerID}, ErrInvalidTarget},
		{"expiry now", context.Background(), ShortenRequest{Target: valid.Target, OwnerID: valid.OwnerID, ExpiresAt: now}, ErrInvalidExpiry},
		{"expiry past", context.Background(), ShortenRequest{Target: valid.Target, OwnerID: valid.OwnerID, ExpiresAt: now.Add(-time.Second)}, ErrInvalidExpiry},
		{"invalid alias", context.Background(), ShortenRequest{Target: valid.Target, OwnerID: valid.OwnerID, Alias: "ab"}, ErrInvalidAlias},
		{"reserved alias", context.Background(), ShortenRequest{Target: valid.Target, OwnerID: valid.OwnerID, Alias: "api"}, ErrReservedAlias},
		{"canceled", canceled, valid, context.Canceled},
		{"deadline exceeded", deadline, valid, context.DeadlineExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newGeneratorStore()
			generator := &scriptedGenerator{}
			service := NewService(store, WithCodeGenerator(generator), WithClock(func() time.Time { return now }))

			_, err := service.Shorten(tc.ctx, tc.req)
			if !errors.Is(err, tc.want) {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
			if generator.calls != 0 || len(store.received) != 0 {
				t.Errorf("Next calls = %d, Create calls = %d; want 0 each", generator.calls, len(store.received))
			}
		})
	}
}

func TestServiceWithCodeGeneratorConcurrentShorten(t *testing.T) {
	const workers, perWorker = 32, 16
	const total = workers * perWorker
	store := newGeneratorStore()
	generator := &scriptedGenerator{results: make([]generatorResult, total)}
	for i := range total {
		generator.results[i].code = fmt.Sprintf("%06d", i)
	}
	service := NewService(store, WithCodeGenerator(generator), WithFirstID(99))
	req := ShortenRequest{Target: "https://example.com", OwnerID: "u1"}
	results := make([]struct {
		link Link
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
				results[index].link, results[index].err = service.Shorten(context.Background(), req)
			}
		}()
	}
	close(start)
	wg.Wait()

	ids := make(map[uint64]bool, total)
	codes := make(map[string]bool, total)
	for i, result := range results {
		if result.err != nil {
			t.Fatalf("call %d: Shorten: %v", i, result.err)
		}
		l := result.link
		if l.ID == 0 || ids[l.ID] {
			t.Fatalf("call %d: zero or duplicate ID %d", i, l.ID)
		}
		if l.Code == "" || codes[l.Code] {
			t.Fatalf("call %d: empty or duplicate code %q", i, l.Code)
		}
		if l != store.byCode[l.Code] || l.Target != req.Target || l.OwnerID != req.OwnerID {
			t.Fatalf("call %d: returned link %+v does not match request and stored link", i, l)
		}
		ids[l.ID], codes[l.Code] = true, true
	}
	if generator.calls != total || len(store.received) != total || len(store.byCode) != total {
		t.Fatalf("Next calls = %d, Create calls = %d, stored links = %d; want %d each", generator.calls, len(store.received), len(store.byCode), total)
	}
	for i, input := range store.received {
		if input.ID != 0 {
			t.Errorf("Create call %d: ID = %d, want 0", i, input.ID)
		}
	}
	if service.nextID != 99 {
		t.Errorf("legacy ID counter = %d, want unchanged 99", service.nextID)
	}
}
