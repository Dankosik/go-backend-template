package catalog

import (
	"context"
	"errors"
)

var (
	// ErrInvalidProductID denotes a malformed lookup, not a missing product.
	ErrInvalidProductID = errors.New("invalid product id")
	// ErrProductNotFound covers both unpublished and absent products.
	ErrProductNotFound = errors.New("product not found")
)

// Repository reads only published products. Missing and hidden products yield
// ErrProductNotFound; a database failure is not a miss.
type Repository interface {
	FindPublished(ctx context.Context, productID string) (Product, error)
}

// Service serves product lookups.
type Service struct{ repo Repository }

// New constructs a service from a non-nil repository.
func New(repo Repository) *Service { return &Service{repo: repo} }

// GetProduct rejects IDs outside 1–128 ASCII letters, digits, periods,
// underscores or hyphens with ErrInvalidProductID before querying the store.
// IDs are case-sensitive. On error no Product is usable.
func (s *Service) GetProduct(ctx context.Context, productID string) (Product, error) {
	if !validProductID(productID) {
		return Product{}, ErrInvalidProductID
	}
	if err := ctx.Err(); err != nil {
		return Product{}, err
	}
	p, err := s.repo.FindPublished(ctx, productID)
	if err != nil {
		return Product{}, err
	}
	return p, nil
}

func validProductID(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}
