package orders_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"example.com/shop/services/orders/internal/orders"
)

type ports struct {
	find   func(context.Context, orders.RequestKey) (orders.StoredDraft, bool, error)
	lookup func(context.Context, string) (orders.ItemSnapshot, error)
	insert func(context.Context, orders.RequestKey, orders.CreateInput, orders.ItemSnapshot) (orders.StoredDraft, bool, error)
}

func (p ports) Find(ctx context.Context, key orders.RequestKey) (orders.StoredDraft, bool, error) {
	return p.find(ctx, key)
}
func (p ports) GetProduct(ctx context.Context, id string) (orders.ItemSnapshot, error) {
	return p.lookup(ctx, id)
}
func (p ports) InsertOrLoad(ctx context.Context, key orders.RequestKey, in orders.CreateInput, item orders.ItemSnapshot) (orders.StoredDraft, bool, error) {
	return p.insert(ctx, key, in, item)
}

func miss(context.Context, orders.RequestKey) (orders.StoredDraft, bool, error) {
	return orders.StoredDraft{}, false, nil
}

func request() (orders.RequestKey, orders.CreateInput, orders.ItemSnapshot) {
	return orders.RequestKey{BuyerID: "Alice", Key: "Checkout-1"},
		orders.CreateInput{ProductID: "P1", ExpectedPriceMinor: 1250, Currency: "RUB"},
		orders.ItemSnapshot{ProductID: "P1", Title: "Tea", UnitPriceMinor: 1250, Currency: "RUB"}
}

func TestCreateAndReplay(t *testing.T) {
	for _, outcome := range []string{"confirmed", "confirmation_lost"} {
		t.Run(outcome, func(t *testing.T) {
			key, in, item := request()
			token := strings.Repeat("aZ9._-", 21) + "A0"
			key.BuyerID, key.Key = token, strings.ToLower(token)
			in.ProductID = strings.ToUpper(token)
			item.ProductID = in.ProductID
			in.ExpectedPriceMinor, item.UnitPriceMinor = 0, 0
			want := orders.Draft{ID: "ord-42", Status: "draft", Item: item}
			var stored orders.StoredDraft
			var finds, lookups, writes int
			p := ports{
				find: func(_ context.Context, got orders.RequestKey) (orders.StoredDraft, bool, error) {
					finds++
					if got != key {
						t.Fatalf("Find key = %+v, want %+v", got, key)
					}
					return stored, writes != 0, nil
				},
				lookup: func(_ context.Context, id string) (orders.ItemSnapshot, error) {
					lookups++
					if finds != 1 || lookups != 1 || id != in.ProductID {
						t.Fatalf("unexpected lookup of %q (finds=%d lookups=%d)", id, finds, lookups)
					}
					return item, nil
				},
				insert: func(_ context.Context, gotKey orders.RequestKey, gotIn orders.CreateInput, gotItem orders.ItemSnapshot) (orders.StoredDraft, bool, error) {
					writes++
					if writes != 1 || lookups != 1 || gotKey != key || gotIn != in || gotItem != item {
						t.Fatalf("unexpected insert: key=%+v input=%+v item=%+v (lookups=%d writes=%d)", gotKey, gotIn, gotItem, lookups, writes)
					}
					stored = orders.StoredDraft{Input: gotIn, Draft: want}
					if outcome == "confirmation_lost" {
						return stored, false, orders.ErrOutcomeUnknown
					}
					return stored, true, nil
				},
			}
			s := orders.New(p, p)
			got, err := s.Create(t.Context(), key, in)
			if outcome == "confirmation_lost" {
				if got != (orders.Draft{}) || !errors.Is(err, orders.ErrOutcomeUnknown) {
					t.Fatalf("Create error = %v, want outcome unknown", err)
				}
			} else if err != nil || got != want {
				t.Fatalf("Create = (%+v, %v), want %+v", got, err, want)
			}
			if finds != 1 || lookups != 1 || writes != 1 {
				t.Fatalf("first call: finds=%d lookups=%d writes=%d, want one each", finds, lookups, writes)
			}
			got, err = s.Create(t.Context(), key, in)
			if err != nil || got != want || finds != 2 {
				t.Fatalf("replay = (%+v, %v), want %+v from storage (finds=%d)", got, err, want, finds)
			}
		})
	}
}

