package grpcserver

import (
	"context"
	"errors"

	inventoryv1 "example.com/shop/internal/gen/go/shop/inventory/v1"
	"example.com/shop/services/inventory/internal/domain"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Server struct {
	inventoryv1.UnimplementedInventoryServiceServer
	Stock domain.Stock
}

func (s Server) GetStock(ctx context.Context, r *inventoryv1.GetStockRequest) (*inventoryv1.GetStockResponse, error) {
	id := r.GetProductId()
	n, err := s.Stock.Lookup(ctx, id)
	switch {
	case ctx.Err() != nil:
		return nil, status.FromContextError(ctx.Err()).Err()
	case errors.Is(err, domain.ErrInvalid):
		return nil, status.Error(codes.InvalidArgument, "invalid product")
	case errors.Is(err, domain.ErrNotFound):
		return nil, status.Error(codes.NotFound, "unknown product")
	case errors.Is(err, domain.ErrCorrupt):
		return nil, status.Error(codes.DataLoss, "invalid stock")
	case err != nil:
		return nil, status.Error(codes.Unavailable, "stock unavailable")
	default:
		return &inventoryv1.GetStockResponse{ProductId: id, UnitsOnHand: &n}, nil
	}
}
