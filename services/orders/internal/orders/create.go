package orders

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
)

type Repository interface {
	Find(ctx context.Context, key RequestKey) (record StoredDraft, found bool, err error)

	InsertOrLoad(ctx context.Context, key RequestKey, input CreateInput, item ItemSnapshot) (record StoredDraft, inserted bool, err error)
}

type Catalog interface {
	GetProduct(ctx context.Context, productID string) (ItemSnapshot, error)
}

type Service struct {
	repo      Repository
	catalog   Catalog
	confirmed func(context.Context, bool)
}

func New(repo Repository, catalog Catalog) *Service {
	return NewWithConfirmation(repo, catalog, nil)
}

func NewWithConfirmation(repo Repository, catalog Catalog, confirmed func(context.Context, bool)) *Service {
	return &Service{repo: repo, catalog: catalog, confirmed: confirmed}
}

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
		slog.WarnContext(ctx, "draft lookup failed")
		return Draft{}, err
	}
	if found {
		draft, err := s.confirm(ctx, stored, input, false)
		if err == nil {
			slog.InfoContext(ctx, "draft replayed")
		}
		return draft, err
	}

	if err := ctx.Err(); err != nil {
		return Draft{}, err
	}
	item, err := s.catalog.GetProduct(ctx, input.ProductID)
	if err != nil {
		if !errors.Is(err, ErrProductNotFound) {
			slog.WarnContext(ctx, "catalog lookup failed")
		}
		return Draft{}, err
	}
	if item.UnitPriceMinor != input.ExpectedPriceMinor || item.Currency != input.Currency {
		return Draft{}, ErrPriceChanged
	}

	if err := ctx.Err(); err != nil {
		return Draft{}, err
	}
	stored, inserted, err := s.repo.InsertOrLoad(ctx, key, input, item)
	if err != nil {
		if errors.Is(err, ErrOutcomeUnknown) {
			slog.WarnContext(ctx, "draft commit unknown")
		} else {
			slog.WarnContext(ctx, "draft write failed")
		}
		return Draft{}, err
	}
	return s.confirm(ctx, stored, input, inserted)
}

func (s *Service) confirm(ctx context.Context, stored StoredDraft, requested CreateInput, inserted bool) (Draft, error) {
	if stored.Input != requested {
		return Draft{}, ErrIdempotencyConflict
	}
	if s.confirmed != nil {
		s.confirmed(ctx, inserted)
	}
	return stored.Draft, nil
}

var (
	tokenPattern    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

func ValidRequestToken(s string) bool { return tokenPattern.MatchString(s) }

func ValidProductID(id string) bool { return tokenPattern.MatchString(id) }

func ValidCurrencyCode(code string) bool { return currencyPattern.MatchString(code) }