func TestRetryAfterUnknownAbortedCommit(t *testing.T) {
	key, in, item := request()
	writes := 0
	p := ports{
		find:   miss,
		lookup: func(context.Context, string) (orders.ItemSnapshot, error) { return item, nil },
		insert: func(context.Context, orders.RequestKey, orders.CreateInput, orders.ItemSnapshot) (orders.StoredDraft, bool, error) {
			writes++
			if writes == 1 {
				return orders.StoredDraft{}, false, orders.ErrOutcomeUnknown
			}
			return orders.StoredDraft{Input: in, Draft: orders.Draft{ID: "confirmed", Status: "draft", Item: item}}, true, nil
		},
	}
	s := orders.New(p, p)
	if _, err := s.Create(t.Context(), key, in); !errors.Is(err, orders.ErrOutcomeUnknown) {
		t.Fatal(err)
	}
	if got, err := s.Create(t.Context(), key, in); err != nil || got.ID != "confirmed" || writes != 2 {
		t.Fatalf("retry: %+v, %v, writes %d", got, err, writes)
	}
}

func TestCreateUsesConfirmedRecord(t *testing.T) {
	for _, source := range []string{"find", "insert_winner"} {
		differences := []string{"equal", "product", "price"}

		if source == "find" {
			differences = append(differences, "currency")
		}
		for _, difference := range differences {
			t.Run(source+"/"+difference, func(t *testing.T) {
				key, in, item := request()
				winner := orders.StoredDraft{Input: in, Draft: orders.Draft{ID: "first", Status: "draft", Item: item}}
				winner.Draft.Item.Title = "Original title"
				switch difference {
				case "product":
					winner.Input.ProductID = "p1"
					winner.Draft.Item.ProductID = "p1"
				case "price":
					winner.Input.ExpectedPriceMinor++
					winner.Draft.Item.UnitPriceMinor++
				case "currency":
					in.Currency = "USD"
				}
				p := ports{find: func(context.Context, orders.RequestKey) (orders.StoredDraft, bool, error) { return winner, true, nil }}
				if source == "insert_winner" {
					p.find = miss
					p.lookup = func(context.Context, string) (orders.ItemSnapshot, error) { return item, nil }
					p.insert = func(context.Context, orders.RequestKey, orders.CreateInput, orders.ItemSnapshot) (orders.StoredDraft, bool, error) {
						return winner, false, nil
					}
				}
				got, err := orders.New(p, p).Create(t.Context(), key, in)
				if difference == "equal" {
					if err != nil || got != winner.Draft {
						t.Fatalf("Create = (%+v, %v), want saved winner %+v", got, err, winner.Draft)
					}
				} else if !errors.Is(err, orders.ErrIdempotencyConflict) {
					t.Fatalf("Create error = %v, want idempotency conflict", err)
				}
			})
		}
	}
}

func TestCreateValidatesBeforeIO(t *testing.T) {
	key, in, _ := request()
	check := func(t *testing.T, k orders.RequestKey, i orders.CreateInput) {
		t.Helper()
		p := ports{find: func(context.Context, orders.RequestKey) (orders.StoredDraft, bool, error) {
			t.Fatalf("invalid request reached the repository: key=%+v input=%+v", k, i)
			return orders.StoredDraft{}, false, nil
		}}
		_, err := orders.New(p, p).Create(t.Context(), k, i)
		if !errors.Is(err, orders.ErrInvalidRequest) {
			t.Fatalf("Create(%+v, %+v) error = %v, want invalid request", k, i, err)
		}
	}
	for _, bad := range []string{"", "two words", "é", "a/b", "p\n", "p\xff", strings.Repeat("a", 129)} {
		t.Run(fmt.Sprintf("token_%q", bad), func(t *testing.T) {
			k := key
			k.BuyerID = bad
			check(t, k, in)
			k = key
			k.Key = bad
			check(t, k, in)
			i := in
			i.ProductID = bad
			check(t, key, i)
		})
	}
	for _, bad := range []string{"", "RU", "RUBB", "Rub", "R1B", "RU\xff"} {
		t.Run("currency_"+bad, func(t *testing.T) { i := in; i.Currency = bad; check(t, key, i) })
	}
	t.Run("negative_price", func(t *testing.T) { i := in; i.ExpectedPriceMinor = -1; check(t, key, i) })
}

func TestCreateRefusesChangedPriceOrCurrency(t *testing.T) {
	for _, field := range []string{"price_up", "price_down_to_zero", "currency"} {
		t.Run(field, func(t *testing.T) {
			key, in, item := request()
			switch field {
			case "price_up":
				in.ExpectedPriceMinor--
			case "price_down_to_zero":
				item.UnitPriceMinor = 0
			default:
				in.Currency = "AZN"
			}
			p := ports{find: miss, lookup: func(context.Context, string) (orders.ItemSnapshot, error) { return item, nil }}
			_, err := orders.New(p, p).Create(t.Context(), key, in)
			if !errors.Is(err, orders.ErrPriceChanged) {
				t.Fatalf("Create error = %v, want price changed", err)
			}
		})
	}
}

