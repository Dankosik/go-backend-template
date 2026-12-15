package domain

import "errors"

var ErrAmount = errors.New("invalid subtotal")

func Discount(subtotal int64) (int64, error) {
	if subtotal <= 0 {
		return 0, ErrAmount
	}
	switch {
	case subtotal >= 100_000:
		return subtotal / 10, nil
	case subtotal >= 50_000:
		return subtotal / 20, nil
	default:
		return 0, nil
	}
}
