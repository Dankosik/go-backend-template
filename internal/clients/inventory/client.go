package inventory

import (
	"context"
	"errors"
	"time"

	inventoryv1 "example.com/shop/internal/gen/go/shop/inventory/v1"
	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/budget"
	"example.com/shop/internal/platform/grpcx"
	"example.com/shop/internal/shared/productid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	ErrNotFound     = errors.New("unknown product")
	ErrUnavailable  = errors.New("inventory unavailable")
	ErrInvalidReply = errors.New("invalid stock response")
)

type Client struct {
	rpc     inventoryv1.InventoryServiceClient
	timeout time.Duration
}

func Connect(app *bootstrap.App, local bool, parent time.Duration) (*Client, error) {
	peer, err := grpcx.OpenPeer(app, local, "INVENTORY", parent)
	if err != nil {
		return nil, err
	}
	return &Client{rpc: inventoryv1.NewInventoryServiceClient(peer.Conn), timeout: peer.Timeout}, nil
}

func (c *Client) Units(ctx context.Context, id string) (int64, error) {
	if !productid.Valid(id) {
		return 0, errors.New("invalid stock identifier")
	}
	call, cancel := budget.Child(ctx, c.timeout, 0)
	defer cancel()
	if err := call.Err(); err != nil {
		return 0, err
	}
	r, err := c.rpc.GetStock(call, &inventoryv1.GetStockRequest{ProductId: id})
	if ctxErr := call.Err(); ctxErr != nil {
		return 0, ctxErr
	}
	if err != nil {
		switch status.Code(err) {
		case codes.NotFound:
			return 0, ErrNotFound
		case codes.DataLoss:
			return 0, ErrInvalidReply
		case codes.DeadlineExceeded:
			return 0, context.DeadlineExceeded
		case codes.Canceled:
			return 0, context.Canceled
		default:
			return 0, ErrUnavailable
		}
	}
	if r == nil || r.ProductId != id || r.UnitsOnHand == nil || *r.UnitsOnHand < 0 {
		return 0, ErrInvalidReply
	}
	return *r.UnitsOnHand, nil
}
