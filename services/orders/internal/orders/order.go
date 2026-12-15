// Package orders creates and replays immutable, single-item order drafts.
package orders

// RequestKey scopes a client's idempotency key to an authenticated buyer.
// Neither value comes from the order body. Both are case-sensitive tokens
// of 1–128 ASCII letters, digits, periods, underscores or hyphens.
type RequestKey struct {
	BuyerID string
	Key     string
}

// CreateInput contains the parameters compared exactly on replay. The caller
// must check wire presence before conversion: zero is a valid explicit price.
// ProductID follows the same token rules as RequestKey. ExpectedPriceMinor is
// nonnegative and Currency is a three-letter uppercase currency code.
type CreateInput struct {
	ProductID          string `json:"product_id"`
	ExpectedPriceMinor int64  `json:"expected_price_minor"`
	Currency           string `json:"currency"`
}

// ItemSnapshot captures Catalog's published title and unit price at checkout.
// UnitPriceMinor is in kopecks, including zero; Currency is "RUB".
type ItemSnapshot struct {
	ProductID      string `json:"product_id"`
	Title          string `json:"title"`
	UnitPriceMinor int64  `json:"unit_price_minor"`
	Currency       string `json:"currency"`
}

// Draft is the persisted success response. Status is always "draft".
type Draft struct {
	ID     string       `json:"id"`
	Status string       `json:"status"`
	Item   ItemSnapshot `json:"item"`
}

// StoredDraft retains both the original parameters and the confirmed result.
type StoredDraft struct {
	Input CreateInput
	Draft Draft
}
