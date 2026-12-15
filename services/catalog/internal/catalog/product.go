// Package catalog looks up published products without exposing storage or RPC types.
package catalog

// Product is a published product. Title is nonblank, UnitPriceMinor is a
// nonnegative price in kopecks (zero means free), and Currency is "RUB".
type Product struct {
	ProductID      string
	Title          string
	DisplayTitle   string
	UnitPriceMinor int64
	Currency       string
}
