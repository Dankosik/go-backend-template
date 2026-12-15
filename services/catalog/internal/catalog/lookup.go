package catalog

import (
	"context"
	"errors"

	"example.com/shop/internal/shared/productid"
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
	if !productid.Valid(productID) {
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
