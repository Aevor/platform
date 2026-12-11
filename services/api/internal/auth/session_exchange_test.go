package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestExchangeSingleUseAndExpiry(t *testing.T) {
	ctx := context.Background()
	store := newMemoryExchangeStore()
	id := uuid.New()
	code, err := issueExchange(ctx, store, id)
	if err != nil { t.Fatal(err) }
	var wg sync.WaitGroup
	wins := make(chan uuid.UUID, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := store.take(ctx, hashExchange(code), time.Now())
			if err == nil { wins <- got }
		}()
	}
	wg.Wait()
	close(wins)
	if len(wins) != 1 || <-wins != id { t.Fatal("exchange was not single use") }
	code, err = issueExchange(ctx, store, id)
	if err != nil { t.Fatal(err) }
	if _, err := store.take(ctx, hashExchange(code), time.Now().Add(exchangeTTL)); !errors.Is(err, errInvalidExchange) { t.Fatal("expired code accepted") }
}
