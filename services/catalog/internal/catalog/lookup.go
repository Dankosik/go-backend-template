package catalog

import (
	"context"
	"errors"
	"regexp"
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

// GetProduct rejects malformed IDs with ErrInvalidProductID before querying the store.
// IDs are case-sensitive. On error no Product is usable.
func (s *Service) GetProduct(ctx context.Context, productID string) (Product, error) {
	if !ValidProductID(productID) {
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

var productIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// ValidProductID accepts 1–128 ASCII letters, digits, periods, underscores or hyphens.
func ValidProductID(id string) bool { return productIDPattern.MatchString(id) }
