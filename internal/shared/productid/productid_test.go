package productid_test

import (
	"strings"
	"testing"

	"example.com/shop/internal/shared/productid"
)

func TestValid(t *testing.T) {
	for _, id := range []string{"0", ".", "_", "-", "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-", strings.Repeat("Z", 128)} {
		if !productid.Valid(id) {
			t.Errorf("rejected valid product ID %q", id)
		}
	}
	for _, id := range []string{"", strings.Repeat("Z", 129), " p", "p ", "p\n", "a/b", "a:b", "a+b", "p\x00", "p\xff", "é"} {
		if productid.Valid(id) {
			t.Errorf("accepted invalid product ID %q", id)
		}
	}
}
