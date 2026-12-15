package grpcserver

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"unicode/utf8"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/internal/shared/productid"
	"example.com/shop/services/catalog/internal/catalog"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const MaxResponseBytes = 64 << 10

type Lookup interface {
	GetProduct(ctx context.Context, productID string) (catalog.Product, error)
}

type Server struct {
	catalogv1.UnimplementedCatalogServiceServer
	svc Lookup
}

var _ catalogv1.CatalogServiceServer = (*Server)(nil)

func New(svc Lookup) *Server { return &Server{svc: svc} }

func (s *Server) GetProduct(ctx context.Context, req *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
	id := req.GetProductId()
	if !productid.Valid(id) {
		return nil, lookupError(ctx, catalog.ErrInvalidProductID)
	}
	if err := requestError(ctx); err != nil {
		return nil, err
	}
	p, err := s.svc.GetProduct(ctx, id)
	if ctxErr := requestError(ctx); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, lookupError(ctx, err)
	}
	result := productResponse(id, p)
	if result == nil {
		slog.WarnContext(ctx, "invalid_catalog_product")
		return nil, status.Error(codes.DataLoss, "invalid catalog product")
	}
	slog.InfoContext(ctx, "published product read")
	return result, nil
}

func productResponse(id string, p catalog.Product) *catalogv1.GetProductResponse {
	if p.ProductID != id || p.UnitPriceMinor < 0 || p.Currency != "RUB" || !validTitle(p.Title) {
		return nil
	}
	result := &catalogv1.GetProductResponse{
		ProductId: p.ProductID, Title: p.Title,
		UnitPriceMinor: new(p.UnitPriceMinor), Currency: p.Currency,
	}
	if proto.Size(result) > MaxResponseBytes {
		return nil
	}
	if validTitle(p.DisplayTitle) {
		result.DisplayTitle = new(p.DisplayTitle)
		if proto.Size(result) > MaxResponseBytes {
			result.DisplayTitle = nil
		}
	}
	return result
}

func validTitle(s string) bool {
	return len(s) <= MaxResponseBytes && strings.TrimSpace(s) != "" && utf8.ValidString(s) && !strings.ContainsRune(s, '\x00')
}

func lookupError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		slog.InfoContext(ctx, "request_canceled")
		return status.Error(codes.Canceled, "lookup canceled")
	case errors.Is(err, context.DeadlineExceeded):
		slog.WarnContext(ctx, "deadline_exceeded")
		return status.Error(codes.DeadlineExceeded, "lookup deadline exceeded")
	case errors.Is(err, catalog.ErrInvalidProductID):
		slog.InfoContext(ctx, "invalid_product_id")
		return status.Error(codes.InvalidArgument, "invalid product ID")
	case errors.Is(err, catalog.ErrProductNotFound):
		slog.InfoContext(ctx, "product_not_found")
		return status.Error(codes.NotFound, "product not found")
	default:
		slog.WarnContext(ctx, "catalog_unavailable")
		return status.Error(codes.Unavailable, "catalog unavailable")
	}
}

func requestError(ctx context.Context) error {
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		slog.WarnContext(ctx, "deadline_exceeded")
	} else {
		slog.InfoContext(ctx, "request_canceled")
	}
	return status.FromContextError(err).Err()
}
