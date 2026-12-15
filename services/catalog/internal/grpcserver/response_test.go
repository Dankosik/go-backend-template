package grpcserver_test

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/services/catalog/internal/catalog"
	"example.com/shop/services/catalog/internal/grpcserver"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestPublishedProductContract(t *testing.T) {
	const (
		limit  = 64 << 10
		reject = "reject"
		omit   = "omit"
		keep   = "keep"
	)
	id := strings.Repeat("private-", 16)
	base := catalog.Product{ProductID: id, Title: "  Tea\t", DisplayTitle: " private \u8336 ", UnitPriceMinor: math.MaxInt64, Currency: "RUB"}
	maxTitle := sizedTitle(t, base, false, limit)
	maxDisplay := sizedTitle(t, base, true, limit)
	for _, tc := range []struct {
		name   string
		change func(*catalog.Product)
		want   string
	}{
		{"unchanged", func(*catalog.Product) {}, keep},
		{"mismatched ID", func(p *catalog.Product) { p.ProductID = "private-other" }, reject},
		{"negative price", func(p *catalog.Product) { p.UnitPriceMinor = -1 }, reject},
		{"wrong currency", func(p *catalog.Product) { p.Currency = "USD" }, reject},
		{"lowercase currency", func(p *catalog.Product) { p.Currency = "rub" }, reject},
		{"missing title", func(p *catalog.Product) { p.Title = "" }, reject},
		{"blank title", func(p *catalog.Product) { p.Title = "\t\u2002" }, reject},
		{"invalid UTF-8 title", func(p *catalog.Product) { p.Title = "private\xff" }, reject},
		{"NUL in title", func(p *catalog.Product) { p.Title = "private\x00" }, reject},
		{"blank display", func(p *catalog.Product) { p.DisplayTitle = "\t\u2002" }, omit},
		{"invalid UTF-8 display", func(p *catalog.Product) { p.DisplayTitle = "private\xff" }, omit},
		{"NUL in display", func(p *catalog.Product) { p.DisplayTitle = "private\x00" }, omit},
		{"mandatory at limit", func(p *catalog.Product) { p.Title = maxTitle }, omit},
		{"mandatory over limit", func(p *catalog.Product) { p.Title = maxTitle + "x" }, reject},
		{"display at limit", func(p *catalog.Product) { p.DisplayTitle = maxDisplay }, keep},
		{"display over limit", func(p *catalog.Product) { p.DisplayTitle = maxDisplay + "x" }, omit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			tc.change(&p)
			logs := captureLogs(t)
			srv := grpcserver.New(lookupFunc(func(context.Context, string) (catalog.Product, error) { return p, nil }))
			got, err := srv.GetProduct(t.Context(), &catalogv1.GetProductRequest{ProductId: id})
			if tc.want == reject {
				if got != nil || status.Code(err) != codes.DataLoss || strings.Contains(err.Error(), "private") {
					t.Fatalf("expected a safe DataLoss status, got reply present=%t, err=%v", got != nil, err)
				}
				var event struct{ Msg string }
				if json.Unmarshal(logs.Bytes(), &event) != nil || event.Msg != "invalid_catalog_product" || strings.Contains(logs.String(), "private") {
					t.Fatalf("expected one safe invalid_catalog_product event, got %s", logs)
				}
				return
			}
			want := &catalogv1.GetProductResponse{ProductId: id, Title: p.Title, UnitPriceMinor: &p.UnitPriceMinor, Currency: p.Currency}
			if tc.want == keep {
				want.DisplayTitle = &p.DisplayTitle
			}
			if err != nil || !proto.Equal(got, want) {
				t.Fatalf("unexpected product snapshot, display bytes=%d, error=%v", len(got.GetDisplayTitle()), err)
			}
		})
	}
}

func sizedTitle(t *testing.T, p catalog.Product, display bool, size int) string {
	t.Helper()
	reply := &catalogv1.GetProductResponse{ProductId: p.ProductID, Title: p.Title, Currency: p.Currency, UnitPriceMinor: &p.UnitPriceMinor}
	field := &reply.Title
	if display {
		reply.DisplayTitle = new(string)
		field = reply.DisplayTitle
	}
	*field = "\u8336" + strings.Repeat("x", size)
	*field = (*field)[:len(*field)-(proto.Size(reply)-size)]
	if wire, err := proto.Marshal(reply); err != nil || len(wire) != size {
		t.Fatalf("fixture encoded to %d bytes, want %d, error=%v", len(wire), size, err)
	}
	return *field
}
