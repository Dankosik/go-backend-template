package catalog

import (
	"context"
	"errors"
	"regexp"
)

var (
	ErrInvalidProductID = errors.New("invalid product id")

	ErrProductNotFound = errors.New("product not found")
)

type Repository interface {
	FindPublished(ctx context.Context, productID string) (Product, error)
}

type Service struct{ repo Repository }

func New(repo Repository) *Service { return &Service{repo: repo} }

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

func ValidProductID(id string) bool { return productIDPattern.MatchString(id) }
