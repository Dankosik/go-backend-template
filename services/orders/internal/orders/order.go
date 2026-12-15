package orders

type RequestKey struct {
	BuyerID string
	Key     string
}

type CreateInput struct {
	ProductID          string `json:"product_id"`
	ExpectedPriceMinor int64  `json:"expected_price_minor"`
	Currency           string `json:"currency"`
}

type ItemSnapshot struct {
	ProductID      string `json:"product_id"`
	Title          string `json:"title"`
	UnitPriceMinor int64  `json:"unit_price_minor"`
	Currency       string `json:"currency"`
}

type Draft struct {
	ID     string       `json:"id"`
	Status string       `json:"status"`
	Item   ItemSnapshot `json:"item"`
}

type StoredDraft struct {
	Input CreateInput
	Draft Draft
}
