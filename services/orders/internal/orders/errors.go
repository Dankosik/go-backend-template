package orders

import "errors"

// Match these categories with errors.Is. Adapters choose safe public messages;
// error text itself is not a response body.
var (
	ErrInvalidRequest      = errors.New("invalid_request")
	ErrIdempotencyConflict = errors.New("idempotency_conflict")
	ErrProductNotFound     = errors.New("product_not_found")
	ErrPriceChanged        = errors.New("price_changed")
	ErrInvalidCatalogReply = errors.New("invalid_catalog_reply")
	ErrCatalogUnavailable  = errors.New("catalog_unavailable")
	ErrOutcomeUnknown      = errors.New("outcome_unknown")
)
