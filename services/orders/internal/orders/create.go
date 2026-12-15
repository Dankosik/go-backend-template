package orders

import (
	"context"
	"regexp"
)

// Repository owns durable uniqueness of RequestKey for the lifetime of a draft.
type Repository interface {
	// Find returns found=false with nil error only for a confirmed miss.
	Find(ctx context.Context, key RequestKey) (record StoredDraft, found bool, err error)

	// InsertOrLoad atomically creates a draft with a fresh ID or returns the
	// existing winner for key, even when its parameters differ. Success always
	// denotes a confirmed, committed record. An indeterminate commit returns
	// ErrOutcomeUnknown, not a miss or a bare cancellation/deadline error.
	InsertOrLoad(ctx context.Context, key RequestKey, input CreateInput, item ItemSnapshot) (StoredDraft, error)
}

// Catalog looks up one published product. Its adapter rejects a mismatched ID,
// blank title, absent or negative price, or currency other than RUB with
// ErrInvalidCatalogReply. Missing and hidden products both yield ErrProductNotFound.
// Unavailability yields ErrCatalogUnavailable; an exhausted RPC budget yields
// context.DeadlineExceeded. The lookup is not retried.
type Catalog interface {
	GetProduct(ctx context.Context, productID string) (ItemSnapshot, error)
}

// Service creates order drafts using a repository and Catalog.
type Service struct {
	repo    Repository
	catalog Catalog
}

// New constructs a service from non-nil dependencies.
func New(repo Repository, catalog Catalog) *Service { return &Service{repo: repo, catalog: catalog} }

// Create validates key and input before any I/O. A stored result wins without
// a Catalog call: equal input replays the draft; different input returns
// ErrIdempotencyConflict. On a miss, the lookup precedes the write transaction.
// A different price or currency returns ErrPriceChanged without insertion.
// A concurrent insert winner follows the same replay rule as a lookup hit.
// On error no Draft is usable. After ErrOutcomeUnknown retry with the same key
// and input; the first attempt may already have committed.
func (s *Service) Create(ctx context.Context, key RequestKey, input CreateInput) (Draft, error) {
	if !ValidRequestToken(key.BuyerID) || !ValidRequestToken(key.Key) || !ValidProductID(input.ProductID) ||
		input.ExpectedPriceMinor < 0 || !ValidCurrencyCode(input.Currency) {
		return Draft{}, ErrInvalidRequest
	}
	if err := ctx.Err(); err != nil {
		return Draft{}, err
	}
	stored, found, err := s.repo.Find(ctx, key)
	if err != nil {
		return Draft{}, err
	}
	if found {
		return replay(stored, input)
	}

	if err := ctx.Err(); err != nil {
		return Draft{}, err
	}
	item, err := s.catalog.GetProduct(ctx, input.ProductID)
	if err != nil {
		return Draft{}, err
	}
	if item.UnitPriceMinor != input.ExpectedPriceMinor || item.Currency != input.Currency {
		return Draft{}, ErrPriceChanged
	}

	if err := ctx.Err(); err != nil {
		return Draft{}, err
	}
	stored, err = s.repo.InsertOrLoad(ctx, key, input, item)
	if err != nil {
		return Draft{}, err
	}
	return replay(stored, input)
}

func replay(stored StoredDraft, requested CreateInput) (Draft, error) {
	if stored.Input != requested {
		return Draft{}, ErrIdempotencyConflict
	}
	return stored.Draft, nil
}

var (
	tokenPattern    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

// ValidRequestToken checks a buyer ID or an idempotency key.
func ValidRequestToken(s string) bool { return tokenPattern.MatchString(s) }

// ValidProductID checks the product IDs accepted by Orders.
func ValidProductID(id string) bool { return tokenPattern.MatchString(id) }

// ValidCurrencyCode checks syntax only. Create compares the actual currency on a miss.
func ValidCurrencyCode(code string) bool { return currencyPattern.MatchString(code) }
