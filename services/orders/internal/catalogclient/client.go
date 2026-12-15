// Package catalogclient converts Catalog v1 replies into validated order snapshots.
package catalogclient

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/services/orders/internal/orders"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Client looks up one published product per RPC and does not retry failures.
type Client struct {
	rpc     catalogv1.CatalogServiceClient
	timeout time.Duration
}

var _ orders.Catalog = (*Client)(nil)

// New uses timeout as the upper bound per lookup. The caller owns the connection.
func New(rpc catalogv1.CatalogServiceClient, timeout time.Duration) *Client {
	return &Client{rpc: rpc, timeout: timeout}
}

var productIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// GetProduct returns no usable snapshot on failure. A parent deadline reserves
// half its remaining time, up to 100 ms, for the subsequent database write.
func (c *Client) GetProduct(ctx context.Context, productID string) (orders.ItemSnapshot, error) {
	if !productIDPattern.MatchString(productID) {
		return orders.ItemSnapshot{}, orders.ErrInvalidRequest
	}
	now := time.Now()
	deadline := now.Add(c.timeout)
	if end, ok := ctx.Deadline(); ok {
		reserve := min(end.Sub(now)/2, 100*time.Millisecond)
		if latest := end.Add(-reserve); latest.Before(deadline) {
			deadline = latest
		}
	}
	rpcCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := rpcCtx.Err(); err != nil {
		return orders.ItemSnapshot{}, err
	}
	reply, err := c.rpc.GetProduct(rpcCtx, &catalogv1.GetProductRequest{ProductId: productID})
	if ctxErr := rpcCtx.Err(); ctxErr != nil {
		return orders.ItemSnapshot{}, ctxErr
	}
	if err != nil {
		code := status.Code(err)
		switch {
		case code == codes.NotFound:
			return orders.ItemSnapshot{}, orders.ErrProductNotFound
		case code == codes.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded):
			return orders.ItemSnapshot{}, context.DeadlineExceeded
		case code == codes.Canceled || errors.Is(err, context.Canceled):
			return orders.ItemSnapshot{}, context.Canceled
		default:
			return orders.ItemSnapshot{}, orders.ErrCatalogUnavailable
		}
	}
	if reply == nil || reply.ProductId != productID || reply.Currency != "RUB" ||
		reply.UnitPriceMinor == nil || *reply.UnitPriceMinor < 0 {
		return orders.ItemSnapshot{}, orders.ErrInvalidCatalogReply
	}
	if !validTitle(reply.GetTitle()) {
		return orders.ItemSnapshot{}, orders.ErrInvalidCatalogReply
	}
	title := reply.GetDisplayTitle()
	if title == "" {
		title = reply.GetTitle()
	} else if !validTitle(title) {
		return orders.ItemSnapshot{}, orders.ErrInvalidCatalogReply
	}
	return orders.ItemSnapshot{
		ProductID: productID, Title: title,
		UnitPriceMinor: *reply.UnitPriceMinor, Currency: reply.Currency,
	}, nil
}

func validTitle(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.ValidString(s) && !strings.ContainsRune(s, '\x00')
}