func TestCreateFailedLookupIsNeitherHitNorMiss(t *testing.T) {
	key, in, item := request()
	for _, hint := range []string{"miss", "hit"} {
		t.Run(hint, func(t *testing.T) {
			p := ports{find: func(context.Context, orders.RequestKey) (orders.StoredDraft, bool, error) {

				return orders.StoredDraft{Input: in, Draft: orders.Draft{ID: "unconfirmed", Status: "draft", Item: item}}, hint == "hit", context.DeadlineExceeded
			}}
			_, err := orders.New(p, p).Create(t.Context(), key, in)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Create error = %v, want repository deadline", err)
			}
		})
	}
}

func TestCreateCatalogFailureStopsBeforeWrite(t *testing.T) {
	for _, cause := range []error{orders.ErrProductNotFound, orders.ErrCatalogUnavailable, orders.ErrInvalidCatalogReply, context.DeadlineExceeded, context.Canceled} {
		t.Run(cause.Error(), func(t *testing.T) {
			key, in, _ := request()
			var calls int
			p := ports{find: miss, lookup: func(context.Context, string) (orders.ItemSnapshot, error) {
				calls++
				return orders.ItemSnapshot{}, fmt.Errorf("lookup: %w", cause)
			}}
			_, err := orders.New(p, p).Create(t.Context(), key, in)
			if !errors.Is(err, cause) || calls != 1 {
				t.Fatalf("error=%v calls=%d, want %v after one lookup", err, calls, cause)
			}
		})
	}
}

func TestCreateCancellationBoundaries(t *testing.T) {
	for _, stage := range []string{"before_find", "during_find", "during_catalog", "unknown_commit", "confirmed_commit", "confirmed_replay"} {
		t.Run(stage, func(t *testing.T) {
			key, in, item := request()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stop := func(depCtx context.Context) {
				t.Helper()
				cancel()
				if !errors.Is(depCtx.Err(), context.Canceled) {
					t.Fatal("dependency did not receive request cancellation")
				}
			}
			winner := orders.Draft{ID: "confirmed", Status: "draft", Item: item}
			var p ports
			switch stage {
			case "before_find":
				cancel()
			case "during_find":
				p.find = func(ctx context.Context, _ orders.RequestKey) (orders.StoredDraft, bool, error) {
					stop(ctx)
					return orders.StoredDraft{}, false, nil
				}
			case "during_catalog":
				p.find = miss
				p.lookup = func(ctx context.Context, _ string) (orders.ItemSnapshot, error) { stop(ctx); return item, nil }
			default:
				p.find = miss
				p.lookup = func(context.Context, string) (orders.ItemSnapshot, error) { return item, nil }
				p.insert = func(ctx context.Context, _ orders.RequestKey, _ orders.CreateInput, _ orders.ItemSnapshot) (orders.StoredDraft, bool, error) {
					stop(ctx)
					if stage == "unknown_commit" {
						return orders.StoredDraft{}, false, orders.ErrOutcomeUnknown
					}
					return orders.StoredDraft{Input: in, Draft: winner}, stage == "confirmed_commit", nil
				}
			}
			confirmations := 0
			s := orders.NewWithConfirmation(p, p, func(got context.Context, inserted bool) {
				confirmations++
				if got != ctx || inserted != (stage == "confirmed_commit") {
					t.Errorf("unexpected confirmation: inserted=%t, context error=%v", inserted, got.Err())
				}
			})
			got, err := s.Create(ctx, key, in)
			if stage == "confirmed_commit" || stage == "confirmed_replay" {
				if confirmations != 1 {
					t.Errorf("got %d confirmations, want one despite cancellation", confirmations)
				}
				if err != nil || got != winner {
					t.Fatalf("confirmed result = (%+v, %v), want %+v", got, err, winner)
				}
				return
			}
			if confirmations != 0 {
				t.Fatal("confirmation without a successful result")
			}
			want := context.Canceled
			if stage == "unknown_commit" {
				want = orders.ErrOutcomeUnknown
			}
			if !errors.Is(err, want) {
				t.Fatalf("Create error = %v, want %v", err, want)
			}
		})
	}
}

func TestCreateExpiredRequest(t *testing.T) {
	key, in, _ := request()
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(1, 0))
	defer cancel()
	p := ports{}
	_, err := orders.New(p, p).Create(ctx, key, in)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Create error = %v, want deadline exceeded", err)
	}
}
