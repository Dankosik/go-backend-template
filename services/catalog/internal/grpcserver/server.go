// Package grpcserver exposes published Catalog products through the v1 RPC.
package grpcserver

import (
	"context"
	"errors"
	"log/slog"
	"regexp"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/services/catalog/internal/catalog"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Lookup reads a published product, treating hidden and absent products alike.
type Lookup interface {
	GetProduct(ctx context.Context, productID string) (catalog.Product, error)
}

// Server translates Catalog results into the v1 wire contract.
type Server struct {
	catalogv1.UnimplementedCatalogServiceServer
	svc Lookup
}

var _ catalogv1.CatalogServiceServer = (*Server)(nil)

// New adapts svc without taking ownership of its resources.
func New(svc Lookup) *Server { return &Server{svc: svc} }

var productIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// GetProduct includes the price even when the product is free.
func (s *Server) GetProduct(ctx context.Context, req *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
	id := req.GetProductId()
	if !productIDPattern.MatchString(id) {
		return nil, status.Error(codes.InvalidArgument, "invalid product ID")
	}
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	p, err := s.svc.GetProduct(ctx, id)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, status.FromContextError(ctxErr).Err()
	}
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			return nil, status.Error(codes.Canceled, "lookup canceled")
		case errors.Is(err, context.DeadlineExceeded):
			return nil, status.Error(codes.DeadlineExceeded, "lookup deadline exceeded")
		case errors.Is(err, catalog.ErrInvalidProductID):
			return nil, status.Error(codes.InvalidArgument, "invalid product ID")
		case errors.Is(err, catalog.ErrProductNotFound):
			return nil, status.Error(codes.NotFound, "product not found")
		default:
			return nil, status.Error(codes.Unavailable, "catalog unavailable")
		}
	}
	slog.InfoContext(ctx, "published product read")
	result := &catalogv1.GetProductResponse{
		ProductId: p.ProductID, Title: p.Title,
		UnitPriceMinor: &p.UnitPriceMinor, Currency: p.Currency,
	}
	if p.DisplayTitle != "" {
		result.DisplayTitle = &p.DisplayTitle
	}
	return result, nil
}
